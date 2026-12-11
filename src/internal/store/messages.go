package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/mail"
	"strings"
	"time"

	"merhabmail/internal/filter"
)

type CachedMessage struct {
	Mailbox             string
	UIDValidity         uint32
	UID                 uint32
	From                string
	FromName            string
	Domain              string
	To                  string
	Subject             string
	Date                time.Time
	Flags               []string
	Seen                bool
	Preview             string
	HasBody             bool
	HasAttachments      bool
	AttachmentsCaptured bool
	Hidden              bool
}

func DomainOf(from string) string {
	addr := strings.ToLower(strings.TrimSpace(from))
	if parsed, err := mail.ParseAddress(addr); err == nil {
		addr = strings.ToLower(parsed.Address)
	}
	at := strings.LastIndex(addr, "@")
	if at < 0 {
		return ""
	}
	return addr[at+1:]
}

func (s *Store) Cached(ctx context.Context, mailbox string, uidValidity uint32) ([]CachedMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT from_addr, from_name, domain, to_addr, subject, date, flags, seen,
  preview, has_body, has_attachments, attachments_captured, hidden, uid FROM messages WHERE mailbox = ? AND uidvalidity = ?
  ORDER BY date DESC, uid DESC`, mailbox, uidValidity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CachedMessage, 0)
	for rows.Next() {
		var m CachedMessage
		var date int64
		var flags string
		var seen, hasBody, hasAttachments, captured, hidden int
		m.Mailbox = mailbox
		m.UIDValidity = uidValidity
		if err := rows.Scan(&m.From, &m.FromName, &m.Domain, &m.To, &m.Subject, &date, &flags,
			&seen, &m.Preview, &hasBody, &hasAttachments, &captured, &hidden, &m.UID); err != nil {
			return nil, err
		}
		m.Date = time.Unix(date, 0)
		m.Seen = seen != 0
		m.HasBody = hasBody != 0
		m.HasAttachments = hasAttachments != 0
		m.AttachmentsCaptured = captured != 0
		m.Hidden = hidden != 0
		if err := json.Unmarshal([]byte(flags), &m.Flags); err != nil {
			m.Flags = nil
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) CachedWindow(ctx context.Context, mailbox string, uidValidity uint32, limit int) ([]CachedMessage, error) {
	if limit < 1 {
		limit = 1
	}
	rows, err := s.db.QueryContext(ctx, `SELECT from_addr, from_name, domain, to_addr, subject, date, flags, seen,
  preview, has_body, has_attachments, attachments_captured, hidden, uid FROM messages WHERE mailbox = ? AND uidvalidity = ?
  ORDER BY date DESC, uid DESC LIMIT ?`, mailbox, uidValidity, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CachedMessage, 0, limit)
	for rows.Next() {
		var m CachedMessage
		var date int64
		var flags string
		var seen, hasBody, hasAttachments, captured, hidden int
		m.Mailbox = mailbox
		m.UIDValidity = uidValidity
		if err := rows.Scan(&m.From, &m.FromName, &m.Domain, &m.To, &m.Subject, &date, &flags,
			&seen, &m.Preview, &hasBody, &hasAttachments, &captured, &hidden, &m.UID); err != nil {
			return nil, err
		}
		m.Date = time.Unix(date, 0)
		m.Seen = seen != 0
		m.HasBody = hasBody != 0
		m.HasAttachments = hasAttachments != 0
		m.AttachmentsCaptured = captured != 0
		m.Hidden = hidden != 0
		if err := json.Unmarshal([]byte(flags), &m.Flags); err != nil {
			m.Flags = nil
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) CachedCount(ctx context.Context, mailbox string, uidValidity uint32) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE mailbox = ? AND uidvalidity = ?`, mailbox, uidValidity).Scan(&count)
	return count, err
}

