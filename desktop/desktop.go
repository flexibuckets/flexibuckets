package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	backup "github.com/flexibuckets/flexibuckets/server/internal/sync/client"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/zalando/go-keyring"
)

const keyService = "flexibuckets-desktop"
const keyAccount = "device-token"

type Desktop struct {
	mu       sync.Mutex
	eventsMu sync.Mutex
	state    *backup.State
	api      *backup.API
	token    string
	engine   *backup.Engine
	cancel   context.CancelFunc
	done     chan struct{}
	paused   bool
	events   []backup.Event
	app      *application.App
	window   application.Window

	progressMu sync.Mutex
	progress   backup.Progress

	// Progress reports to the server: at most one in flight, and only the
	// latest pending one is kept.
	reportMu      sync.Mutex
	reporting     bool
	pending       *pendingReport
	lastReport    time.Time
	lastReportLog time.Time
}

type pendingReport struct {
	api     *backup.API
	p       backup.Progress
	retried bool // a rate-limited report is retried once, then dropped
}
type Snapshot struct {
	Server    string           `json:"server"`
	Status    string           `json:"status"`
	Paired    bool             `json:"paired"`
	Paused    bool             `json:"paused"`
	AllowHTTP bool             `json:"allowHTTP"`
	Bandwidth int64            `json:"bandwidth"`
	Autostart bool             `json:"autostart"`
	Mappings  []backup.Mapping `json:"mappings"`
	Events    []backup.Event   `json:"events"`
	Progress  backup.Progress  `json:"progress"`
}

func newDesktop() (*Desktop, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	state, err := backup.OpenState(filepath.Join(dir, "FlexiBuckets", "backup.sqlite"))
	if err != nil {
		return nil, err
	}
	d := &Desktop{state: state, paused: state.Setting("paused") == "true"}
	if server := state.Setting("server"); server != "" {
		token, err := keyring.Get(keyService, keyAccount)
		if err != nil {
			d.report(backup.Event{Message: "Device token unavailable in the system keychain. Disconnect and pair again.", Error: true})
		} else {
			d.token = token
			d.api, err = backup.NewAPI(server, token, state.Setting("allowHTTP") == "true", d.bandwidth())
			if err != nil {
				d.report(backup.Event{Message: err.Error(), Error: true})
			}
		}
	}
	return d, nil
}
func (d *Desktop) bandwidth() int64 {
	n, _ := strconv.ParseInt(d.state.Setting("bandwidth"), 10, 64)
	return n
}

// report keeps one entry per file path, so the 100 most recent entries are
// distinct files rather than "Uploading" and "Backed up" pairs.
func (d *Desktop) report(e backup.Event) {
	d.eventsMu.Lock()
	defer d.eventsMu.Unlock()
	d.events = dedupeEvents(append(d.events, e))
	if len(d.events) > 100 {
		d.events = append([]backup.Event(nil), d.events[len(d.events)-100:]...)
	}
}
func (d *Desktop) trayStatus() (string, string, bool) {
	d.mu.Lock()
	paused, paired := d.paused, d.api != nil
	d.mu.Unlock()
	d.eventsMu.Lock()
	status, problem := backupStatus(paused, paired, d.events)
	d.eventsMu.Unlock()
	if label := progressLabel(d.currentProgress()); label != "" && paired && !paused {
		status = label
	}
	return status, problem, paused
}

