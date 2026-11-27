package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"merhabmail/internal/cli"
	"merhabmail/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	code := cli.New(cfg, os.Stdout, os.Stderr).Run(ctx, os.Args[1:])
	os.Exit(code)
}
