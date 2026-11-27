package app

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	"merhabmail/internal/config"
	"merhabmail/internal/imapclient"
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
	password, err := secret.Password(account.KeyringAccount)
	if err != nil {
		return nil, fmt.Errorf("password for %s: %w", account.ID, err)
	}
	return imapclient.Dial(ctx, imapclient.Params{
		Address:  AccountAddress(account),
		User:     account.User,
		Password: password,
		Mailbox:  mailbox,
		Security: account.Security,
	})
}

func SMTPConfig(account registry.Account) (smtpclient.Config, error) {
	password, err := secret.Password(account.KeyringAccount)
	if err != nil {
		return smtpclient.Config{}, fmt.Errorf("password for %s: %w", account.ID, err)
	}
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
	return smtpclient.Config{
		Address:  net.JoinHostPort(host, strconv.Itoa(port)),
		Host:     host,
		Identity: identity,
		Password: password,
		Security: security,
	}, nil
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
