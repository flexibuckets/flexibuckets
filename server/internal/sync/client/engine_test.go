package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRemote struct {
	mu                   sync.Mutex
	uploads              map[string]*fakeUpload
	objects              map[string][]byte
	starts, puts, failAt int
	skipData             bool
	readBeforeFail       bool
	lengths              []int64
	beforePut            func()
}
type fakeUpload struct {
	u    Upload
	data map[int][]byte
}

func newRemote() *fakeRemote {
	return &fakeRemote{uploads: map[string]*fakeUpload{}, objects: map[string][]byte{}}
}
func (r *fakeRemote) Start(_ context.Context, _, key string, size int64) (Upload, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starts++
	id := strconv.Itoa(r.starts)
	u := Upload{ID: id, Key: key, Mode: "single"}
	if size > 5 {
		u.Mode = "multipart"
		u.PartSize = 5
		u.PartCount = int((size + 4) / 5)
	}
	r.uploads[id] = &fakeUpload{u: u, data: map[int][]byte{}}
	return u, nil
}
func (r *fakeRemote) Status(_ context.Context, id string) (Upload, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.uploads[id]
	if f == nil {
		return Upload{}, &APIError{404, "missing"}
	}
	u := f.u
	for n, b := range f.data {
		u.Uploaded = append(u.Uploaded, Part{Number: n, Size: int64(len(b)), ETag: "part"})
	}
	return u, nil
}
func (r *fakeRemote) Sign(_ context.Context, id string, parts []int) (Upload, error) {
	u := Upload{ID: id}
	if len(parts) == 0 {
		u.URL = id + "/0"
	} else {
		for _, n := range parts {
			u.Parts = append(u.Parts, PartURL{n, fmt.Sprintf("%s/%d", id, n)})
		}
	}
	return u, nil
}
func (r *fakeRemote) Put(_ context.Context, target string, src io.Reader, size int64) error {
	if r.beforePut != nil {
		r.beforePut()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.puts++
	r.lengths = append(r.lengths, size)
	if r.puts == r.failAt {
		if r.readBeforeFail {
			_, _ = io.CopyN(io.Discard, src, size/2)
		}
		return errors.New("connection interrupted")
	}
	if r.skipData {
		return nil
	}
	id, nstr, _ := strings.Cut(target, "/")
	n, _ := strconv.Atoi(nstr)
	b, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	if int64(len(b)) != size {
		return errors.New("wrong size")
	}
	r.uploads[id].data[n] = b
	return nil
}
func (r *fakeRemote) Complete(_ context.Context, id string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.uploads[id]
	if f == nil {
		return "", errors.New("missing")
	}
	var data []byte
	if f.u.Mode == "single" {
		data = f.data[0]
	} else {
		for n := 1; n <= f.u.PartCount; n++ {
			data = append(data, f.data[n]...)
		}
	}
	r.objects[f.u.Key] = data
	delete(r.uploads, id)
	return "etag", nil
}
func (r *fakeRemote) Abort(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.uploads, id)
	return nil
}

