package system

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdaterStatus(t *testing.T) {
	now := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	if s := NewHandler(nil, Options{Now: func() time.Time { return now }}).Status(); s.Installed || s.Running || s.Busy() {
		t.Fatalf("no updater dir: %+v", s)
	}
	dir := t.TempDir()
	h := NewHandler(nil, Options{UpdaterDir: dir, Now: func() time.Time { return now }})
	if s := h.Status(); !s.Installed || s.Running || s.State != "idle" {
		t.Fatalf("no status file: %+v", s)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("status.json", `{"state":"pulling","version":"2.0.03","heartbeat":"2026-12-21T02:59:50Z"}`)
	if s := h.Status(); !s.Running || !s.Busy() || s.Version != "2.0.03" {
		t.Fatalf("fresh heartbeat: %+v", s)
	}
	write("status.json", `{"state":"done","heartbeat":"2026-12-21T02:50:00Z"}`)
	if s := h.Status(); s.Running || s.Busy() {
		t.Fatalf("stale heartbeat: %+v", s)
	}
	write("request", "2.0.04\n")
	if s := h.Status(); s.Requested != "2.0.04" || !s.Busy() {
		t.Fatalf("pending request: %+v", s)
	}
	write("status.json", `not json`)
	if s := h.Status(); s.Running || s.State != "idle" || s.Requested != "2.0.04" {
		t.Fatalf("bad status file: %+v", s)
	}
}
