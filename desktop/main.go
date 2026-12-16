package main

import (
	"embed"
	"io/fs"
	"log"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed frontend/* assets/*
var assets embed.FS

func main() {
	d, err := newDesktop()
	if err != nil {
		log.Fatal(err)
	}
	frontend, err := fs.Sub(assets, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	var window application.Window
	stopping := make(chan struct{})
	app := application.New(application.Options{
		Name:        "FlexiBuckets Backup",
		Description: "One-way folder backup to FlexiBuckets",
		Services:    []application.Service{application.NewService(d)},
		Assets:      application.AssetOptions{Handler: application.BundledAssetFileServer(frontend)},
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		OnShutdown:  func() { close(stopping); d.shutdown() },
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.flexibuckets.desktop",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					window.Show()
					window.Focus()
				}
			},
		},
	})
	d.app = app
	d.start()
	hidden := len(os.Args) > 1 && os.Args[1] == "--background"
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "FlexiBuckets Backup", URL: "/", Width: 900, Height: 720, MinWidth: 600, MinHeight: 480, Hidden: hidden,
	})
	d.window = window
	var quitting atomic.Bool
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !quitting.Load() {
			window.Hide()
			e.Cancel()
		}
	})
	tray := app.SystemTray.New()
	tray.SetTooltip("FlexiBuckets Backup")
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(applicationIcon("assets/tray.png"))
	} else {
		tray.SetIcon(applicationIcon("assets/tray-color.png"))
	}
	menu := app.NewMenu()
	status := menu.Add("Status: Starting").SetEnabled(false)
	lastError := menu.Add("No recent errors").SetEnabled(false)
	menu.AddSeparator()
	menu.Add("Open FlexiBuckets Backup").OnClick(func(*application.Context) { window.Show(); window.Focus() })
	pause := menu.Add("Pause backup")
	pause.OnClick(func(*application.Context) { _ = d.SetPaused(!d.Snapshot().Paused) })
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { quitting.Store(true); app.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(func() { window.Show(); window.Focus() })
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopping:
				return
			case <-ticker.C:
				state, problem, paused := d.trayStatus()
				application.InvokeAsync(func() {
					status.SetLabel("Status: " + state)
					if problem == "" {
						lastError.SetLabel("No recent errors")
					} else {
						lastError.SetLabel("Last error: " + problem)
					}
					if paused {
						pause.SetLabel("Resume backup")
					} else {
						pause.SetLabel("Pause backup")
					}
					tray.SetTooltip("FlexiBuckets Backup · " + state)
				})
			}
		}
	}()
	if err = app.Run(); err != nil {
		log.Fatal(err)
	}
}
func applicationIcon(name string) []byte { b, _ := assets.ReadFile(name); return b }
