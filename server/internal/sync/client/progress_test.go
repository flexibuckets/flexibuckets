package client

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestState(t *testing.T) *State {
	t.Helper()
	s, err := OpenState(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestProgressTotalsAndDone(t *testing.T) {
	ctx := context.Background()
	state := newTestState(t)
	root := t.TempDir()
	m, err := state.AddMapping(ctx, root, "bucket", "Backups")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"a.txt": "abc", "b.txt": "defg", "c.txt": "hijklmn"} {
		if err = os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// a.txt is already backed up.
	st, err := os.Stat(filepath.Join(root, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err = state.Save(ctx, m.ID, "a.txt", Record{Size: st.Size(), Mtime: st.ModTime().UnixNano(), SHA256: "x", ETag: "etag"}); err != nil {
		t.Fatal(err)
	}
	r := newRemote()
	e := NewEngine(state, r, nil)
	var mu sync.Mutex
	var seen []Progress
	e.OnProgress = func(p Progress) { mu.Lock(); seen = append(seen, p); mu.Unlock() }
	e.Scan(ctx, []Mapping{m})

	mu.Lock()
	seen = append([]Progress(nil), seen...)
	mu.Unlock()
	var first *Progress
	for i := range seen {
		if seen[i].State == "uploading" {
			first = &seen[i]
			break
		}
	}
	if first == nil {
		t.Fatalf("no uploading state reported: %+v", seen)
	}
	if first.FilesTotal != 2 || first.BytesTotal != 11 {
		t.Fatalf("totals = %d files, %d bytes; want 2, 11", first.FilesTotal, first.BytesTotal)
	}
	if seen[0].State != "scanning" || seen[len(seen)-1].State != "idle" {
		t.Fatalf("state changes not reported: first %q last %q", seen[0].State, seen[len(seen)-1].State)
	}
	p := e.Progress()
	if p.State != "idle" || p.FilesDone != 2 || p.FilesTotal != 2 || p.BytesDone != p.BytesTotal || p.BytesTotal != 11 {
		t.Fatalf("after scan: %+v", p)
	}
	if p.File != "" || p.ETA != nil || p.Speed != 0 {
		t.Fatalf("idle progress keeps transfer details: %+v", p)
	}
	if p.LocalPath != root || p.BucketID != "bucket" || p.Prefix != "Backups" || p.MappingID != m.ID {
		t.Fatalf("mapping fields: %+v", p)
	}
	// A rescan with nothing to do keeps the previous run's totals.
	e.Scan(ctx, []Mapping{m})
	if p = e.Progress(); p.State != "idle" || p.FilesDone != 2 || p.BytesDone != 11 {
		t.Fatalf("no-op rescan reset totals: %+v", p)
	}
}

func TestProgressResumeCountsUploadedParts(t *testing.T) {
	ctx := context.Background()
	state := newTestState(t)
	root := t.TempDir()
	m, err := state.AddMapping(ctx, root, "bucket", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "large.txt"), []byte("abcdefghijkl"), 0600); err != nil {
		t.Fatal(err)
	}
	r := newRemote()
	r.failAt = 2
	r.readBeforeFail = true
	e := NewEngine(state, r, nil)
	e.Scan(ctx, []Mapping{m})
	// Part 1 (5 bytes) succeeded; the failed part 2 attempt is not counted.
	if p := e.Progress(); p.BytesDone != 5 || p.FilesDone != 0 || p.BytesTotal != 12 {
		t.Fatalf("after failure: %+v", p)
	}

	r.failAt = 0
	e = NewEngine(state, r, nil)
	var atFirstPut Progress
	r.beforePut = func() {
		if atFirstPut.State == "" {
			atFirstPut = e.Progress()
		}
	}
	e.Scan(ctx, []Mapping{m})
	if atFirstPut.FileBytes != 5 || atFirstPut.BytesDone != 5 || atFirstPut.FileSize != 12 || atFirstPut.File != "large.txt" {
		t.Fatalf("resumed part not counted as done: %+v", atFirstPut)
	}
	if p := e.Progress(); p.BytesDone != 12 || p.BytesTotal != 12 || p.FilesDone != 1 {
		t.Fatalf("after resume: %+v", p)
	}
	if string(r.objects["large.txt"]) != "abcdefghijkl" {
		t.Fatal("resume did not complete")
	}
}

func TestProgressSpeedAndETA(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := NewEngine(nil, newRemote(), nil)
	e.now = func() time.Time { return now }
	e.runStart()
	e.runPlanned(map[string]int64{"m\x00f": 20000}, 1, 20000)
	e.fileStart(Mapping{ID: "m"}, "f", 20000)
	gen := e.attemptStart()
	cr := &countingReader{e: e, gen: gen, r: strings.NewReader(strings.Repeat("x", 5000))}
	now = now.Add(5 * time.Second)
	if _, err := io.Copy(io.Discard, cr); err != nil {
		t.Fatal(err)
	}
	p := e.Progress()
	if p.Speed < 990 || p.Speed > 1010 {
		t.Fatalf("speed = %v, want about 1000", p.Speed)
	}
	if p.ETA == nil || *p.ETA != 15 {
		t.Fatalf("eta = %v, want 15", p.ETA)
	}
	if p.BytesDone != 5000 || p.FileBytes != 5000 {
		t.Fatalf("bytes: %+v", p)
	}
	// Samples older than the window are ignored: nothing sent for 10 s.
	now = now.Add(10 * time.Second)
	if p = e.Progress(); p.Speed != 0 || p.ETA != nil {
		t.Fatalf("stalled upload: speed %v eta %v", p.Speed, p.ETA)
	}
	// A failed attempt subtracts its partial bytes.
	e.attemptEnd(gen, 20000, io.ErrUnexpectedEOF)
	if p = e.Progress(); p.BytesDone != 0 || p.FileBytes != 0 {
		t.Fatalf("failed attempt kept bytes: %+v", p)
	}
}

func TestProgressThrottlesSink(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := NewEngine(nil, newRemote(), nil)
	e.now = func() time.Time { return now }
	var calls []string
	e.OnProgress = func(p Progress) { calls = append(calls, p.State) }
	e.runStart()
	e.runPlanned(map[string]int64{"m\x00f": 100}, 1, 100)
	e.fileStart(Mapping{ID: "m"}, "f", 100)
	gen := e.attemptStart()
	for range 10 {
		e.addBytes(gen, 1) // same instant: throttled
	}
	now = now.Add(1100 * time.Millisecond)
	e.addBytes(gen, 1)
	e.runEnd()
	want := "scanning,uploading,uploading,idle"
	if got := strings.Join(calls, ","); got != want {
		t.Fatalf("sink calls = %s, want %s", got, want)
	}
}
