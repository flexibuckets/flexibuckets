package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Remote is the device-only API. It never returns storage credentials.
type Remote interface {
	Start(context.Context, string, string, int64) (Upload, error)
	Status(context.Context, string) (Upload, error)
	Sign(context.Context, string, []int) (Upload, error)
	Complete(context.Context, string) (string, error)
	Abort(context.Context, string) error
	Put(context.Context, string, io.Reader, int64) error
}
type Event struct {
	Path    string `json:"path"`
	Message string `json:"message"`
	Error   bool   `json:"error"`
}
type Engine struct {
	state    *State
	remote   Remote
	report   func(Event)
	wake     chan struct{}
	Interval time.Duration
	// OnProgress, if set before Run, receives progress at most once per
	// second while uploading and on every state change. It is called from
	// the engine's goroutine or an HTTP transport goroutine, never
	// concurrently, and must not block.
	OnProgress func(Progress)
	now        func() time.Time
	prog       progressTracker
}

func NewEngine(s *State, r Remote, report func(Event)) *Engine {
	if report == nil {
		report = func(Event) {}
	}
	return &Engine{state: s, remote: r, report: report, wake: make(chan struct{}, 1), Interval: 2 * time.Minute, now: time.Now}
}
func (e *Engine) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Run watches directories and periodically rescans them to recover from missed
// events, network outages, and directories created while the app was stopped.
func (e *Engine) Run(ctx context.Context) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		e.report(Event{Message: "File watching unavailable; periodic scans remain active", Error: true})
	}
	if w != nil {
		defer w.Close()
	}
	interval := e.Interval
	if interval <= 0 {
		interval = 2 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var events <-chan fsnotify.Event
	var watchErrors <-chan error
	if w != nil {
		events = w.Events
		watchErrors = w.Errors
	}
	scan := func() {
		maps, err := e.state.Mappings(ctx)
		if err != nil {
			e.report(Event{Message: err.Error(), Error: true})
			e.runFailed()
			return
		}
		if w != nil {
			for _, p := range w.WatchList() {
				_ = w.Remove(p)
			}
			for _, m := range maps {
				_ = filepath.WalkDir(m.LocalPath, func(p string, d fs.DirEntry, err error) error {
					if err != nil {
						return nil
					}
					if d.IsDir() {
						if samePath(p, e.state.dir) {
							return filepath.SkipDir
						}
						_ = w.Add(p)
					}
					return nil
				})
			}
		}
		e.Scan(ctx, maps)
	}
	scan()
	var debounce *time.Timer
	var due <-chan time.Time
	defer func() {
		if debounce != nil {
			debounce.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			scan()
		case <-e.wake:
			scan()
		case _, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if debounce == nil {
				debounce = time.NewTimer(500 * time.Millisecond)
			} else {
				if !debounce.Stop() {
					select {
					case <-debounce.C:
					default:
					}
				}
				debounce.Reset(500 * time.Millisecond)
			}
			due = debounce.C
		case <-due:
			due = nil
			scan()
		case err, ok := <-watchErrors:
			if !ok {
				watchErrors = nil
				continue
			}
			if err != nil {
				e.report(Event{Message: "File watcher: " + err.Error(), Error: true})
				e.Wake()
			}
		}
	}
}
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	return strings.EqualFold(a, b) && (a == b || os.PathSeparator == '\\')
}

