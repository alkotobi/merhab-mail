package store

import (
	"context"
	"fmt"
	"os"
	"time"

	"merhabmail/internal/filter"
)

func (s *Store) Blacklist(ctx context.Context) ([]filter.Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, value FROM blacklist ORDER BY kind, value`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]filter.Entry, 0)
	for rows.Next() {
		var entry filter.Entry
		if err := rows.Scan(&entry.Kind, &entry.Value); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (s *Store) AddBlacklist(ctx context.Context, kind, value string) (filter.Entry, error) {
	k, err := filter.ParseKind(kind)
	if err != nil {
		return filter.Entry{}, err
	}
	entry, err := filter.New().Add(k, value)
	if err != nil {
		return filter.Entry{}, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO blacklist (kind, value, created_at) VALUES (?, ?, ?)
  ON CONFLICT(kind, value) DO NOTHING`, entry.Kind, entry.Value, time.Now().Unix())
	return entry, err
}

func (s *Store) RemoveBlacklist(ctx context.Context, kind, value string) (filter.Entry, error) {
	k, err := filter.ParseKind(kind)
	if err != nil {
		return filter.Entry{}, err
	}
	entry, err := filter.New().Add(k, value)
	if err != nil {
		return filter.Entry{}, err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM blacklist WHERE kind = ? AND value = ?`, entry.Kind, entry.Value)
	return entry, err
}

func (s *Store) LoadBlacklist(ctx context.Context) (*filter.List, error) {
	entries, err := s.Blacklist(ctx)
	if err != nil {
		return nil, err
	}
	list := filter.New()
	for _, entry := range entries {
		if _, err := list.Add(entry.Kind, entry.Value); err != nil {
			return nil, fmt.Errorf("load blacklist entry: %w", err)
		}
	}
	return list, nil
}

func (s *Store) ImportLegacyBlacklist(ctx context.Context, path string) (int, bool, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return 0, false, nil
	}
	list, err := filter.Load(path)
	if err != nil {
		return 0, false, err
	}
	entries := list.Entries()
	for _, entry := range entries {
		if _, err := s.AddBlacklist(ctx, string(entry.Kind), entry.Value); err != nil {
			return 0, false, err
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return len(entries), true, fmt.Errorf("remove legacy blacklist: %w", err)
	}
	return len(entries), true, nil
}
