package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type migration struct {
	version int
	name    string
	sql     string
}

var migrations = []migration{
	{version: 1, name: "initial", sql: schemaV1},
	{version: 2, name: "smtp", sql: schemaV2},
	{version: 3, name: "contacts", sql: schemaV3},
	{version: 4, name: "oauth", sql: schemaV4},
	{version: 5, name: "folder_fetched_count", sql: schemaV5},
	{version: 6, name: "memory_tools", sql: schemaV6},
	{version: 7, name: "folder_sync_cursors", sql: schemaV7},
}

const schemaV7 = `
ALTER TABLE folders ADD COLUMN uid_next INTEGER NOT NULL DEFAULT 0;
ALTER TABLE folders ADD COLUMN highest_mod_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE folders ADD COLUMN last_full_sync_at INTEGER NOT NULL DEFAULT 0;
`

const schemaV6 = `
CREATE TABLE IF NOT EXISTS memories (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  scope TEXT NOT NULL DEFAULT 'general',
  account_id TEXT NOT NULL DEFAULT '',
  folder TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT 'preference',
  topic TEXT NOT NULL DEFAULT '',
  text TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT 'user_request',
  active INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_memories_scope
  ON memories (scope, account_id, folder, text);

CREATE INDEX IF NOT EXISTS idx_memories_topic ON memories (topic);

CREATE TABLE IF NOT EXISTS custom_tools (
  name TEXT PRIMARY KEY,
  description TEXT NOT NULL DEFAULT '',
  script_path TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
`

const schemaV5 = `
ALTER TABLE folders ADD COLUMN fetched_count INTEGER NOT NULL DEFAULT 0;
`

const schemaV4 = `
ALTER TABLE accounts ADD COLUMN auth_type TEXT NOT NULL DEFAULT 'password';
ALTER TABLE accounts ADD COLUMN oauth_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE accounts ADD COLUMN oauth_client_id TEXT NOT NULL DEFAULT '';
`

const schemaV3 = `
CREATE TABLE IF NOT EXISTS contacts (
  email TEXT PRIMARY KEY,
  name TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT 'manual',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_contacts_name ON contacts (name);
`

const schemaV2 = `
ALTER TABLE accounts ADD COLUMN smtp_host TEXT NOT NULL DEFAULT '';
ALTER TABLE accounts ADD COLUMN smtp_port INTEGER NOT NULL DEFAULT 587;
ALTER TABLE accounts ADD COLUMN smtp_security TEXT NOT NULL DEFAULT 'starttls';
ALTER TABLE accounts ADD COLUMN smtp_user TEXT NOT NULL DEFAULT '';
`

const schemaV1 = `
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS blacklist (
  kind TEXT NOT NULL,
  value TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (kind, value)
);

CREATE TABLE IF NOT EXISTS accounts (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  host TEXT NOT NULL,
  port INTEGER NOT NULL,
  user TEXT NOT NULL,
  security TEXT NOT NULL,
  default_mailbox TEXT NOT NULL,
  keyring_account TEXT NOT NULL,
  db_path TEXT NOT NULL,
  limit_count INTEGER NOT NULL DEFAULT 100,
  preview_bytes INTEGER NOT NULL DEFAULT 2048,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_accounts_name ON accounts (name);

CREATE TABLE IF NOT EXISTS folders (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  delimiter TEXT NOT NULL DEFAULT '',
  attributes TEXT NOT NULL DEFAULT '[]',
  selectable INTEGER NOT NULL DEFAULT 1,
  sync_enabled INTEGER NOT NULL DEFAULT 1,
  uidvalidity INTEGER NOT NULL DEFAULT 0,
  uid_count INTEGER NOT NULL DEFAULT 0,
  last_synced_at INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE (account_id, name)
);

CREATE INDEX IF NOT EXISTS idx_folders_account ON folders (account_id, selectable, sync_enabled);
`

func (r *DB) Migrate(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS _migrations (
  version INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  applied_at INTEGER NOT NULL
)`); err != nil {
		return fmt.Errorf("create registry migrations table: %w", err)
	}
	for _, m := range migrations {
		var exists int
		err := r.db.QueryRowContext(ctx, `SELECT 1 FROM _migrations WHERE version = ?`, m.version).Scan(&exists)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("check registry migration %d: %w", m.version, err)
		}
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin registry migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply registry migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO _migrations (version, name, applied_at) VALUES (?, ?, strftime('%s','now'))`, m.version, m.name); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record registry migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit registry migration %d: %w", m.version, err)
		}
	}
	return nil
}