// dedupeEvents keeps one event per non-empty path, the latest winning, in
// order of each entry's latest update. Events without a path (general
// errors) are kept as they are.
func dedupeEvents(events []backup.Event) []backup.Event {
	seen := map[string]bool{}
	out := make([]backup.Event, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Path != "" {
			if seen[e.Path] {
				continue
			}
			seen[e.Path] = true
		}
		out = append(out, e)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// progressLabel is the short status for the tray and the window badge while
// a backup run is active, or "" otherwise.
func progressLabel(p backup.Progress) string {
	switch p.State {
	case "scanning":
		return "Scanning"
	case "uploading":
		label := "Uploading"
		if p.BytesTotal > 0 {
			label += fmt.Sprintf(" · %d%%", min(100, p.BytesDone*100/p.BytesTotal))
		}
		if p.ETA != nil {
			label += " · " + formatETA(*p.ETA) + " left"
		}
		return label
	}
	return ""
}

func formatETA(seconds int64) string {
	switch {
	case seconds < 60:
		return fmt.Sprintf("%d s", max(1, seconds))
	case seconds < 3600:
		return fmt.Sprintf("%d min", (seconds+59)/60)
	}
	h, m := seconds/3600, (seconds%3600+59)/60
	if m == 60 {
		h, m = h+1, 0
	}
	if m == 0 {
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %d min", h, m)
}

func (d *Desktop) currentProgress() backup.Progress {
	d.progressMu.Lock()
	defer d.progressMu.Unlock()
	return d.progress
}

// setProgress records progress for Snapshot and pushes it to the server.
// It is called from the engine and must not block.
func (d *Desktop) setProgress(api *backup.API, p backup.Progress) {
	d.progressMu.Lock()
	d.progress = p
	d.progressMu.Unlock()
	if api == nil {
		return
	}
	d.reportMu.Lock()
	defer d.reportMu.Unlock()
	if d.reporting {
		d.pending = &pendingReport{api: api, p: p}
		return
	}
	d.reporting = true
	go d.sendReports(pendingReport{api: api, p: p})
}

// Reports are spaced about 3 s apart: each one also updates the device's
// last-seen time in the database, and the server refuses more than 1 per second.
var reportInterval = 3 * time.Second

// sendReports sends r, then any report that arrived meanwhile, keeping only
// the latest so the final state (for example idle or paused) is not lost.
func (d *Desktop) sendReports(r pendingReport) {
	for {
		d.reportMu.Lock()
		wait := reportInterval - time.Since(d.lastReport)
		d.reportMu.Unlock()
		if wait > 0 {
			time.Sleep(wait)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := r.api.ReportProgress(ctx, r.p)
		cancel()
		d.reportMu.Lock()
		d.lastReport = time.Now()
		var apiErr *backup.APIError
		if errors.As(err, &apiErr) && apiErr.Status == 429 {
			if d.pending == nil && !r.retried {
				r.retried = true
				d.pending = &r
			}
		} else if err != nil && time.Since(d.lastReportLog) > time.Minute {
			d.lastReportLog = time.Now()
			log.Printf("progress report failed: %v", err)
		}
		if d.pending == nil {
			d.reporting = false
			d.reportMu.Unlock()
			return
		}
		r, d.pending = *d.pending, nil
		d.reportMu.Unlock()
	}
}

func backupStatus(paused, paired bool, events []backup.Event) (string, string) {
	var problem string
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Error {
			problem = events[i].Message
			break
		}
	}
	if chars := []rune(problem); len(chars) > 100 {
		problem = string(chars[:100]) + "…"
	}
	if !paired {
		return "Not paired", problem
	}
	if paused {
		return "Paused", problem
	}
	if len(events) > 0 && events[len(events)-1].Message == "Uploading" {
		return "Uploading", problem
	}
	if len(events) > 0 && events[len(events)-1].Error {
		return "Needs attention", problem
	}
	return "Watching", problem
}

// start and stop are called with mu held, or during construction.
func (d *Desktop) start() {
	if d.paused && d.api != nil {
		d.markPaused()
	}
	if d.paused || d.api == nil || d.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.done = make(chan struct{})
	d.engine = backup.NewEngine(d.state, d.api, d.report)
	api := d.api
	d.engine.OnProgress = func(p backup.Progress) { d.setProgress(api, p) }
	engine, done := d.engine, d.done
	go func() { defer close(done); engine.Run(ctx) }()
}

// markPaused reports the paused state once. Called with mu held.
func (d *Desktop) markPaused() {
	p := d.currentProgress()
	if p.State == "paused" {
		return
	}
	p.State, p.File, p.FileBytes, p.FileSize, p.Speed, p.ETA = "paused", "", 0, 0, 0, nil
	p.UpdatedAt = time.Now()
	d.setProgress(d.api, p)
}
func (d *Desktop) stop() {
	if d.cancel != nil {
		d.cancel()
		<-d.done
		d.cancel = nil
		d.engine = nil
		d.done = nil
	}
}
func (d *Desktop) shutdown() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stop()
	_ = d.state.Close()
}
func (d *Desktop) Snapshot() Snapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	maps, _ := d.state.Mappings(context.Background())
	d.eventsMu.Lock()
	events := append([]backup.Event{}, d.events...)
	d.eventsMu.Unlock()
	status, _ := backupStatus(d.paused, d.api != nil, events)
	progress := d.currentProgress()
	if label := progressLabel(progress); label != "" && d.api != nil && !d.paused {
		status = label
	}
	autostart := false
	if d.app != nil {
		if st, err := d.app.Autostart.Status(); err == nil {
			autostart = st.Enabled
		}
	}
	return Snapshot{Server: d.state.Setting("server"), Status: status, Paired: d.api != nil, Paused: d.paused, AllowHTTP: d.state.Setting("allowHTTP") == "true",
		Bandwidth: d.bandwidth(), Autostart: autostart, Mappings: maps, Events: events, Progress: progress}
}
func (d *Desktop) Pair(server, code, name string, allowHTTP bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state.Setting("server") != "" {
		return errors.New("Disconnect the current server before pairing another")
	}
	api, err := backup.NewAPI(server, "", allowHTTP, d.bandwidth())
	if err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		name, _ = os.Hostname()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	token, err := api.Pair(ctx, strings.TrimSpace(code), name, runtime.GOOS)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(token, "fbdev_") {
		return errors.New("Server returned an invalid device token")
	}
	if err = keyring.Set(keyService, keyAccount, token); err != nil {
		return fmt.Errorf("Could not save token to the system keychain. Revoke the paired device in the web app: %w", err)
	}
	if err = d.state.SetSetting("allowHTTP", strconv.FormatBool(allowHTTP)); err == nil {
		err = d.state.SetSetting("server", strings.TrimRight(strings.TrimSpace(server), "/"))
	}
	if err != nil {
		_ = keyring.Delete(keyService, keyAccount)
		return err
	}
	d.token = token
	d.api, err = backup.NewAPI(server, token, allowHTTP, d.bandwidth())
	if err == nil {
		d.start()
	}
	return err
}
func (d *Desktop) Buckets() ([]backup.Bucket, error) {
	d.mu.Lock()
	api := d.api
	d.mu.Unlock()
	if api == nil {
		return nil, errors.New("Pair a server first")
	}
	return api.Buckets(context.Background())
}
func (d *Desktop) ChooseFolder() (string, error) {
	if d.app == nil {
		return "", errors.New("Desktop is not ready")
	}
	return d.app.Dialog.OpenFile().CanChooseFiles(false).CanChooseDirectories(true).AttachToWindow(d.window).PromptForSingleSelection()
}
func folderAllowed(prefixes []string, p string) bool {
	if prefixes == nil {
		return true
	}
	for _, a := range prefixes {
		if a == "" || p == a || strings.HasPrefix(p, a+"/") {
			return true
		}
	}
	return false
}
func (d *Desktop) AddMapping(local, bucket, prefix string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.api == nil {
		return errors.New("Pair a server first")
	}
	ctx := context.Background()
	bs, err := d.api.Buckets(ctx)
	if err != nil {
		return err
	}
	ok := false
	for _, b := range bs {
		if b.ID == bucket && folderAllowed(b.Prefixes, prefix) {
			ok = true
		}
	}
	if !ok {
		return errors.New("This folder is outside the approved bucket paths")
	}
	if _, err = d.state.AddMapping(ctx, local, bucket, prefix); err != nil {
		return err
	}
	if d.engine != nil {
		d.engine.Wake()
	}
	return nil
}
func (d *Desktop) RemoveMapping(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Stop any in-flight transfer before removing its checkpoint.
	d.stop()
	err := d.state.RemoveMapping(context.Background(), id)
	d.start()
	return err
}
func (d *Desktop) SetPaused(paused bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.state.SetSetting("paused", strconv.FormatBool(paused)); err != nil {
		return err
	}
	d.paused = paused
	if paused {
		d.stop()
		if d.api != nil {
			d.markPaused()
		}
	} else {
		d.start()
	}
	return nil
}
func (d *Desktop) SetBandwidth(bytesPerSecond int64) error {
	if bytesPerSecond < 0 || bytesPerSecond > 1<<40 {
		return errors.New("Invalid bandwidth limit")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.state.SetSetting("bandwidth", strconv.FormatInt(bytesPerSecond, 10)); err != nil {
		return err
	}
	d.stop()
	if d.api != nil {
		api, err := backup.NewAPI(d.state.Setting("server"), d.token, d.state.Setting("allowHTTP") == "true", bytesPerSecond)
		if err != nil {
			return err
		}
		d.api = api
	}
	d.start()
	return nil
}
func (d *Desktop) SetAutostart(enabled bool) error {
	if d.app == nil {
		return errors.New("Desktop is not ready")
	}
	if enabled {
		return d.app.Autostart.EnableWithOptions(application.AutostartOptions{Identifier: "com.flexibuckets.desktop", Arguments: []string{"--background"}})
	}
	return d.app.Autostart.Disable()
}

// Disconnect removes local mappings and the stored token. Local and remote
// files are untouched. Revoke the device separately in the web app.
func (d *Desktop) Disconnect() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stop()
	if err := keyring.Delete(keyService, keyAccount); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		d.start()
		return err
	}
	maps, err := d.state.Mappings(context.Background())
	if err != nil {
		return err
	}
	for _, m := range maps {
		if err = d.state.RemoveMapping(context.Background(), m.ID); err != nil {
			return err
		}
	}
	if err = d.state.SetSetting("server", ""); err != nil {
		return err
	}
	d.api = nil
	d.token = ""
	d.progressMu.Lock()
	d.progress = backup.Progress{}
	d.progressMu.Unlock()
	return nil
}
