package registry

import (
	"context"
	"database/sql"
	"fmt"
	"net/mail"
	"strings"
	"time"
)

type Contact struct {
	Email     string `json:"email"`
	Name      string `json:"name"`
	Source    string `json:"source,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
}

func NormalizeEmail(value string) (string, error) {
	address, err := mail.ParseAddress(strings.TrimSpace(value))
	if err != nil {
		return "", fmt.Errorf("invalid email address")
	}
	return strings.ToLower(address.Address), nil
}

func (r *DB) Contacts(ctx context.Context) ([]Contact, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT email, name, source, created_at, updated_at FROM contacts ORDER BY name, email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	contacts := make([]Contact, 0)
	for rows.Next() {
		var item Contact
		if err := rows.Scan(&item.Email, &item.Name, &item.Source, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		contacts = append(contacts, item)
	}
	return contacts, rows.Err()
}

func (r *DB) AddContact(ctx context.Context, email, name, source string) (Contact, error) {
	normalized, err := NormalizeEmail(email)
	if err != nil {
		return Contact{}, err
	}
	if strings.TrimSpace(source) == "" {
		source = "manual"
	}
	now := time.Now().Unix()
	_, err = r.db.ExecContext(ctx, `INSERT OR IGNORE INTO contacts (email, name, source, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, normalized, strings.TrimSpace(name), source, now, now)
	if err != nil {
		return Contact{}, err
	}
	if strings.TrimSpace(name) != "" {
		if _, err := r.db.ExecContext(ctx, `UPDATE contacts SET name = ?, updated_at = ? WHERE email = ? AND name = ''`, strings.TrimSpace(name), now, normalized); err != nil {
			return Contact{}, err
		}
	}
	return r.Contact(ctx, normalized)
}

func (r *DB) AddContacts(ctx context.Context, contacts []Contact) (int, error) {
	if len(contacts) == 0 {
		return 0, nil
	}
	added := 0
	now := time.Now().Unix()
	for _, item := range contacts {
		email, err := NormalizeEmail(item.Email)
		if err != nil {
			continue
		}
		source := strings.TrimSpace(item.Source)
		if source == "" {
			source = "manual"
		}
		result, err := r.db.ExecContext(ctx, `INSERT OR IGNORE INTO contacts (email, name, source, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, email, strings.TrimSpace(item.Name), source, now, now)
		if err != nil {
			return added, err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return added, err
		}
		if affected > 0 {
			added++
			continue
		}
		if strings.TrimSpace(item.Name) != "" {
			if _, err := r.db.ExecContext(ctx, `UPDATE contacts SET name = ?, updated_at = ? WHERE email = ? AND name = ''`, strings.TrimSpace(item.Name), now, email); err != nil {
				return added, err
			}
		}
	}
	return added, nil
}

func (r *DB) Contact(ctx context.Context, email string) (Contact, error) {
	normalized, err := NormalizeEmail(email)
	if err != nil {
		return Contact{}, err
	}
	var item Contact
	err = r.db.QueryRowContext(ctx, `SELECT email, name, source, created_at, updated_at FROM contacts WHERE email = ?`, normalized).Scan(
		&item.Email, &item.Name, &item.Source, &item.CreatedAt, &item.UpdatedAt,
	)
	return item, err
}

func (r *DB) RemoveContact(ctx context.Context, email string) error {
	normalized, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `DELETE FROM contacts WHERE email = ?`, normalized)
	return err
}

func (r *DB) SearchContacts(ctx context.Context, query string, limit int) ([]Contact, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	var rows *sql.Rows
	var err error
	if needle == "" {
		rows, err = r.db.QueryContext(ctx, `SELECT email, name, source, created_at, updated_at FROM contacts ORDER BY name, email LIMIT ?`, limit)
	} else {
		like := "%" + needle + "%"
		rows, err = r.db.QueryContext(ctx, `SELECT email, name, source, created_at, updated_at FROM contacts WHERE lower(email) LIKE ? OR lower(name) LIKE ? ORDER BY name, email LIMIT ?`, like, like, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	contacts := make([]Contact, 0)
	for rows.Next() {
		var item Contact
		if err := rows.Scan(&item.Email, &item.Name, &item.Source, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		contacts = append(contacts, item)
	}
	return contacts, rows.Err()
}
