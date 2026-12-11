package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type MailboxInfo struct {
	Name       string   `json:"name"`
	Delimiter  string   `json:"delimiter"`
	Attributes []string `json:"attributes"`
}

type Folder struct {
	ID             int64    `json:"id"`
	AccountID      string   `json:"account_id"`
	Name           string   `json:"name"`
	Delimiter      string   `json:"delimiter"`
	Attributes     []string `json:"attributes"`
	Selectable     bool     `json:"selectable"`
	SyncEnabled    bool     `json:"sync_enabled"`
	UIDValidity    uint32   `json:"uid_validity"`
	UIDCount       int      `json:"uid_count"`
	UIDNext        uint32   `json:"uid_next"`
	HighestModSeq  uint64   `json:"highest_mod_seq"`
	FetchedCount   int      `json:"fetched_count"`
	LastSyncedAt   int64    `json:"last_synced_at"`
	LastFullSyncAt int64    `json:"last_full_sync_at"`
	LastError      string   `json:"last_error"`
	CreatedAt      int64    `json:"created_at"`
	UpdatedAt      int64    `json:"updated_at"`
}

type FolderSyncState struct {
	UIDValidity    uint32
	UIDCount       int
	UIDNext        uint32
	HighestModSeq  uint64
	FetchedCount   int
	LastSyncedAt   int64
	LastFullSyncAt int64
	LastError      string
}

func IsSelectable(attributes []string) bool {
	for _, attr := range attributes {
		if strings.EqualFold(attr, "\\Noselect") || strings.EqualFold(attr, "\\NonExistent") {
			return false
		}
	}
	return true
}

func (r *DB) UpsertFolders(ctx context.Context, accountID string, boxes []MailboxInfo) error {
	if strings.TrimSpace(accountID) == "" {
		return fmt.Errorf("account id is empty")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	ts := time.Now().Unix()
	for _, box := range boxes {
		if strings.TrimSpace(box.Name) == "" {
			continue
		}
		attrs, err := json.Marshal(box.Attributes)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		selectable := boolInt(IsSelectable(box.Attributes))
		_, err = tx.ExecContext(ctx, `
INSERT INTO folders (account_id, name, delimiter, attributes, selectable, sync_enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(account_id, name) DO UPDATE SET
  delimiter = excluded.delimiter,
  attributes = excluded.attributes,
  selectable = excluded.selectable,
  sync_enabled = excluded.sync_enabled,
  updated_at = excluded.updated_at`,
			accountID, box.Name, box.Delimiter, string(attrs), selectable, selectable, ts, ts)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (r *DB) DeactivateMissingFolders(ctx context.Context, accountID string, names []string) error {
	folders, err := r.ListFolders(ctx, accountID, false)
	if err != nil {
		return err
	}
	keep := make(map[string]bool, len(names))
	for _, name := range names {
		keep[name] = true
	}
	for _, folder := range folders {
		if !keep[folder.Name] && folder.Selectable {
			if _, err := r.db.ExecContext(ctx, `UPDATE folders SET selectable = 0, sync_enabled = 0, updated_at = ? WHERE id = ?`, time.Now().Unix(), folder.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *DB) ListFolders(ctx context.Context, accountID string, enabledOnly bool) ([]Folder, error) {
	query := `SELECT id, account_id, name, delimiter, attributes, selectable, sync_enabled, uidvalidity, uid_count, uid_next, highest_mod_seq, fetched_count, last_synced_at, last_full_sync_at, last_error, created_at, updated_at FROM folders WHERE 1=1`
	args := make([]any, 0, 2)
	if accountID != "" {
		query += ` AND account_id = ?`
		args = append(args, accountID)
	}
	if enabledOnly {
		query += ` AND selectable = 1 AND sync_enabled = 1`
	}
	query += ` ORDER BY account_id, name`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	folders := make([]Folder, 0)
	for rows.Next() {
		folder, err := scanFolder(rows.Scan)
		if err != nil {
			return nil, err
		}
		folders = append(folders, folder)
	}
	return folders, rows.Err()
}

func (r *DB) GetFolder(ctx context.Context, accountID, name string) (Folder, error) {
	var folder Folder
	var raw string
	var selectable, syncEnabled int
	err := r.db.QueryRowContext(ctx, `SELECT id, account_id, name, delimiter, attributes, selectable, sync_enabled, uidvalidity, uid_count, uid_next, highest_mod_seq, fetched_count, last_synced_at, last_full_sync_at, last_error, created_at, updated_at FROM folders WHERE account_id = ? AND name = ?`, accountID, name).
		Scan(&folder.ID, &folder.AccountID, &folder.Name, &folder.Delimiter, &raw, &selectable, &syncEnabled, &folder.UIDValidity, &folder.UIDCount, &folder.UIDNext, &folder.HighestModSeq, &folder.FetchedCount, &folder.LastSyncedAt, &folder.LastFullSyncAt, &folder.LastError, &folder.CreatedAt, &folder.UpdatedAt)
	if err != nil {
		return Folder{}, err
	}
	folder.Attributes = decodeAttributes(raw)
	folder.Selectable = selectable != 0
	folder.SyncEnabled = syncEnabled != 0
	return folder, nil
}

func (r *DB) SetFolderSyncState(ctx context.Context, accountID, name string, state FolderSyncState) error {
	_, err := r.db.ExecContext(ctx, `UPDATE folders SET uidvalidity = ?, uid_count = ?, uid_next = ?, highest_mod_seq = ?, fetched_count = ?, last_synced_at = ?, last_full_sync_at = ?, last_error = ?, updated_at = ? WHERE account_id = ? AND name = ?`,
		state.UIDValidity, state.UIDCount, state.UIDNext, state.HighestModSeq, state.FetchedCount, state.LastSyncedAt, state.LastFullSyncAt, state.LastError, time.Now().Unix(), accountID, name)
	return err
}

func (r *DB) SetFolderSyncEnabled(ctx context.Context, accountID, name string, enabled bool) error {
	_, err := r.db.ExecContext(ctx, `UPDATE folders SET sync_enabled = ?, updated_at = ? WHERE account_id = ? AND name = ?`, boolInt(enabled), time.Now().Unix(), accountID, name)
	return err
}

func scanFolder(scan scanner) (Folder, error) {
	var folder Folder
	var raw string
	var selectable, syncEnabled int
	if err := scan(&folder.ID, &folder.AccountID, &folder.Name, &folder.Delimiter, &raw, &selectable, &syncEnabled, &folder.UIDValidity, &folder.UIDCount, &folder.UIDNext, &folder.HighestModSeq, &folder.FetchedCount, &folder.LastSyncedAt, &folder.LastFullSyncAt, &folder.LastError, &folder.CreatedAt, &folder.UpdatedAt); err != nil {
		return Folder{}, err
	}
	folder.Attributes = decodeAttributes(raw)
	folder.Selectable = selectable != 0
	folder.SyncEnabled = syncEnabled != 0
	return folder, nil
}

func decodeAttributes(raw string) []string {
	attrs := []string{}
	if strings.TrimSpace(raw) == "" {
		return attrs
	}
	if err := json.Unmarshal([]byte(raw), &attrs); err != nil {
		return []string{}
	}
	return attrs
}
