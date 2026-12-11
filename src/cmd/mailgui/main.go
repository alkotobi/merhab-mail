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
	debug.Init("mailgui")
	debug.SetWriter(os.Stdout)
	debug.Info("main", "starting pid=%d go=%s", os.Getpid(), runtime.Version())

	cfg, err := config.Load()
	if err != nil {
		die(err)
	}
	debug.Info("main", "config loaded dir=%s central_db=%s poll_seconds=%d limit=%d preview_bytes=%d", cfg.Dir, cfg.CentralDBPath(), cfg.PollSeconds, cfg.Limit, cfg.PreviewBytes)
	ctx, cancel := context.WithCancel(context.Background())
	boot, err := app.Start(ctx, cfg)
	if err != nil {
		cancel()
		die(err)
	}
	debug.Info("main", "bootstrap done accounts=%d", len(boot.Accounts))
	mgr := mail.NewManager(ctx, boot.Registry, boot.Blacklist, app.DialSource, cfg.Limit, cfg.PreviewBytes)
	if err := mgr.QuickLoad(ctx); err != nil {
		debug.Error("main", "manager quick load failed: %v", err)
	} else {
		debug.Info("main", "manager quick load complete")
	}
	mgr.StartSyncWorkers(3)
	debug.Info("main", "sync workers started count=3")

	ui, err := uiserver.New(static.FS)
	if err != nil {
		_ = mgr.Close()
		_ = boot.Close()
		cancel()
		die(err)
	}
	debug.Info("main", "ui server listening port=%d", ui.Port())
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
	debug.Info("main", "window created")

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
	debug.Info("main", "control endpoint written port=%d", ui.Port())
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
	assistant.SetStore(boot.Registry)
	br.AttachAgent(assistant)
	go func() {
		debug.Info("main", "assistant start requested")
		if err := assistant.Start(ctx); err != nil {
			debug.Error("main", "assistant start error: %v", err)
		}
	}()

	ui.SetControl(token, func(controlCtx context.Context, payload map[string]any) error {
		action, _ := payload["action"].(string)
		debug.Info("control", "request action=%s", action)
		if action == "select" {
			accountID, _ := payload["account_id"].(string)
			mailbox, _ := payload["mailbox"].(string)
			if accountID != "" && mailbox != "" {
				debug.Info("control", "select account=%s mailbox=%s", accountID, mailbox)
				if _, err := mgr.Select(controlCtx, accountID, mailbox); err != nil {
					debug.Error("control", "select failed account=%s mailbox=%s err=%v", accountID, mailbox, err)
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
		debug.Info("main", "window ready")
		once.Do(func() {
			page := "index.html"
			if debug.Enabled() {
				page += "?debug=1"
			}
			url := ui.URL(page)
			debug.Info("main", "loading ui url=%s", url)
			w.LoadURL(url)
		})
	})
	win.OnMessage(func(_ *nativeview.Window, event, payload string) {
		br.Handle(event, payload)
	})
	win.OnClose(func(_ *nativeview.Window) {
		debug.Info("main", "window closing; shutting down")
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
		debug.Info("main", "polling enabled interval=%ds", cfg.PollSeconds)
		go poll(ctx, br, cfg.PollSeconds)
	} else {
		debug.Info("main", "polling disabled")
	}

	debug.Info("main", "showing window")
	win.Show()
	nativeApp.Run()

	debug.Info("main", "event loop exited; cleanup")
	cancel()
	emitter.Close()
	assistant.Close()
	_ = app.RemoveControlEndpoint(cfg)
	_ = ui.Close()
	_ = mgr.Close()
	_ = boot.Close()
	debug.Info("main", "shutdown complete")
}

func poll(ctx context.Context, br *bridge.Bridge, seconds int) {
	ticker := time.NewTicker(time.Duration(seconds) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			debug.Info("poll", "stopped")
			return
		case <-ticker.C:
			debug.Info("poll", "tick; triggering refresh")
			br.Refresh()
		}
	}
}

func die(err error) {
	debug.Error("main", "fatal: %v", err)
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
