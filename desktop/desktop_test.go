package main

import (
	"strings"
	"testing"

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
