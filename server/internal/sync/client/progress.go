package client

import (
	"io"
	"math"
	"sync"
	"time"
)

// Progress describes the current or last backup run. A run is one Scan.
type Progress struct {
	State      string    `json:"state"` // idle, scanning, uploading, paused or error
	MappingID  string    `json:"mappingId"`
	LocalPath  string    `json:"localPath"`
	BucketID   string    `json:"bucketId"`
	Prefix     string    `json:"prefix"`
	File       string    `json:"file"` // relative path of the current file
	FileBytes  int64     `json:"fileBytes"`
	FileSize   int64     `json:"fileSize"`
	FilesDone  int       `json:"filesDone"`
	FilesTotal int       `json:"filesTotal"`
	BytesDone  int64     `json:"bytesDone"`
	BytesTotal int64     `json:"bytesTotal"`
	Speed      float64   `json:"speed"` // bytes per second over about 5 s
	ETA        *int64    `json:"eta"`   // seconds; nil when unknown
	UpdatedAt  time.Time `json:"updatedAt"`
}

const (
	speedWindow    = 5 * time.Second
	sampleInterval = 200 * time.Millisecond
	emitInterval   = time.Second
)

type sample struct {
	t    time.Time
	sent int64
}

// progressTracker is guarded by mu. emitMu serialises calls to OnProgress so
// that a sink never sees an older snapshot after a newer one: bytes are
// counted on the HTTP transport's goroutine, state changes on the engine's.
type progressTracker struct {
	mu           sync.Mutex
	emitMu       sync.Mutex
	p            Progress
	planned      map[string]int64 // files still to finish in this run, by key
	reset        bool             // totals belong to this run
	current      string           // key of the file being uploaded
	fileBase     int64            // BytesDone before the current file
	attempt      uint64           // current Put attempt; stale readers are ignored
	attemptBytes int64
	sent         int64 // bytes actually sent; drives the speed
	samples      []sample
	lastEmit     time.Time
}

func fileKey(mappingID, rel string) string { return mappingID + "\x00" + rel }

// Progress returns a copy of the current progress.
func (e *Engine) Progress() Progress {
	e.prog.mu.Lock()
	defer e.prog.mu.Unlock()
	return e.prog.snapshot(e.now())
}

func (t *progressTracker) snapshot(now time.Time) Progress {
	p := t.p
	p.Speed, p.ETA = 0, nil
	if p.State != "uploading" {
		return p
	}
	for _, s := range t.samples {
		if now.Sub(s.t) > speedWindow {
			continue
		}
		if dt := now.Sub(s.t).Seconds(); dt >= 1 {
			p.Speed = float64(t.sent-s.sent) / dt
		}
		break
	}
	if p.Speed > 0 {
		eta := int64(math.Ceil(float64(max(0, p.BytesTotal-p.BytesDone)) / p.Speed))
		p.ETA = &eta
	}
	return p
}

// emit sends a snapshot to OnProgress: always when force is set (a state
// change), otherwise at most once per emitInterval.
func (e *Engine) emit(force bool) {
	if e.OnProgress == nil {
		return
	}
	e.prog.emitMu.Lock()
	defer e.prog.emitMu.Unlock()
	e.prog.mu.Lock()
	now := e.now()
	if !force && now.Sub(e.prog.lastEmit) < emitInterval {
		e.prog.mu.Unlock()
		return
	}
	e.prog.lastEmit = now
	p := e.prog.snapshot(now)
	e.prog.mu.Unlock()
	e.OnProgress(p)
}

// update applies fn under the lock, then emits. fn reports whether the state
// changed, which always reaches the sink.
func (e *Engine) update(fn func(t *progressTracker, now time.Time) bool) {
	e.prog.mu.Lock()
	now := e.now()
	changed := fn(&e.prog, now)
	e.prog.p.UpdatedAt = now
	e.prog.mu.Unlock()
	e.emit(changed)
}

func (t *progressTracker) clearFile() {
	t.current = ""
	t.p.File, t.p.FileBytes, t.p.FileSize = "", 0, 0
}

func (t *progressTracker) resetTotals() {
	t.reset = true
	t.p.FilesDone, t.p.FilesTotal, t.p.BytesDone, t.p.BytesTotal = 0, 0, 0, 0
}

func (t *progressTracker) setState(state string, now time.Time) bool {
	if t.p.State == state {
		return false
	}
	t.p.State = state
	if state == "uploading" {
		t.samples = []sample{{now, t.sent}}
	} else {
		t.samples = nil
	}
	return true
}

func (e *Engine) runStart() {
	e.update(func(t *progressTracker, now time.Time) bool {
		t.planned, t.reset = map[string]int64{}, false
		t.clearFile()
		t.setState("scanning", now)
		return true
	})
}

