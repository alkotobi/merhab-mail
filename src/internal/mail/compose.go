package mail

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"net/mail"
	"os"
	"path/filepath"
	"strings"

	"merhabmail/internal/imapclient"
)

const (
	DraftReply    = "reply"
	DraftReplyAll = "reply_all"
	DraftRedirect = "redirect"
)

type Draft struct {
	From        string            `json:"from"`
	To          []string          `json:"to"`
	Cc          []string          `json:"cc"`
	Subject     string            `json:"subject"`
	Body        string            `json:"body"`
	InReplyTo   string            `json:"in_reply_to"`
	References  string            `json:"references"`
	Raw         string            `json:"raw"`
	Resend      bool              `json:"resend"`
	Attachments []DraftAttachment `json:"attachments,omitempty"`
}

const (
	MaxAttachmentBytes = 25 << 20
	MaxAttachmentTotal = 50 << 20
	MaxAttachmentCount = 20
)

func (s *Service) Compose(ctx context.Context, kind, identity string, uid uint32) (Draft, error) {
	if s == nil || s.source == nil {
		return Draft{}, fmt.Errorf("mail source is not available")
	}
	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	blocked := s.list.Blocked
	s.mu.Unlock()
	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return Draft{}, err
	}
	found := false
	for _, m := range cached {
		if m.UID == uid {
			if !s.messageVisible(mailbox, m, blocked) {
				return Draft{}, fmt.Errorf("message %d is unavailable", uid)
			}
			found = true
			break
		}
	}
	if !found {
		return Draft{}, fmt.Errorf("message %d is unavailable", uid)
	}
	raw, err := s.source.Body(ctx, uid)
	if err != nil {
		return Draft{}, err
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Draft{}, fmt.Errorf("parse message: %w", err)
	}
	from := decodeHeader(parsed.Header.Get("From"))
	replyTo := decodeHeader(parsed.Header.Get("Reply-To"))
	subject := decodeHeader(parsed.Header.Get("Subject"))
	messageID := strings.TrimSpace(parsed.Header.Get("Message-ID"))
	references := strings.TrimSpace(parsed.Header.Get("References"))
	identity = strings.TrimSpace(identity)
	draft := Draft{From: identity}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case DraftRedirect:
		draft.To = parseAddresses(parsed.Header.Get("To"))
		draft.Cc = parseAddresses(parsed.Header.Get("Cc"))
		draft.Subject = subject
		draft.Raw = string(raw)
		draft.Resend = true
	case DraftReply, DraftReplyAll:
		primary := replyTo
		if primary == "" {
			primary = from
		}
		draft.To = parseAddresses(primary)
		if strings.EqualFold(kind, DraftReplyAll) {
			draft.To = append(draft.To, parseAddresses(parsed.Header.Get("To"))...)
			draft.Cc = parseAddresses(parsed.Header.Get("Cc"))
		}
		excludeAddress(&draft.To, identity)
		excludeAddress(&draft.Cc, identity)
		if len(draft.To) == 0 {
			draft.To = parseAddresses(from)
		}
		draft.Subject = subjectPrefix("Re: ", subject)
		draft.InReplyTo = messageID
		if references == "" {
			draft.References = messageID
		} else if messageID != "" {
			draft.References = references + " " + messageID
		} else {
			draft.References = references
		}
		quoted, err := imapclient.PlainText(raw)
		if err != nil {
			quoted = ""
		}
		if len(quoted) > 8000 {
			quoted = quoted[:8000] + "\n..."
		}
		var b strings.Builder
		b.WriteString("\n\nOn ")
		b.WriteString(decodeHeader(parsed.Header.Get("Date")))
		b.WriteString(", ")
		b.WriteString(from)
		b.WriteString(" wrote:\n")
		b.WriteString(quoteLines(quoted))
		draft.Body = b.String()
	default:
		return Draft{}, fmt.Errorf("unknown draft type %q", kind)
	}
	return draft, nil
}

func decodeHeader(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	decoder := new(mime.WordDecoder)
	if decoded, err := decoder.DecodeHeader(value); err == nil {
		return strings.TrimSpace(decoded)
	}
	return value
}

func parseAddresses(value string) []string {
	decoded := decodeHeader(value)
	if decoded == "" {
		return nil
	}
	addresses, err := mail.ParseAddressList(decoded)
	if err != nil {
		return []string{decoded}
	}
	out := make([]string, 0, len(addresses))
	seen := make(map[string]bool)
	for _, address := range addresses {
		addr := strings.ToLower(address.Address)
		if addr == "" || seen[addr] {
			continue
		}
		seen[addr] = true
		out = append(out, address.String())
	}
	return out
}

func excludeAddress(list *[]string, identity string) {
	identity = strings.ToLower(strings.TrimSpace(identity))
	if identity == "" {
		return
	}
	out := (*list)[:0]
	for _, value := range *list {
		address := value
		if parsed, err := mail.ParseAddress(value); err == nil {
			address = parsed.Address
		}
		if strings.EqualFold(strings.TrimSpace(address), identity) {
			continue
		}
		out = append(out, value)
	}
	*list = out
}

func subjectPrefix(prefix, subject string) string {
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return strings.TrimSpace(prefix)
	}
	if len(subject) >= len(prefix) && strings.EqualFold(subject[:len(prefix)], prefix) {
		return subject
	}
	return prefix + subject
}

func quoteLines(value string) string {
	value = strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(value, "\n")
	for i, line := range lines {
		lines[i] = "> " + line
	}
	return strings.Join(lines, "\n")
}

func LoadAttachments(paths []string) ([]DraftAttachment, error) {
	if len(paths) > MaxAttachmentCount {
		return nil, fmt.Errorf("too many attachments (max %d)", MaxAttachmentCount)
	}
	out := make([]DraftAttachment, 0, len(paths))
	total := int64(0)
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("stat attachment %q: %w", path, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("attachment %q is not a regular file", path)
		}
		if info.Size() > MaxAttachmentBytes {
			return nil, fmt.Errorf("attachment %q is too large", path)
		}
		total += info.Size()
		if total > MaxAttachmentTotal {
			return nil, fmt.Errorf("attachments exceed %d bytes", MaxAttachmentTotal)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read attachment %q: %w", path, err)
		}
		contentType := mime.TypeByExtension(filepath.Ext(path))
		if strings.TrimSpace(contentType) == "" {
			contentType = "application/octet-stream"
		}
		out = append(out, DraftAttachment{
			Filename:    filepath.Base(path),
			ContentType: contentType,
			Data:        data,
		})
	}
	return out, nil
}
