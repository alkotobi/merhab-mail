package mail

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"merhabmail/internal/imapclient"
	"merhabmail/internal/store"
)

func (s *Service) storeAttachments(ctx context.Context, mailbox string, uidValidity, uid uint32, attachments []imapclient.Attachment) error {
	if err := s.store.DeleteAttachments(ctx, mailbox, uidValidity, []uint32{uid}); err != nil {
		return err
	}
	for _, attachment := range attachments {
		if err := s.store.UpsertAttachment(ctx, store.Attachment{
			Mailbox:     mailbox,
			UIDValidity: uidValidity,
			UID:         uid,
			ID:          attachment.ID,
			Filename:    attachment.Filename,
			ContentType: attachment.ContentType,
			Size:        attachment.Size,
			Data:        attachment.Data,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) attachmentMeta(ctx context.Context, mailbox string, uidValidity, uid uint32) ([]Attachment, error) {
	stored, err := s.store.ListAttachments(ctx, mailbox, uidValidity, uid)
	if err != nil {
		return nil, err
	}
	out := make([]Attachment, 0, len(stored))
	for _, a := range stored {
		out = append(out, Attachment{
			ID:          a.ID,
			Filename:    a.Filename,
			ContentType: a.ContentType,
			Size:        a.Size,
		})
	}
	return out, nil
}

func (s *Service) attachmentBytes(ctx context.Context, uid uint32, id string) (store.Attachment, error) {
	if _, err := s.List(ctx); err != nil {
		return store.Attachment{}, err
	}
	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	s.mu.Unlock()
	return s.store.GetAttachment(ctx, mailbox, uidValidity, uid, id)
}

func DownloadDir() string {
	if dir := strings.TrimSpace(os.Getenv("MERHAB_MAIL_DOWNLOAD_DIR")); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", "Merhab Mail Downloads")
	}
	return filepath.Join(home, "Downloads", "merhab-mail")
}

func SaveAttachment(attachment store.Attachment) (string, error) {
	dir := DownloadDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create download directory: %w", err)
	}
	name := safeFilename(attachment.Filename)
	path := uniquePath(dir, name)
	if err := os.WriteFile(path, attachment.Data, 0o600); err != nil {
		return "", fmt.Errorf("write attachment: %w", err)
	}
	return path, nil
}

func safeFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	runes := []rune(name)
	if len(runes) > 180 {
		runes = runes[:180]
		name = strings.TrimSpace(string(runes))
	}
	name = strings.Trim(name, " .")
	if name == "" {
		return "attachment.bin"
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return name
		}
	}
	return "attachment.bin"
}

func uniquePath(dir, name string) string {
	path := filepath.Join(dir, name)
	for suffix := 2; ; suffix++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return path
		}
		ext := filepath.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		path = filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, suffix, ext))
	}
}