// runPlanned records the files a run will upload. A run with nothing to do
// keeps the previous run's totals, so "N files backed up" stays meaningful.
func (e *Engine) runPlanned(planned map[string]int64, files int, bytes int64) {
	if files == 0 {
		return
	}
	e.update(func(t *progressTracker, now time.Time) bool {
		t.planned = planned
		t.resetTotals()
		t.p.FilesTotal, t.p.BytesTotal = files, bytes
		t.setState("uploading", now)
		return true
	})
}

func (e *Engine) runEnd() {
	e.update(func(t *progressTracker, now time.Time) bool {
		t.planned = nil
		t.clearFile()
		t.setState("idle", now)
		return true
	})
}

func (e *Engine) runFailed() {
	e.update(func(t *progressTracker, now time.Time) bool {
		t.clearFile()
		t.setState("error", now)
		return true
	})
}

// fileStart is called just before a file's bytes are sent. Files that
// appeared after the run was planned are added to its totals.
func (e *Engine) fileStart(m Mapping, rel string, size int64) {
	e.update(func(t *progressTracker, now time.Time) bool {
		key := fileKey(m.ID, rel)
		if t.planned == nil {
			t.planned = map[string]int64{}
		}
		if _, ok := t.planned[key]; !ok {
			if !t.reset {
				t.resetTotals()
			}
			t.planned[key] = size
			t.p.FilesTotal++
			t.p.BytesTotal += size
		}
		t.p.MappingID, t.p.LocalPath, t.p.BucketID, t.p.Prefix = m.ID, m.LocalPath, m.BucketID, m.Prefix
		t.current, t.fileBase = key, t.p.BytesDone
		t.p.File, t.p.FileBytes, t.p.FileSize = rel, 0, size
		return t.setState("uploading", now)
	})
}

// fileFinished marks a planned file done, whether it was uploaded or found
// to be unchanged.
func (e *Engine) fileFinished(m Mapping, rel string) {
	e.update(func(t *progressTracker, _ time.Time) bool {
		key := fileKey(m.ID, rel)
		size, ok := t.planned[key]
		if !ok {
			return false
		}
		delete(t.planned, key)
		if t.current == key {
			t.p.BytesDone = t.fileBase + size
			t.clearFile()
		} else {
			t.p.BytesDone += size
		}
		t.p.FilesDone++
		return false
	})
}

// fileFailed leaves the file out of FilesDone. Parts that reached storage
// stay counted: the failed attempt's own bytes were given back by attemptEnd.
func (e *Engine) fileFailed(m Mapping, rel string) {
	e.update(func(t *progressTracker, _ time.Time) bool {
		key := fileKey(m.ID, rel)
		delete(t.planned, key)
		if t.current == key {
			t.clearFile()
		}
		return false
	})
}

// partDone counts a part that was uploaded before a resume.
func (e *Engine) partDone(n int64) {
	e.update(func(t *progressTracker, _ time.Time) bool {
		t.p.FileBytes += n
		t.p.BytesDone += n
		return false
	})
}

func (e *Engine) attemptStart() uint64 {
	e.prog.mu.Lock()
	defer e.prog.mu.Unlock()
	e.prog.attempt++
	e.prog.attemptBytes = 0
	return e.prog.attempt
}

func (e *Engine) addBytes(gen uint64, n int64) {
	if n <= 0 {
		return
	}
	t := &e.prog
	t.mu.Lock()
	// A reader from a finished attempt may still be drained by the HTTP
	// transport after Put returned: ignore it, and do not emit.
	if gen != t.attempt {
		t.mu.Unlock()
		return
	}
	now := e.now()
	t.attemptBytes += n
	t.p.FileBytes += n
	t.p.BytesDone += n
	t.p.UpdatedAt = now
	t.sent += n
	if len(t.samples) == 0 || now.Sub(t.samples[len(t.samples)-1].t) >= sampleInterval {
		t.samples = append(t.samples, sample{now, t.sent})
	}
	i := 0
	for i < len(t.samples)-1 && now.Sub(t.samples[i].t) > speedWindow {
		i++
	}
	t.samples = t.samples[i:]
	t.mu.Unlock()
	e.emit(false)
}

// attemptEnd closes a Put attempt. A failed attempt gives back its bytes; a
// successful one counts exactly length bytes, however much was read.
func (e *Engine) attemptEnd(gen uint64, length int64, err error) {
	e.update(func(t *progressTracker, _ time.Time) bool {
		if gen != t.attempt {
			return false
		}
		t.attempt++
		delta := -t.attemptBytes
		if err == nil {
			delta = length - t.attemptBytes
		}
		t.p.FileBytes += delta
		t.p.BytesDone += delta
		t.attemptBytes = 0
		return false
	})
}

// countingReader reports bytes read by Remote.Put.
type countingReader struct {
	e   *Engine
	gen uint64
	r   io.Reader
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.e.addBytes(c.gen, int64(n))
	return n, err
}