func (s *Store) CachedVisibleCount(ctx context.Context, mailbox string, uidValidity uint32) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE mailbox = ? AND uidvalidity = ? AND hidden = 0`, mailbox, uidValidity).Scan(&count)
	return count, err
}

func (s *Store) CachedUIDs(ctx context.Context, mailbox string, uidValidity uint32) ([]uint32, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT uid FROM messages WHERE mailbox = ? AND uidvalidity = ?`, mailbox, uidValidity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]uint32, 0)
	for rows.Next() {
		var uid uint32
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

func (s *Store) UpsertHeader(ctx context.Context, m CachedMessage) error {
	flags, err := json.Marshal(m.Flags)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	_, err = s.db.ExecContext(ctx, `INSERT INTO messages (
  mailbox, uidvalidity, uid, from_addr, from_name, domain, to_addr, subject, date, flags, seen,
  preview, has_body, has_attachments, attachments_captured, hidden, fetched_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(mailbox, uidvalidity, uid) DO UPDATE SET
  from_addr=excluded.from_addr, from_name=excluded.from_name, domain=excluded.domain,
  to_addr=excluded.to_addr, subject=excluded.subject, date=excluded.date,
  flags=excluded.flags, seen=excluded.seen, updated_at=excluded.updated_at,
  has_attachments=CASE WHEN excluded.has_attachments=1 THEN 1 ELSE messages.has_attachments END`,
		m.Mailbox, m.UIDValidity, m.UID, m.From, m.FromName, m.Domain, m.To, m.Subject,
		m.Date.Unix(), string(flags), boolInt(m.Seen), m.Preview, boolInt(m.HasBody),
		boolInt(m.HasAttachments), boolInt(m.AttachmentsCaptured), boolInt(m.Hidden), now, now)
	return err
}

func (s *Store) DeleteUIDs(ctx context.Context, mailbox string, uidValidity uint32, uids []uint32) error {
	for _, uid := range uids {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, mailbox, uidValidity, uid); err != nil {
			return err
		}
	}
	return s.DeleteAttachments(ctx, mailbox, uidValidity, uids)
}

func (s *Store) DeleteMailbox(ctx context.Context, mailbox string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE mailbox = ?`, mailbox); err != nil {
		return err
	}
	return s.DeleteAttachmentsForMailbox(ctx, mailbox)
}

func (s *Store) UpdateFlags(ctx context.Context, mailbox string, uidValidity, uid uint32, flags []string, seen bool) error {
	data, err := json.Marshal(flags)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE messages SET flags = ?, seen = ?, updated_at = ?
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, string(data), boolInt(seen), time.Now().Unix(), mailbox, uidValidity, uid)
	return err
}

func (s *Store) SetPreview(ctx context.Context, mailbox string, uidValidity, uid uint32, preview string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET preview = ?, updated_at = ?
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, preview, time.Now().Unix(), mailbox, uidValidity, uid)
	return err
}

func (s *Store) SetBody(ctx context.Context, mailbox string, uidValidity, uid uint32, body string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET body = ?, has_body = 1, updated_at = ?
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, body, time.Now().Unix(), mailbox, uidValidity, uid)
	return err
}

func (s *Store) Body(ctx context.Context, mailbox string, uidValidity, uid uint32) (string, bool, error) {
	var body string
	var hasBody int
	err := s.db.QueryRowContext(ctx, `SELECT body, has_body FROM messages
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, mailbox, uidValidity, uid).Scan(&body, &hasBody)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return body, hasBody != 0, nil
}

func (s *Store) SetRendered(ctx context.Context, mailbox string, uidValidity, uid uint32, text, markup string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET body = ?, body_html = ?, has_body = 1, updated_at = ?
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, text, markup, time.Now().Unix(), mailbox, uidValidity, uid)
	return err
}

func (s *Store) SetRenderedWithAttachments(ctx context.Context, mailbox string, uidValidity, uid uint32, text, markup string, hasAttachments, captured bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET body = ?, body_html = ?, has_body = 1,
  has_attachments = ?, attachments_captured = ?, updated_at = ?
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, text, markup,
		boolInt(hasAttachments), boolInt(captured), time.Now().Unix(), mailbox, uidValidity, uid)
	return err
}

func (s *Store) Rendered(ctx context.Context, mailbox string, uidValidity, uid uint32) (string, string, bool, error) {
	var text, markup string
	var hasBody int
	err := s.db.QueryRowContext(ctx, `SELECT body, body_html, has_body FROM messages
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, mailbox, uidValidity, uid).Scan(&text, &markup, &hasBody)
	if err == sql.ErrNoRows {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return text, markup, hasBody != 0, nil
}

func (s *Store) Reclassify(ctx context.Context, mailbox string, uidValidity uint32, list *filter.List) (int, error) {
	cached, err := s.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, m := range cached {
		hidden := list.Blocked(m.From, m.Subject)
		if hidden == m.Hidden {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE messages SET hidden = ?, updated_at = ?
  WHERE mailbox = ? AND uidvalidity = ? AND uid = ?`, boolInt(hidden), time.Now().Unix(), mailbox, uidValidity, m.UID); err != nil {
			_ = tx.Rollback()
			return changed, err
		}
		changed++
	}
	if err := tx.Commit(); err != nil {
		return changed, err
	}
	return changed, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
