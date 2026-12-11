package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"merhabmail/internal/cli"
	"merhabmail/internal/config"
	"merhabmail/internal/debug"
)

func main() {
	debug.Init("mailcli")
	debug.SetWriter(os.Stderr)
	debug.Info("cli", "starting args=%d", len(os.Args)-1)
	cfg, err := config.Load()
	if err != nil {
		debug.Error("cli", "config load failed: %v", err)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	debug.Info("cli", "config loaded cmd=%s dir=%s central_db=%s", cmd, cfg.Dir, cfg.CentralDBPath())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	start := time.Now()
	code := cli.New(cfg, os.Stdout, os.Stderr).Run(ctx, os.Args[1:])
	debug.Info("cli", "finished cmd=%s code=%d elapsed=%s", strings.TrimSpace(cmd), code, time.Since(start).Round(time.Millisecond))
	os.Exit(code)
}