func TestResumeAndOneWayBackup(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbfile := filepath.Join(t.TempDir(), "state.sqlite")
	state, err := OpenState(dbfile)
	if err != nil {
		t.Fatal(err)
	}
	m, err := state.AddMapping(ctx, root, "bucket", "Backups")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "large.txt"), []byte("abcdefghijkl"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	r := newRemote()
	// empty.txt is uploaded first. Interrupt the second part of large.txt.
	r.failAt = 3
	var events []Event
	e := NewEngine(state, r, func(ev Event) { events = append(events, ev) })
	e.Scan(ctx, []Mapping{m})
	rec, ok, err := state.Get(ctx, m.ID, "large.txt")
	if err != nil || !ok || rec.UploadID == "" || rec.SHA256 == "" {
		t.Fatalf("missing checkpoint: %+v %v", rec, err)
	}
	if len(r.uploads[rec.UploadID].data) != 1 {
		t.Fatal("first part was not retained")
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	state, err = OpenState(dbfile)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	r.failAt = 0
	e = NewEngine(state, r, func(ev Event) { events = append(events, ev) })
	e.Scan(ctx, []Mapping{m})
	if got := string(r.objects["Backups/large.txt"]); got != "abcdefghijkl" {
		t.Fatalf("backup = %q", got)
	}
	if _, ok = r.objects["Backups/empty.txt"]; !ok {
		t.Fatal("zero-byte file missing")
	}
	if r.starts != 2 || r.puts != 5 {
		t.Fatalf("starts=%d puts=%d, wanted resume without reuploading first part", r.starts, r.puts)
	}
	rec, _, _ = state.Get(ctx, m.ID, "large.txt")
	if rec.UploadID != "" || rec.ETag != "etag" {
		t.Fatalf("bad checkpoint: %+v", rec)
	}
	if err = os.Remove(filepath.Join(root, "large.txt")); err != nil {
		t.Fatal(err)
	}
	e.Scan(ctx, []Mapping{m})
	if string(r.objects["Backups/large.txt"]) != "abcdefghijkl" {
		t.Fatal("local deletion propagated")
	}
	if err = os.Rename(filepath.Join(root, "empty.txt"), filepath.Join(root, "renamed.txt")); err != nil {
		t.Fatal(err)
	}
	e.Scan(ctx, []Mapping{m})
	if _, ok = r.objects["Backups/empty.txt"]; !ok {
		t.Fatal("rename removed old object")
	}
	if _, ok = r.objects["Backups/renamed.txt"]; !ok {
		t.Fatal("rename not backed up")
	}
	if len(events) == 0 {
		t.Fatal("no activity reported")
	}
}

func TestMultipartAboveFiveGiB(t *testing.T) {
	r := newRemote()
	r.skipData = true
	const size int64 = 5<<30 + 7
	const part int64 = 64 << 20
	count := int((size + part - 1) / part)
	e := NewEngine(nil, r, nil)
	u := Upload{ID: "large", Mode: "multipart", PartSize: part, PartCount: count, Uploaded: []Part{{Number: 1, Size: part}}}
	if err := e.transfer(context.Background(), zeroAt{}, size, u); err != nil {
		t.Fatal(err)
	}
	if len(r.lengths) != count-1 || r.lengths[len(r.lengths)-1] != 7 {
		t.Fatalf("bad part sizes: %v", r.lengths)
	}
}

type zeroAt struct{}

func (zeroAt) ReadAt(p []byte, _ int64) (int, error) { clear(p); return len(p), nil }

func TestWatcherAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	state, err := OpenState(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	root := t.TempDir()
	if _, err = state.AddMapping(ctx, root, "bucket", ""); err != nil {
		t.Fatal(err)
	}
	r := newRemote()
	done := make(chan struct{})
	e := NewEngine(state, r, nil)
	e.Interval = 100 * time.Millisecond
	go func() { defer close(done); e.Run(ctx) }()
	if err = os.WriteFile(filepath.Join(root, "watched.txt"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r.mu.Lock()
		got := bytes.Equal(r.objects["watched.txt"], []byte("hello"))
		r.mu.Unlock()
		if got {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("watcher did not back up file")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not stop")
	}
}

func TestValidPrefix(t *testing.T) {
	for _, p := range []string{"", "Backups/Laptop", "a b"} {
		if !ValidPrefix(p) {
			t.Errorf("rejected %q", p)
		}
	}
	for _, p := range []string{"/root", "a/../b", "a//b", "a/", "a\\b", "a\x00b"} {
		if ValidPrefix(p) {
			t.Errorf("accepted %q", p)
		}
	}
}

func TestMappingRejectsOverlappingDestinations(t *testing.T) {
	ctx := context.Background()
	state, err := OpenState(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	root := t.TempDir()
	if _, err = state.AddMapping(ctx, root, "bucket", "Backups/Laptop"); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"", "Backups", "Backups/Laptop", "Backups/Laptop/Sub"} {
		if _, err = state.AddMapping(ctx, root, "bucket", prefix); err == nil {
			t.Errorf("accepted overlapping prefix %q", prefix)
		}
	}
	if _, err = state.AddMapping(ctx, root, "bucket", "Backups/Laptop2"); err != nil {
		t.Fatal(err)
	}
	if _, err = state.AddMapping(ctx, root, "other", "Backups/Laptop"); err != nil {
		t.Fatal(err)
	}
}
