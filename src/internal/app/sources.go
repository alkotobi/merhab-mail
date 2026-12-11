package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"

	"merhabmail/internal/config"
	"merhabmail/internal/imapclient"
	"merhabmail/internal/oauth/google"
	"merhabmail/internal/registry"
	"merhabmail/internal/secret"
	"merhabmail/internal/smtpclient"
)

func AccountAddress(account registry.Account) string {
	return net.JoinHostPort(account.Host, strconv.Itoa(account.Port))
}

func DialSource(ctx context.Context, account registry.Account, mailbox string) (imapclient.Source, error) {
	if mailbox == "" {
		mailbox = account.DefaultMailbox
	}
	if mailbox == "" {
		mailbox = "INBOX"
	}
	params := imapclient.Params{
		Address:  AccountAddress(account),
		User:     account.User,
		Mailbox:  mailbox,
		Security: account.Security,
		AuthType: account.AuthType,
	}
	var oauth *google.Manager
	switch strings.ToLower(strings.TrimSpace(account.AuthType)) {
	case "", registry.AuthPassword:
		password, err := secret.Password(account.ID, account.KeyringAccount)
		if err != nil {
			return nil, fmt.Errorf("password for %s: %w", account.ID, err)
		}
		params.AuthType = registry.AuthPassword
		params.Password = password
	case registry.AuthOAuth2:
		mgr, err := googleTokenManager(account)
		if err != nil {
			return nil, err
		}
		oauth = mgr
		params.AuthType = registry.AuthOAuth2
		params.TokenSource = mgr.AccessToken
	default:
		return nil, fmt.Errorf("unsupported auth type %q", account.AuthType)
	}
	src, err := imapclient.Dial(ctx, params)
	if err != nil && oauth != nil && errors.Is(err, imapclient.ErrAuth) && !imapclient.IsConnectionLimit(err) {
		if _, refreshErr := oauth.ForceRefresh(ctx); refreshErr == nil {
			src, err = imapclient.Dial(ctx, params)
		}
	}
	return src, err
}

func SMTPConfig(account registry.Account) (smtpclient.Config, error) {
	host := strings.TrimSpace(account.SMTPHost)
	if host == "" {
		host = account.Host
	}
	port := account.SMTPPort
	if port < 1 {
		port = config.DefaultSMTPPort
	}
	security := strings.ToLower(strings.TrimSpace(account.SMTPSecurity))
	if security == "" {
		security = config.SecurityStartTLS
	}
	identity := strings.TrimSpace(account.SMTPUser)
	if identity == "" {
		identity = account.User
	}
	cfg := smtpclient.Config{
		Address:  net.JoinHostPort(host, strconv.Itoa(port)),
		Host:     host,
		Identity: identity,
		Security: security,
		AuthType: account.AuthType,
	}
	switch strings.ToLower(strings.TrimSpace(account.AuthType)) {
	case "", registry.AuthPassword:
		password, err := secret.Password(account.ID, account.KeyringAccount)
		if err != nil {
			return smtpclient.Config{}, fmt.Errorf("password for %s: %w", account.ID, err)
		}
		cfg.AuthType = registry.AuthPassword
		cfg.Password = password
	case registry.AuthOAuth2:
		ts, err := tokenSource(account)
		if err != nil {
			return smtpclient.Config{}, err
		}
		cfg.AuthType = registry.AuthOAuth2
		cfg.TokenSource = ts
	default:
		return smtpclient.Config{}, fmt.Errorf("unsupported auth type %q", account.AuthType)
	}
	return cfg, nil
}

var googleTokenManagers sync.Map

func tokenSource(account registry.Account) (func(context.Context) (string, error), error) {
	mgr, err := googleTokenManager(account)
	if err != nil {
		return nil, err
	}
	return mgr.AccessToken, nil
}

func googleTokenManager(account registry.Account) (*google.Manager, error) {
	provider := strings.ToLower(strings.TrimSpace(account.OAuthProvider))
	if provider == "" {
		provider = registry.OAuthGoogle
	}
	switch provider {
	case registry.OAuthGoogle:
		cfg := google.ConfigFromEnv()
		if strings.TrimSpace(account.OAuthClientID) != "" {
			cfg.ClientID = strings.TrimSpace(account.OAuthClientID)
		}
		if err := cfg.Validate(); err != nil {
			return nil, err
		}
		key := account.ID + "\x00" + cfg.ClientID
		if cached, ok := googleTokenManagers.Load(key); ok {
			return cached.(*google.Manager), nil
		}
		mgr := google.NewManager(account.ID, cfg)
		actual, _ := googleTokenManagers.LoadOrStore(key, mgr)
		return actual.(*google.Manager), nil
	default:
		return nil, fmt.Errorf("unsupported oauth provider %q", account.OAuthProvider)
	}
}

func DiscoverFolders(ctx context.Context, account registry.Account) ([]registry.MailboxInfo, error) {
	src, err := DialSource(ctx, account, account.DefaultMailbox)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	boxes, err := src.Mailboxes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]registry.MailboxInfo, 0, len(boxes))
	for _, box := range boxes {
		out = append(out, registry.MailboxInfo{
			Name:       box.Name,
			Delimiter:  box.Delimiter,
			Attributes: box.Attributes,
		})
	}
	return out, nil
}
