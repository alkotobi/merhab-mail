package mail

import (
	"context"
	"fmt"
	"sort"

	"merhabmail/internal/config"
	"merhabmail/internal/filter"
	"merhabmail/internal/imapclient"
)

// remoteIdentity resolves mailbox identity from the server, never from the
// local cache, and stores it on the service for subsequent remote calls.
func (s *Service) remoteIdentity(ctx context.Context) (string, uint32, error) {
	s.mu.Lock()
	source := s.source
	s.mu.Unlock()
	if source == nil {
		return "", 0, fmt.Errorf("folder is not ready")
	}
	mailbox := source.Mailbox()
	if mailbox == "" {
		mailbox = "INBOX"
	}
	uidValidity, err := source.UIDValidity(ctx)
	if err != nil {
		return "", 0, err
	}
	s.mu.Lock()
	s.mailbox = mailbox
	s.uidValidity = uidValidity
	s.mu.Unlock()
	return mailbox, uidValidity, nil
}

func (s *Service) blacklist() *filter.List {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.list == nil {
		s.list = filter.New()
	}
	return s.list
}

// RemoteList queries the IMAP server for the newest window of messages and
// never reads cached headers or bodies.
func (s *Service) RemoteList(ctx context.Context) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.remoteList(ctx)
}

func (s *Service) remoteList(ctx context.Context) ([]Message, error) {
	mailbox, _, err := s.remoteIdentity(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	source := s.source
	limit := s.limit
	previewBytes := s.previewBytes
	s.mu.Unlock()
	if source == nil {
		return nil, fmt.Errorf("folder is not ready")
	}
	if limit < 1 {
		limit = config.DefaultLimit
	}
	uids, err := source.UIDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(uids) > limit {
		uids = uids[:limit]
	}
	headers, err := source.Headers(ctx, uids)
	if err != nil {
		return nil, err
	}
	attach, _ := source.AttachmentInfo(ctx, uids)
	blocklist := s.blacklist()
	junk := isJunkMailbox(mailbox)
	sort.SliceStable(headers, func(i, j int) bool {
		if headers[i].Date.Equal(headers[j].Date) {
			return headers[i].UID > headers[j].UID
		}
		return headers[i].Date.After(headers[j].Date)
	})
	messages := make([]Message, 0, len(headers))
	for _, h := range headers {
		if !junk && blocklist.Blocked(h.From, h.Subject) {
			continue
		}
		messages = append(messages, Message{
			UID:            h.UID,
			From:           h.From,
			FromName:       h.FromName,
			To:             h.To,
			Subject:        h.Subject,
			Date:           h.Date,
			Flags:          append([]string(nil), h.Flags...),
			Seen:           h.Seen,
			HasAttachments: attach[h.UID],
		})
	}
	if previewBytes > 0 {
		for i := 0; i < len(messages) && i < previewLimit; i++ {
			preview, previewErr := source.Preview(ctx, messages[i].UID, previewBytes)
			if previewErr != nil {
				continue
			}
			messages[i].Preview = imapclient.Clean(preview)
		}
	}
	return messages, nil
}

// RemoteMore widens the remote listing window and re-queries the server.
func (s *Service) RemoteMore(ctx context.Context, step int) ([]Message, error) {
	if step < 1 {
		step = config.DefaultLimit
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.mu.Lock()
	previous := s.limit
	next := s.limit + step
	if next > config.MaxLimit {
		next = config.MaxLimit
	}
	s.limit = next
	s.mu.Unlock()
	messages, err := s.remoteList(ctx)
	if err != nil {
		s.mu.Lock()
		s.limit = previous
		s.mu.Unlock()
		return nil, err
	}
	return messages, nil
}

// RemoteShow fetches a single message directly from the IMAP server and never
// reads cached headers or rendered bodies.
func (s *Service) RemoteShow(ctx context.Context, uid uint32) (Detail, error) {
	if err := ctx.Err(); err != nil {
		return Detail{}, err
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	mailbox, _, err := s.remoteIdentity(ctx)
	if err != nil {
		return Detail{}, err
	}
	s.mu.Lock()
	source := s.source
	s.mu.Unlock()
	if source == nil {
		return Detail{}, fmt.Errorf("folder is not ready")
	}
	headers, err := source.Headers(ctx, []uint32{uid})
	if err != nil {
		return Detail{}, err
	}
	var header imapclient.Header
	found := false
	for _, h := range headers {
		if h.UID == uid {
			header = h
			found = true
			break
		}
	}
	if !found {
		return Detail{}, fmt.Errorf("message %d is unavailable", uid)
	}
	blocklist := s.blacklist()
	if !isJunkMailbox(mailbox) && blocklist.Blocked(header.From, header.Subject) {
		return Detail{}, fmt.Errorf("message %d is unavailable or blacklisted", uid)
	}
	raw, err := source.BodyFull(ctx, uid)
	if err != nil {
		return Detail{}, err
	}
	text, markup, renderErr := imapclient.Render(raw)
	if renderErr != nil {
		text = imapclient.Clean(string(raw))
		markup = imapclient.PlainHTML(text)
	}
	attachments := make([]Attachment, 0)
	if parsed, parseErr := imapclient.ParseAttachments(raw); parseErr == nil {
		attachments = make([]Attachment, 0, len(parsed))
		for _, a := range parsed {
			attachments = append(attachments, Attachment{
				ID:          a.ID,
				Filename:    a.Filename,
				ContentType: a.ContentType,
				Size:        a.Size,
			})
		}
	}
	if !header.Seen {
		if err := source.MarkSeen(ctx, uid); err != nil {
			return Detail{}, err
		}
		header.Seen = true
		if !hasFlag(header.Flags, "\\Seen") {
			header.Flags = append(header.Flags, "\\Seen")
		}
	}
	body := imapclient.Clean(text)
	format := "html"
	if markup == "" {
		markup = imapclient.PlainHTML(body)
		format = "text"
	}
	return Detail{
		Message: Message{
			UID:            header.UID,
			From:           header.From,
			FromName:       header.FromName,
			To:             header.To,
			Subject:        header.Subject,
			Date:           header.Date,
			Flags:          append([]string(nil), header.Flags...),
			Seen:           header.Seen,
			HasAttachments: len(attachments) > 0,
		},
		Body:        body,
		HTML:        markup,
		Format:      format,
		Attachments: attachments,
	}, nil
}
