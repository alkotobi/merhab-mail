package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

type Account struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	User           string `json:"user"`
	Security       string `json:"security"`
	SMTPHost       string `json:"smtp_host"`
	SMTPPort       int    `json:"smtp_port"`
	SMTPSecurity   string `json:"smtp_security"`
	SMTPUser       string `json:"smtp_user"`
	DefaultMailbox string `json:"default_mailbox"`
	KeyringAccount string `json:"keyring_account"`
	DBPath         string `json:"db_path"`
	Limit          int    `json:"limit"`
	PreviewBytes   int    `json:"preview_bytes"`
	Enabled        bool   `json:"enabled"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

func AccountID(user, host string) string {
	base := strings.ToLower(strings.TrimSpace(user))
	if i := strings.IndexByte(base, '@'); i > 0 {
		base = base[:i]
	}
	if base == "" {
		base = "account"
	}
	var b strings.Builder
	lastDash := false
	for _, r := range base {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if !ok {
			r = '-'
		}
		if r == '-' && lastDash {
			continue
		}
		lastDash = r == '-'
		b.WriteRune(r)
	}
	slug := strings.Trim(b.String(), "-_")
	if slug == "" {
		slug = "account"
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(host)) + "\x00" + strings.ToLower(strings.TrimSpace(user))))
	return slug + "-" + hex.EncodeToString(sum[:4])
}

func AccountDBPath(dir, id string) string {
	return filepath.Join(dir, "accounts", id+".db")
}

func (r *DB) UpsertAccount(ctx context.Context, a Account) (Account, error) {
	if strings.TrimSpace(a.ID) == "" {
		return Account{}, fmt.Errorf("account id is empty")
	}
	if strings.TrimSpace(a.Name) == "" {
		a.Name = a.ID
	}
	if strings.TrimSpace(a.KeyringAccount) == "" {
		a.KeyringAccount = a.User
	}
	if strings.TrimSpace(a.DefaultMailbox) == "" {
		a.DefaultMailbox = "INBOX"
	}
	if a.Port < 1 || a.Port > 65535 {
		return Account{}, fmt.Errorf("invalid account port %d", a.Port)
	}
	if strings.TrimSpace(a.SMTPHost) == "" {
		a.SMTPHost = strings.TrimSpace(a.Host)
	}
	if a.SMTPPort < 1 || a.SMTPPort > 65535 {
		a.SMTPPort = 587
	}
	if strings.TrimSpace(a.SMTPSecurity) == "" {
		a.SMTPSecurity = "starttls"
	}
	if a.SMTPSecurity != "tls" && a.SMTPSecurity != "starttls" {
		return Account{}, fmt.Errorf("invalid smtp security %q", a.SMTPSecurity)
	}
	if strings.TrimSpace(a.SMTPUser) == "" {
		a.SMTPUser = strings.TrimSpace(a.User)
	}
	if a.Limit < 1 {
		a.Limit = 100
	}
	if a.PreviewBytes < 0 {
		a.PreviewBytes = 0
	}
	ts := time.Now().Unix()
	if a.CreatedAt == 0 {
		a.CreatedAt = ts
	}
	a.UpdatedAt = ts
	_, err := r.db.ExecContext(ctx, `
INSERT INTO accounts (id, name, host, port, user, security, smtp_host, smtp_port, smtp_security, smtp_user, default_mailbox, keyring_account, db_path, limit_count, preview_bytes, enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  name = excluded.name,
  host = excluded.host,
  port = excluded.port,
  user = excluded.user,
  security = excluded.security,
  smtp_host = excluded.smtp_host,
  smtp_port = excluded.smtp_port,
  smtp_security = excluded.smtp_security,
  smtp_user = excluded.smtp_user,
  default_mailbox = excluded.default_mailbox,
  keyring_account = excluded.keyring_account,
  db_path = excluded.db_path,
  limit_count = excluded.limit_count,
  preview_bytes = excluded.preview_bytes,
  enabled = excluded.enabled,
  updated_at = excluded.updated_at`,
		a.ID, a.Name, a.Host, a.Port, a.User, a.Security, a.SMTPHost, a.SMTPPort, a.SMTPSecurity, a.SMTPUser,
		a.DefaultMailbox, a.KeyringAccount, a.DBPath, a.Limit, a.PreviewBytes, boolInt(a.Enabled), a.CreatedAt, a.UpdatedAt)
	if err != nil {
		return Account{}, err
	}
	return a, nil
}

func (r *DB) ListAccounts(ctx context.Context, enabledOnly bool) ([]Account, error) {
	query := `SELECT id, name, host, port, user, security, smtp_host, smtp_port, smtp_security, smtp_user, default_mailbox, keyring_account, db_path, limit_count, preview_bytes, enabled, created_at, updated_at FROM accounts`
	if enabledOnly {
		query += ` WHERE enabled = 1`
	}
	query += ` ORDER BY name, id`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	accounts := make([]Account, 0)
	for rows.Next() {
		a, err := scanAccount(rows.Scan)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	return accounts, rows.Err()
}

func (r *DB) GetAccount(ctx context.Context, id string) (Account, error) {
	var a Account
	var enabled int
	err := r.db.QueryRowContext(ctx, `SELECT id, name, host, port, user, security, smtp_host, smtp_port, smtp_security, smtp_user, default_mailbox, keyring_account, db_path, limit_count, preview_bytes, enabled, created_at, updated_at FROM accounts WHERE id = ?`, id).
		Scan(&a.ID, &a.Name, &a.Host, &a.Port, &a.User, &a.Security, &a.SMTPHost, &a.SMTPPort, &a.SMTPSecurity, &a.SMTPUser, &a.DefaultMailbox, &a.KeyringAccount, &a.DBPath, &a.Limit, &a.PreviewBytes, &enabled, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return Account{}, err
	}
	a.Enabled = enabled != 0
	return a, nil
}

func (r *DB) DeleteAccount(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, id)
	return err
}

type scanner func(dest ...any) error

func scanAccount(scan scanner) (Account, error) {
	var a Account
	var enabled int
	if err := scan(&a.ID, &a.Name, &a.Host, &a.Port, &a.User, &a.Security, &a.SMTPHost, &a.SMTPPort, &a.SMTPSecurity, &a.SMTPUser, &a.DefaultMailbox, &a.KeyringAccount, &a.DBPath, &a.Limit, &a.PreviewBytes, &enabled, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return Account{}, err
	}
	a.Enabled = enabled != 0
	return a, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
