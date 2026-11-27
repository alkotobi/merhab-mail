package registry

import (
	"context"
	"errors"
	"os"
	"time"

	"merhabmail/internal/filter"
)

func (r *DB) Blacklist(ctx context.Context) ([]filter.Entry, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT kind, value FROM blacklist ORDER BY kind, value`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]filter.Entry, 0)
	for rows.Next() {
		var kind, value string
		if err := rows.Scan(&kind, &value); err != nil {
			return nil, err
		}
		entries = append(entries, filter.Entry{Kind: filter.Kind(kind), Value: value})
	}
	return entries, rows.Err()
}

func (r *DB) AddBlacklist(ctx context.Context, kind, value string) (filter.Entry, error) {
	k, err := filter.ParseKind(kind)
	if err != nil {
		return filter.Entry{}, err
	}
	entry, err := filter.New().Add(k, value)
	if err != nil {
		return filter.Entry{}, err
	}
	if _, err := r.db.ExecContext(ctx, `INSERT OR IGNORE INTO blacklist (kind, value, created_at) VALUES (?, ?, ?)`, string(entry.Kind), entry.Value, time.Now().Unix()); err != nil {
		return filter.Entry{}, err
	}
	return entry, nil
}

func (r *DB) RemoveBlacklist(ctx context.Context, kind, value string) (filter.Entry, error) {
	k, err := filter.ParseKind(kind)
	if err != nil {
		return filter.Entry{}, err
	}
	entry, err := filter.New().Remove(k, value)
	if err != nil {
		return filter.Entry{}, err
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM blacklist WHERE kind = ? AND value = ?`, string(entry.Kind), entry.Value); err != nil {
		return filter.Entry{}, err
	}
	return entry, nil
}

func (r *DB) ImportEntries(ctx context.Context, entries []filter.Entry) (int, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range entries {
		result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO blacklist (kind, value, created_at) VALUES (?, ?, ?)`, string(entry.Kind), entry.Value, time.Now().Unix())
		if err != nil {
			_ = tx.Rollback()
			return 0, err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			_ = tx.Rollback()
			return 0, err
		}
		count += int(affected)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

func (r *DB) ImportLegacyBlacklist(ctx context.Context, path string) (int, error) {
	list, err := filter.Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	entries := list.Entries()
	count, err := r.ImportEntries(ctx, entries)
	if err != nil {
		return 0, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return count, err
	}
	return count, nil
}
