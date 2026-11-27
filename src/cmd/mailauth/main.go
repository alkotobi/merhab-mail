package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"merhabmail/internal/config"
	"merhabmail/internal/secret"

	"golang.org/x/term"
)

type result struct {
	OK      bool   `json:"ok"`
	Account string `json:"account"`
	Stored  bool   `json:"stored"`
	Message string `json:"message,omitempty"`
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		fail(err)
	}
	fs := flag.NewFlagSet("mailauth", flag.ContinueOnError)
	set := fs.Bool("set", false, "store password in OS keyring")
	check := fs.Bool("check", false, "check whether a password is available")
	account := fs.String("account", cfg.User, "mail account")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	switch {
	case *set:
		password, err := readPassword(os.Stdin)
		if err != nil {
			fail(err)
		}
		if err := secret.Store(*account, password); err != nil {
			fail(err)
		}
		emit(result{OK: true, Account: *account, Stored: true, Message: "password stored in OS keyring"})
	case *check:
		stored, err := secret.Exists(*account)
		if err != nil {
			fail(err)
		}
		emit(result{OK: true, Account: *account, Stored: stored})
	default:
		fmt.Fprintln(os.Stderr, "usage: mailauth --set | --check [--account USER]")
		os.Exit(2)
	}
}

func readPassword(in io.Reader) (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		data, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		if len(data) == 0 {
			return "", fmt.Errorf("password is empty")
		}
		return string(data), nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read password: %w", err)
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return "", fmt.Errorf("password is empty")
	}
	return password, nil
}

func emit(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
