package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"merhabmail/internal/app"
	"merhabmail/internal/config"
	"merhabmail/internal/debug"
	"merhabmail/internal/oauth/google"
	"merhabmail/internal/registry"
	"merhabmail/internal/secret"

	"golang.org/x/term"
)

type result struct {
	OK      bool   `json:"ok"`
	Account string `json:"account"`
	Stored  bool   `json:"stored"`
	Auth    string `json:"auth_type,omitempty"`
	Message string `json:"message,omitempty"`
}

func main() {
	debug.Init("mailauth")
	debug.SetWriter(os.Stderr)
	debug.Info("auth", "starting args=%d", len(os.Args)-1)
	cfg, err := config.Load()
	if err != nil {
		fail(err)
	}
	fs := flag.NewFlagSet("mailauth", flag.ContinueOnError)
	set := fs.Bool("set", false, "store password in OS keyring")
	check := fs.Bool("check", false, "check whether auth is available")
	login := fs.Bool("login", false, "run OAuth2 login (Google)")
	logout := fs.Bool("logout", false, "delete stored OAuth2 refresh token")
	account := fs.String("account", "", "account id (or legacy keyring account/email)")
	clientID := fs.String("client-id", "", "OAuth client id (overrides env/account)")
	clientSecret := fs.String("client-secret", "", "OAuth client secret (overrides env)")
	provider := fs.String("provider", "google", "OAuth provider (google)")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if strings.TrimSpace(*account) == "" {
		*account = cfg.User
	}
	mode := "usage"
	switch {
	case *set:
		mode = "set"
	case *check:
		mode = "check"
	case *login:
		mode = "login"
	case *logout:
		mode = "logout"
	}
	debug.Info("auth", "mode=%s account_arg=%s provider=%s client_id_set=%t client_secret_set=%t", mode, *account, *provider, strings.TrimSpace(*clientID) != "", strings.TrimSpace(*clientSecret) != "")

	boot, _ := app.Start(context.Background(), cfg)
	var reg *registry.DB
	if boot != nil {
		reg = boot.Registry
		defer boot.Close()
	}
	acct, hasAcct := resolveAccount(context.Background(), reg, *account, cfg)
	if hasAcct {
		debug.Info("auth", "resolved account id=%s user=%s host=%s auth=%s", acct.ID, acct.User, acct.Host, acct.AuthType)
	} else {
		debug.Warn("auth", "account not resolved from registry; using raw account arg=%s", *account)
	}

	switch {
	case *set:
		id := *account
		if hasAcct {
			id = acct.ID
		}
		password, err := readPassword(os.Stdin)
		if err != nil {
			fail(err)
		}
		if err := secret.StorePassword(id, password); err != nil {
			fail(err)
		}
		debug.Info("auth", "password stored account=%s", id)
		emit(result{OK: true, Account: id, Stored: true, Auth: registry.AuthPassword, Message: "password stored in OS keyring"})
	case *login:
		if strings.ToLower(strings.TrimSpace(*provider)) != registry.OAuthGoogle {
			fail(fmt.Errorf("unsupported oauth provider %q", *provider))
		}
		if !hasAcct {
			fail(fmt.Errorf("account %q not found; add it first with mailcli accounts add", *account))
		}
		oauthCfg := google.ConfigFromEnv()
		if strings.TrimSpace(*clientID) != "" {
			oauthCfg.ClientID = strings.TrimSpace(*clientID)
		}
		if strings.TrimSpace(*clientSecret) != "" {
			oauthCfg.ClientSecret = strings.TrimSpace(*clientSecret)
		}
		if strings.TrimSpace(oauthCfg.ClientID) == "" && strings.TrimSpace(acct.OAuthClientID) != "" {
			oauthCfg.ClientID = strings.TrimSpace(acct.OAuthClientID)
		}
		debug.Info("auth", "oauth login start account=%s host=%s has_client_id=%t has_client_secret=%t", acct.ID, acct.Host, strings.TrimSpace(oauthCfg.ClientID) != "", strings.TrimSpace(oauthCfg.ClientSecret) != "")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		tok, err := google.Login(ctx, oauthCfg, acct.User)
		if err != nil {
			fail(err)
		}
		if err := secret.StoreRefreshToken(acct.ID, tok.RefreshToken); err != nil {
			fail(err)
		}
		if oauthCfg.ClientID != "" && acct.OAuthClientID != oauthCfg.ClientID && reg != nil {
			acct.OAuthClientID = oauthCfg.ClientID
			acct.AuthType = registry.AuthOAuth2
			acct.OAuthProvider = registry.OAuthGoogle
			_, _ = reg.UpsertAccount(context.Background(), acct)
		}
		debug.Info("auth", "oauth token stored account=%s refresh_token_present=%t", acct.ID, strings.TrimSpace(tok.RefreshToken) != "")
		emit(result{OK: true, Account: acct.ID, Stored: true, Auth: registry.AuthOAuth2, Message: "oauth refresh token stored in OS keyring"})
	case *logout:
		id := *account
		if hasAcct {
			id = acct.ID
		}
		if err := secret.DeleteRefreshToken(id); err != nil {
			fail(err)
		}
		debug.Info("auth", "oauth token removed account=%s", id)
		emit(result{OK: true, Account: id, Stored: false, Auth: registry.AuthOAuth2, Message: "oauth refresh token removed"})
	case *check:
		if hasAcct {
			stored := false
			switch strings.ToLower(strings.TrimSpace(acct.AuthType)) {
			case registry.AuthOAuth2:
				stored = secret.RefreshTokenExists(acct.ID)
			default:
				stored, _ = secret.PasswordExists(acct.ID, acct.KeyringAccount)
			}
			debug.Info("auth", "check account=%s auth=%s stored=%t", acct.ID, acct.AuthType, stored)
			emit(result{OK: true, Account: acct.ID, Stored: stored, Auth: acct.AuthType})
			return
		}
		stored, _ := secret.PasswordExists(*account, *account)
		debug.Info("auth", "check legacy account=%s auth=password stored=%t", *account, stored)
		emit(result{OK: true, Account: *account, Stored: stored, Auth: registry.AuthPassword})
	default:
		fmt.Fprintln(os.Stderr, "usage: mailauth --set|--check|--login|--logout [--account ID|USER] [--client-id ID] [--client-secret SECRET]")
		os.Exit(2)
	}
}

func resolveAccount(ctx context.Context, reg *registry.DB, name string, cfg *config.Config) (registry.Account, bool) {
	if reg == nil {
		return registry.Account{}, false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return registry.Account{}, false
	}
	if a, err := reg.GetAccount(ctx, name); err == nil {
		return a, true
	}
	accounts, err := reg.ListAccounts(ctx, false)
	if err != nil {
		return registry.Account{}, false
	}
	for _, a := range accounts {
		if strings.EqualFold(a.ID, name) || strings.EqualFold(a.Name, name) || strings.EqualFold(a.User, name) || strings.EqualFold(a.KeyringAccount, name) {
			return a, true
		}
	}
	_ = cfg
	return registry.Account{}, false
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
	debug.Error("auth", "failed: %v", err)
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
