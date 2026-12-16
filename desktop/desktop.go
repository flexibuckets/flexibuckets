package main

import (
	"context"
	"errors"
	"fmt"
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
func (d *Desktop) report(e backup.Event) {
	d.eventsMu.Lock()
	defer d.eventsMu.Unlock()
	d.events = append(d.events, e)
	if len(d.events) > 100 {
		d.events = append([]backup.Event(nil), d.events[len(d.events)-100:]...)
	}
}
func (d *Desktop) trayStatus() (string, string, bool) {
	d.mu.Lock()
	paused, paired := d.paused, d.api != nil
	d.mu.Unlock()
	d.eventsMu.Lock()
	defer d.eventsMu.Unlock()
	status, problem := backupStatus(paused, paired, d.events)
	return status, problem, paused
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
	if d.paused || d.api == nil || d.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.done = make(chan struct{})
	d.engine = backup.NewEngine(d.state, d.api, d.report)
	engine, done := d.engine, d.done
	go func() { defer close(done); engine.Run(ctx) }()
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
	autostart := false
	if d.app != nil {
		if st, err := d.app.Autostart.Status(); err == nil {
			autostart = st.Enabled
		}
	}
	return Snapshot{Server: d.state.Setting("server"), Status: status, Paired: d.api != nil, Paused: d.paused, AllowHTTP: d.state.Setting("allowHTTP") == "true",
		Bandwidth: d.bandwidth(), Autostart: autostart, Mappings: maps, Events: events}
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
	return nil
}
