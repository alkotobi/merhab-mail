package store

import (
	"context"
	"database/sql"
	"errors"
)

type Attachment struct {
	Mailbox     string
	UIDValidity uint32
	UID         uint32
	ID          string
	Filename    string
	ContentType string
	Size        int64
	Data        []byte
}

func (s *Store) UpsertAttachment(ctx context.Context, a Attachment) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO attachments (
  mailbox, uidvalidity, uid, part_id, filename, content_type, size, data
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(mailbox, uidvalidity, uid, part_id) DO UPDATE SET
  filename=excluded.filename, content_type=excluded.content_type,
  size=excluded.size, data=excluded.data`,
		a.Mailbox, a.UIDValidity, a.UID, a.ID, a.Filename, a.ContentType, a.Size, a.Data)
	return err
}

func (s *Store) ListAttachments(ctx context.Context, mailbox string, uidValidity, uid uint32) ([]Attachment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT part_id, filename, content_type, size FROM attachments
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ? ORDER BY part_id`, mailbox, uidValidity, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Attachment, 0)
	for rows.Next() {
		var a Attachment
		a.Mailbox = mailbox
		a.UIDValidity = uidValidity
		a.UID = uid
		if err := rows.Scan(&a.ID, &a.Filename, &a.ContentType, &a.Size); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAttachment(ctx context.Context, mailbox string, uidValidity, uid uint32, id string) (Attachment, error) {
	var a Attachment
	a.Mailbox = mailbox
	a.UIDValidity = uidValidity
	a.UID = uid
	a.ID = id
	err := s.db.QueryRowContext(ctx, `SELECT filename, content_type, size, data FROM attachments
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ? AND part_id = ?`, mailbox, uidValidity, uid, id).
		Scan(&a.Filename, &a.ContentType, &a.Size, &a.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return Attachment{}, sql.ErrNoRows
	}
	if err != nil {
		return Attachment{}, err
	}
	return a, nil
}

func (s *Store) DeleteAttachments(ctx context.Context, mailbox string, uidValidity uint32, uids []uint32) error {
	for _, uid := range uids {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM attachments
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, mailbox, uidValidity, uid); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteAttachmentsForMailbox(ctx context.Context, mailbox string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM attachments WHERE mailbox = ?`, mailbox)
	return err
}
