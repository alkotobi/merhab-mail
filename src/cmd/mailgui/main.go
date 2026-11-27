package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	nativeview "github.com/GroupMerhab/nativeView/bindings/go"

	"merhabmail/internal/agent"
	"merhabmail/internal/app"
	"merhabmail/internal/bridge"
	"merhabmail/internal/config"
	"merhabmail/internal/debug"
	"merhabmail/internal/mail"
	"merhabmail/internal/uiserver"
	"merhabmail/static"
)

func main() {
	runtime.LockOSThread()
	debug.Log("main", "starting")

	cfg, err := config.Load()
	if err != nil {
		die(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	boot, err := app.Start(ctx, cfg)
	if err != nil {
		cancel()
		die(err)
	}
	mgr := mail.NewManager(ctx, boot.Registry, boot.Blacklist, app.DialSource, cfg.Limit, cfg.PreviewBytes)
	if err := mgr.QuickLoad(ctx); err != nil {
		debug.Log("main", "manager load failed: %v", err)
	}
	mgr.StartSyncWorkers(2)

	ui, err := uiserver.New(static.FS)
	if err != nil {
		_ = mgr.Close()
		_ = boot.Close()
		cancel()
		die(err)
	}
	nativeApp, err := nativeview.NewApp()
	if err != nil {
		_ = ui.Close()
		_ = mgr.Close()
		_ = boot.Close()
		cancel()
		die(err)
	}
	defer nativeApp.Destroy()

	win, err := nativeApp.CreateWindow(nativeview.WindowConfig{
		Title:     "Merhab Mail",
		Width:     1280,
		Height:    840,
		Resizable: true,
	})
	if err != nil {
		_ = ui.Close()
		_ = mgr.Close()
		_ = boot.Close()
		cancel()
		die(err)
	}

	emitter := bridge.NewEmitter(win)
	br := bridge.New(ctx, mgr, emitter)

	token, err := app.NewControlToken()
	if err == nil {
		err = app.WriteControlEndpoint(cfg, ui.Port(), token)
	}
	if err != nil {
		_ = ui.Close()
		_ = mgr.Close()
		_ = boot.Close()
		cancel()
		die(err)
	}
	projectDir := cfg.AgentDir
	if strings.TrimSpace(projectDir) == "" {
		if exe, err := os.Executable(); err == nil {
			projectDir = filepath.Dir(filepath.Dir(exe))
		} else if wd, err := os.Getwd(); err == nil {
			projectDir = wd
		}
	}
	if _, err := os.Stat(filepath.Join(projectDir, "bin", "mailcli")); err != nil {
		if wd, err := os.Getwd(); err == nil {
			projectDir = wd
		}
	}
	assistant := agent.New(ctx, cfg.OpenCodeBin, projectDir, cfg.AgentModel, br.Notify)
	br.AttachAgent(assistant)
	go func() { _ = assistant.Start(ctx) }()

	ui.SetControl(token, func(controlCtx context.Context, payload map[string]any) error {
		if action, ok := payload["action"].(string); ok && action == "select" {
			accountID, _ := payload["account_id"].(string)
			mailbox, _ := payload["mailbox"].(string)
			if accountID != "" && mailbox != "" {
				if _, err := mgr.Select(controlCtx, accountID, mailbox); err != nil {
					return err
				}
			}
		}
		br.NotifyChanged()
		if folders, err := mgr.Folders(controlCtx); err == nil {
			br.Notify("mail.folders.changed", folders)
		}
		return nil
	})

	var once sync.Once
	win.OnReady(func(w *nativeview.Window) {
		debug.Log("main", "OnReady fired")
		once.Do(func() {
			page := "index.html"
			if debug.Enabled() {
				page += "?debug=1"
			}
			url := ui.URL(page)
			debug.Log("main", "loading %s", url)
			w.LoadURL(url)
		})
	})
	win.OnMessage(func(_ *nativeview.Window, event, payload string) {
		br.Handle(event, payload)
	})
	win.OnClose(func(_ *nativeview.Window) {
		debug.Log("main", "window closing")
		cancel()
		emitter.Close()
		assistant.Close()
		_ = app.RemoveControlEndpoint(cfg)
		_ = ui.Close()
		_ = mgr.Close()
		_ = boot.Close()
		nativeApp.Quit()
	})

	if cfg.PollSeconds > 0 {
		go poll(ctx, br, cfg.PollSeconds)
	}

	win.Show()
	nativeApp.Run()

	cancel()
	emitter.Close()
	assistant.Close()
	_ = app.RemoveControlEndpoint(cfg)
	_ = ui.Close()
	_ = mgr.Close()
	_ = boot.Close()
}

func poll(ctx context.Context, br *bridge.Bridge, seconds int) {
	ticker := time.NewTicker(time.Duration(seconds) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			debug.Log("main", "poll tick")
			br.Refresh()
		}
	}
}

func die(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