// walkFiles calls fn for every regular file under m with a valid relative
// path. It skips the state directory and never follows symlinks, sockets,
// devices, or named pipes. Problems go to report when it is not nil.
func (e *Engine) walkFiles(ctx context.Context, m Mapping, report func(Event), fn func(p, rel string, d fs.DirEntry)) {
	if report == nil {
		report = func(Event) {}
	}
	err := filepath.WalkDir(m.LocalPath, func(p string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			report(Event{Path: p, Message: walkErr.Error(), Error: true})
			return nil
		}
		if d.IsDir() {
			if e.state != nil && samePath(p, e.state.dir) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(m.LocalPath, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if !ValidPrefix(rel) {
			report(Event{Path: p, Message: "Unsupported file name", Error: true})
			return nil
		}
		fn(p, rel, d)
		return nil
	})
	if err != nil && ctx.Err() == nil {
		report(Event{Path: m.LocalPath, Message: err.Error(), Error: true})
	}
}

// plan counts the files a scan will upload, using the same skip rule as
// syncFile.
func (e *Engine) plan(ctx context.Context, maps []Mapping) (map[string]int64, int, int64) {
	planned := map[string]int64{}
	var bytes int64
	for _, m := range maps {
		e.walkFiles(ctx, m, nil, func(_, rel string, d fs.DirEntry) {
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() {
				return
			}
			rec, exists, err := e.state.Get(ctx, m.ID, rel)
			if err == nil && exists && rec.UploadID == "" && rec.Size == info.Size() && rec.Mtime == info.ModTime().UnixNano() {
				return
			}
			planned[fileKey(m.ID, rel)] = info.Size()
			bytes += info.Size()
		})
	}
	return planned, len(planned), bytes
}

// Scan is one backup run: it counts the files that need uploading, then
// uploads them, reporting progress throughout.
func (e *Engine) Scan(ctx context.Context, maps []Mapping) {
	e.runStart()
	defer e.runEnd()
	e.runPlanned(e.plan(ctx, maps))
	for _, m := range maps {
		e.walkFiles(ctx, m, e.report, func(p, rel string, _ fs.DirEntry) {
			if err := e.syncFile(ctx, m, rel, p); err != nil {
				e.fileFailed(m, rel)
				if ctx.Err() == nil {
					e.report(Event{Path: p, Message: err.Error(), Error: true})
				}
				return
			}
			e.fileFinished(m, rel)
		})
	}
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
func checksum(ctx context.Context, f *os.File) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, contextReader{ctx, f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (e *Engine) syncFile(ctx context.Context, m Mapping, rel, filename string) error {
	before, err := os.Lstat(filename)
	if err != nil || !before.Mode().IsRegular() {
		return fmt.Errorf("File is unavailable")
	}
	rec, exists, err := e.state.Get(ctx, m.ID, rel)
	if err != nil {
		return err
	}
	if exists && rec.UploadID == "" && rec.Size == before.Size() && rec.Mtime == before.ModTime().UnixNano() {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(filename)
	if err != nil || !samePath(resolved, filename) {
		return fmt.Errorf("Symbolic links are skipped")
	}
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return fmt.Errorf("File changed while opening")
	}
	sha, err := checksum(ctx, f)
	if err != nil {
		return err
	}
	after, err := f.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return fmt.Errorf("File changed while reading")
	}
	if exists && rec.UploadID != "" && rec.SHA256 != sha {
		_ = e.remote.Abort(ctx, rec.UploadID)
		rec.UploadID = ""
	}
	if exists && rec.UploadID == "" && rec.SHA256 == sha && rec.ETag != "" {
		rec.Size, rec.Mtime = before.Size(), before.ModTime().UnixNano()
		return e.state.Save(ctx, m.ID, rel, rec)
	}
	key := rel
	if m.Prefix != "" {
		key = m.Prefix + "/" + rel
	}
	var u Upload
	if rec.UploadID != "" {
		u, err = e.remote.Status(ctx, rec.UploadID)
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			rec.UploadID = ""
			err = nil
		}
		if err != nil {
			return err
		}
	}
	if rec.UploadID == "" {
		u, err = e.remote.Start(ctx, m.BucketID, key, before.Size())
		if err != nil {
			return err
		}
		rec = Record{Size: before.Size(), Mtime: before.ModTime().UnixNano(), SHA256: sha, UploadID: u.ID}
		if err = e.state.Save(ctx, m.ID, rel, rec); err != nil {
			_ = e.remote.Abort(ctx, u.ID)
			return err
		}
	}
	e.report(Event{Path: filename, Message: "Uploading"})
	e.fileStart(m, rel, before.Size())
	if err = e.transfer(ctx, f, before.Size(), u); err != nil {
		return err
	}
	final, err := f.Stat()
	if err != nil || final.Size() != before.Size() || !final.ModTime().Equal(before.ModTime()) {
		_ = e.remote.Abort(context.WithoutCancel(ctx), u.ID)
		rec.UploadID, rec.Size, rec.Mtime = "", -1, 0
		_ = e.state.Save(context.WithoutCancel(ctx), m.ID, rel, rec)
		return fmt.Errorf("File changed during upload; it will be retried")
	}
	etag, err := e.remote.Complete(ctx, u.ID)
	if err != nil {
		return err
	}
	rec.UploadID, rec.ETag = "", etag
	if err = e.state.Save(ctx, m.ID, rel, rec); err != nil {
		return err
	}
	e.report(Event{Path: filename, Message: "Backed up"})
	return nil
}
func (e *Engine) transfer(ctx context.Context, f io.ReaderAt, size int64, u Upload) error {
	if u.Mode == "single" {
		signed, err := e.remote.Sign(ctx, u.ID, nil)
		if err != nil {
			return err
		}
		if signed.URL == "" {
			return fmt.Errorf("Server did not return a PUT URL")
		}
		return e.put(ctx, signed.URL, io.NewSectionReader(f, 0, size), size)
	}
	if u.Mode != "multipart" || u.PartSize <= 0 || u.PartCount <= 0 || u.PartCount > 10000 {
		return fmt.Errorf("Invalid multipart upload")
	}
	have := map[int]int64{}
	for _, p := range u.Uploaded {
		have[p.Number] = p.Size
	}
	for n := 1; n <= u.PartCount; n++ {
		offset := int64(n-1) * u.PartSize
		length := min(u.PartSize, size-offset)
		if length <= 0 {
			return fmt.Errorf("Invalid part size")
		}
		if have[n] == length {
			e.partDone(length)
			continue
		}
		signed, err := e.remote.Sign(ctx, u.ID, []int{n})
		if err != nil {
			return err
		}
		if len(signed.Parts) != 1 || signed.Parts[0].Number != n || signed.Parts[0].URL == "" {
			return fmt.Errorf("Server did not return a part URL")
		}
		if err = e.put(ctx, signed.Parts[0].URL, io.NewSectionReader(f, offset, length), length); err != nil {
			return err
		}
	}
	return nil
}

// put sends one part through a counting reader, so progress follows the bytes
// actually read by the transport.
func (e *Engine) put(ctx context.Context, url string, r io.Reader, size int64) error {
	gen := e.attemptStart()
	err := e.remote.Put(ctx, url, &countingReader{e: e, gen: gen, r: r}, size)
	e.attemptEnd(gen, size, err)
	return err
}
