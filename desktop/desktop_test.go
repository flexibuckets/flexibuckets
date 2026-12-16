package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	backup "github.com/flexibuckets/flexibuckets/server/internal/sync/client"
)

func TestFolderAllowed(t *testing.T) {
	for _, tc := range []struct {
		prefixes []string
		folder   string
		allowed  bool
	}{
		{nil, "", true}, {[]string{}, "Backups", false},
		{[]string{"Backups"}, "Backups", true}, {[]string{"Backups"}, "Backups/Laptop", true},
		{[]string{"Backups"}, "Backups2", false}, {[]string{"Backups/Laptop"}, "Backups", false},
	} {
		if got := folderAllowed(tc.prefixes, tc.folder); got != tc.allowed {
			t.Errorf("folderAllowed(%v, %q) = %v", tc.prefixes, tc.folder, got)
		}
	}
}

func TestBackupStatus(t *testing.T) {
	events := []backup.Event{{Message: strings.Repeat("é", 101), Error: true}, {Message: "Uploading"}}
	status, problem := backupStatus(false, true, events)
	if status != "Uploading" || len([]rune(problem)) != 101 {
		t.Fatalf("status %q, error %q", status, problem)
	}
	if status, _ = backupStatus(true, true, events); status != "Paused" {
		t.Fatal(status)
	}
	if status, _ = backupStatus(false, false, events); status != "Not paired" {
		t.Fatal(status)
	}
	if status, _ = backupStatus(false, true, events[:1]); status != "Needs attention" {
		t.Fatal(status)
	}
}

func TestDedupeEvents(t *testing.T) {
	in := []backup.Event{
		{Path: "/a", Message: "Uploading"},
		{Message: "Network down", Error: true},
		{Path: "/b", Message: "Uploading"},
		{Path: "/a", Message: "Backed up"},
		{Message: "Network down", Error: true},
		{Path: "/b", Message: "denied", Error: true},
	}
	got := dedupeEvents(in)
	want := []backup.Event{
		{Message: "Network down", Error: true},
		{Path: "/a", Message: "Backed up"},
		{Message: "Network down", Error: true},
		{Path: "/b", Message: "denied", Error: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if in[0].Message != "Uploading" {
		t.Fatal("input modified")
	}
}

func TestProgressLabel(t *testing.T) {
	eta := int64(150)
	p := backup.Progress{State: "uploading", BytesDone: 42, BytesTotal: 100, ETA: &eta}
	if got := progressLabel(p); got != "Uploading · 42% · 3 min left" {
		t.Fatal(got)
	}
	p.ETA = nil
	if got := progressLabel(p); got != "Uploading · 42%" {
		t.Fatal(got)
	}
	if got := progressLabel(backup.Progress{State: "scanning"}); got != "Scanning" {
		t.Fatal(got)
	}
	if got := progressLabel(backup.Progress{State: "idle"}); got != "" {
		t.Fatal(got)
	}
	for secs, want := range map[int64]string{0: "1 s", 45: "45 s", 60: "1 min", 61: "2 min", 3600: "1 h", 3660: "1 h 1 min", 7322: "2 h 3 min"} {
		if got := formatETA(secs); got != want {
			t.Errorf("formatETA(%d) = %q, want %q", secs, got, want)
		}
	}
}

func TestReportRateLimitedRetriedOnce(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	api, err := backup.NewAPI(srv.URL, "fbdev_test", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := reportInterval
	reportInterval = 10 * time.Millisecond
	defer func() { reportInterval = old }()
	d := &Desktop{lastReportLog: time.Now()}
	d.setProgress(api, backup.Progress{State: "idle"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		d.reportMu.Lock()
		busy := d.reporting
		d.reportMu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reporter did not stop retrying")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("requests = %d, want 2 (one retry)", n)
	}
	if d.currentProgress().State != "idle" {
		t.Fatal("progress not recorded")
	}
}
