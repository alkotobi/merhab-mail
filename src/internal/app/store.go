package app

import (
	"context"
	"fmt"

	"merhabmail/internal/filter"
	"merhabmail/internal/store"
)

func readStoreBlacklist(ctx context.Context, path string) ([]filter.Entry, error) {
	st, err := store.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open account database %s: %w", path, err)
	}
	defer func() { _ = st.Close() }()
	rows, err := st.DB().QueryContext(ctx, `SELECT kind, value FROM blacklist`)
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
