package app

import (
	"context"
	"fmt"

	"merhabmail/internal/config"
	"merhabmail/internal/filter"
	"merhabmail/internal/registry"
)

type Bootstrap struct {
	Registry  *registry.DB
	Accounts  []registry.Account
	Blacklist *filter.List
}

func Start(ctx context.Context, cfg *config.Config) (*Bootstrap, error) {
	reg, err := registry.Open(cfg.CentralDBPath())
	if err != nil {
		return nil, err
	}
	accounts, err := reg.ListAccounts(ctx, true)
	if err != nil {
		_ = reg.Close()
		return nil, err
	}
	if len(accounts) == 0 {
		account, err := reg.UpsertAccount(ctx, registry.Account{
			ID:             registry.AccountID(cfg.User, cfg.Host),
			Name:           cfg.User,
			Host:           cfg.Host,
			Port:           cfg.Port,
			User:           cfg.User,
			Security:       cfg.Security,
			SMTPHost:       cfg.SMTPHost,
			SMTPPort:       cfg.SMTPPort,
			SMTPSecurity:   cfg.SMTPSecurity,
			SMTPUser:       cfg.SMTPUser,
			DefaultMailbox: cfg.Mailbox,
			KeyringAccount: cfg.User,
			DBPath:         cfg.DBPath(),
			Limit:          cfg.Limit,
			PreviewBytes:   cfg.PreviewBytes,
			Enabled:        true,
		})
		if err != nil {
			_ = reg.Close()
			return nil, err
		}
		accounts = []registry.Account{account}
	}
	if err := importLegacyBlacklist(ctx, reg, cfg); err != nil {
		_ = reg.Close()
		return nil, err
	}
	if err := importAccountBlacklists(ctx, reg, accounts); err != nil {
		_ = reg.Close()
		return nil, err
	}
	entries, err := reg.Blacklist(ctx)
	if err != nil {
		_ = reg.Close()
		return nil, err
	}
	list := filter.New()
	for _, entry := range entries {
		if _, err := list.Add(entry.Kind, entry.Value); err != nil {
			_ = reg.Close()
			return nil, err
		}
	}
	return &Bootstrap{Registry: reg, Accounts: accounts, Blacklist: list}, nil
}

func (b *Bootstrap) Close() error {
	if b == nil || b.Registry == nil {
		return nil
	}
	return b.Registry.Close()
}

func importLegacyBlacklist(ctx context.Context, reg *registry.DB, cfg *config.Config) error {
	const key = "legacy_blacklist_file_imported"
	done, ok, err := reg.Meta(ctx, key)
	if err != nil {
		return err
	}
	if ok && done == "1" {
		return nil
	}
	if _, err := reg.ImportLegacyBlacklist(ctx, cfg.BlacklistPath()); err != nil {
		return fmt.Errorf("import legacy blacklist file: %w", err)
	}
	return reg.SetMeta(ctx, key, "1")
}

func importAccountBlacklists(ctx context.Context, reg *registry.DB, accounts []registry.Account) error {
	for _, account := range accounts {
		key := "legacy_db_blacklist_imported:" + account.ID
		done, ok, err := reg.Meta(ctx, key)
		if err != nil {
			return err
		}
		if ok && done == "1" {
			continue
		}
		entries, err := readStoreBlacklist(ctx, account.DBPath)
		if err != nil {
			return err
		}
		if _, err := reg.ImportEntries(ctx, entries); err != nil {
			return err
		}
		if err := reg.SetMeta(ctx, key, "1"); err != nil {
			return err
		}
	}
	return nil
}
