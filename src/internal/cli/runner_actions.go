package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"merhabmail/internal/app"
	"merhabmail/internal/mail"
)

var actionCommands = map[string]bool{
	"read": true, "unread": true, "archive": true, "delete": true, "move": true,
	"read-many": true, "delete-many": true, "archive-many": true, "move-many": true,
	"compose": true, "send": true, "reply-send": true, "attachment-download": true,
	"folder-create": true, "create-folder": true,
	"refresh": true, "sync": true, "fetch-all": true,
}

func (r *Runner) runAction(ctx context.Context, cmd string, opts options, args []string) (int, bool) {
	if cmd == "select" {
		return r.runActionSelect(ctx, opts), true
	}
	if !actionCommands[cmd] {
		return 0, false
	}
	env := r.withManager(ctx, opts, func(ctx context.Context, mgr *mail.Manager, key mail.FolderKey) Envelope {
		switch cmd {
		case "read", "unread":
			uid, err := actionUID(opts, args)
			if err != nil {
				return usageError(err)
			}
			if err := mgr.SetRead(ctx, key, []uint32{uid}, cmd == "read"); err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: map[string]any{"uid": uid, "seen": cmd == "read"}}
		case "read-many":
			uids, err := parseUIDs(opts.uids)
			if err != nil {
				return usageError(err)
			}
			if err := mgr.SetRead(ctx, key, uids, opts.read); err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: map[string]any{"uids": uids, "seen": opts.read}}
		case "archive", "archive-many":
			uids, err := actionUIDs(opts, args, cmd == "archive")
			if err != nil {
				return usageError(err)
			}
			if err := mgr.ArchiveMany(ctx, key, uids); err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: map[string]any{"uids": uids}}
		case "delete", "delete-many":
			uids, err := actionUIDs(opts, args, cmd == "delete")
			if err != nil {
				return usageError(err)
			}
			if err := mgr.DeleteMany(ctx, key, uids); err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: map[string]any{"uids": uids}}
		case "move", "move-many":
			uids, err := actionUIDs(opts, args, cmd == "move")
			if err != nil {
				return usageError(err)
			}
			target := strings.TrimSpace(opts.target)
			if target == "" && len(args) > 0 {
				target = strings.TrimSpace(args[len(args)-1])
			}
			if target == "" {
				return usageError(fmt.Errorf("%s needs --to-folder NAME", cmd))
			}
			if err := mgr.MoveMany(ctx, key, uids, target); err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: map[string]any{"uids": uids, "target": target}}
		case "compose":
			uid, err := actionUID(opts, args)
			if err != nil {
				return usageError(err)
			}
			draft, err := mgr.Compose(ctx, key, uid, opts.kind)
			if err != nil {
				return errorEnvelope("not_found", err)
			}
			return Envelope{OK: true, Data: draft}
		case "send":
			draft, err := r.draftFromOptions(opts)
			if err != nil {
				return usageError(err)
			}
			result, err := mgr.Send(ctx, key, draft)
			if err != nil {
				return errorEnvelope("smtp", err)
			}
			return Envelope{OK: true, Data: result}
		case "reply-send":
			uid, err := actionUID(opts, args)
			if err != nil {
				return usageError(err)
			}
			draft, err := mgr.Compose(ctx, key, uid, opts.kind)
			if err != nil {
				return errorEnvelope("not_found", err)
			}
			if to := splitAddresses(opts.to); len(to) > 0 {
				draft.To = to
			}
			if cc := splitAddresses(opts.cc); len(cc) > 0 {
				draft.Cc = cc
			}
			if opts.subject != "" {
				draft.Subject = opts.subject
			}
			body, ok := r.messageBody(opts)
			if !ok {
				return usageError(fmt.Errorf("cannot read --body-file"))
			}
			draft.Body = body
			result, err := mgr.Send(ctx, key, draft)
			if err != nil {
				return errorEnvelope("smtp", err)
			}
			return Envelope{OK: true, Data: result}
		case "attachment-download":
			uid, err := actionUID(opts, args)
			if err != nil {
				return usageError(err)
			}
			if strings.TrimSpace(opts.attachmentID) == "" {
				return usageError(fmt.Errorf("attachment-download needs --attachment-id ID"))
			}
			path, err := mgr.DownloadAttachment(ctx, key, uid, opts.attachmentID)
			if err != nil {
				return errorEnvelope("not_found", err)
			}
			return Envelope{OK: true, Data: map[string]string{"path": path}}
		case "folder-create", "create-folder":
			name := strings.TrimSpace(opts.name)
			if name == "" && len(args) > 0 {
				name = strings.TrimSpace(args[0])
			}
			if name == "" {
				return usageError(fmt.Errorf("%s needs --name NAME", cmd))
			}
			folder, err := mgr.CreateFolder(ctx, key.AccountID, name)
			if err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: folder}
		case "refresh":
			var messages []mail.Message
			var err error
			if opts.remote {
				messages, err = mgr.RemoteList(ctx, key)
			} else {
				messages, err = mgr.Refresh(ctx, key)
			}
			if err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: map[string]any{"count": len(messages)}}
		case "sync":
			if err := mgr.EnqueueSync(key); err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: map[string]bool{"queued": true}}
		case "fetch-all":
			if err := mgr.FetchAll(ctx, key); err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: map[string]bool{"complete": true}}
		}
		return Envelope{OK: false, Error: &Error{Code: "usage", Message: "unsupported action"}}
	})
	code := r.write(opts.format, env)
	if env.OK {
		_ = app.NotifyGUI(ctx, r.cfg, map[string]any{"action": "changed"})
	}
	return code, true
}

func (r *Runner) runActionSelect(ctx context.Context, opts options) int {
	payload := map[string]any{"action": "select"}
	if strings.TrimSpace(opts.accountID) != "" {
		payload["account_id"] = opts.accountID
	}
	if strings.TrimSpace(opts.mailbox) != "" {
		payload["mailbox"] = opts.mailbox
	}
	if err := app.NotifyGUI(ctx, r.cfg, payload); err != nil {
		return r.write(opts.format, Envelope{OK: false, Error: &Error{Code: "gui", Message: err.Error()}})
	}
	return r.write(opts.format, Envelope{OK: true, Data: payload})
}

func actionUID(opts options, args []string) (uint32, error) {
	if opts.uid > 0 {
		return uint32(opts.uid), nil
	}
	if len(args) > 0 {
		parsed, err := strconv.ParseUint(args[0], 10, 32)
		if err == nil && parsed > 0 {
			return uint32(parsed), nil
		}
	}
	return 0, fmt.Errorf("needs --uid N")
}

func actionUIDs(opts options, args []string, single bool) ([]uint32, error) {
	if !single {
		return parseUIDs(opts.uids)
	}
	uid, err := actionUID(opts, args)
	if err != nil {
		return nil, err
	}
	return []uint32{uid}, nil
}

func parseUIDs(raw string) ([]uint32, error) {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n'
	})
	if len(parts) == 0 {
		return nil, fmt.Errorf("needs --uids 1,2,3")
	}
	uids := make([]uint32, 0, len(parts))
	for _, part := range parts {
		parsed, err := strconv.ParseUint(part, 10, 32)
		if err != nil || parsed == 0 {
			return nil, fmt.Errorf("invalid uid %q", part)
		}
		uids = append(uids, uint32(parsed))
	}
	return uids, nil
}

func usageError(err error) Envelope {
	return Envelope{OK: false, Error: &Error{Code: "usage", Message: err.Error()}}
}

func splitAddresses(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	})
	addresses := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			addresses = append(addresses, value)
		}
	}
	return addresses
}

func (r *Runner) messageBody(opts options) (string, bool) {
	if strings.TrimSpace(opts.bodyFile) == "" {
		return opts.body, true
	}
	data, err := os.ReadFile(opts.bodyFile)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func (r *Runner) draftFromOptions(opts options) (mail.Draft, error) {
	to := splitAddresses(opts.to)
	if len(to) == 0 {
		return mail.Draft{}, fmt.Errorf("send needs --to ADDRESS")
	}
	body, ok := r.messageBody(opts)
	if !ok {
		return mail.Draft{}, fmt.Errorf("cannot read --body-file")
	}
	attachments, err := mail.LoadAttachments([]string(opts.attachments))
	if err != nil {
		return mail.Draft{}, err
	}
	return mail.Draft{
		To:          to,
		Cc:          splitAddresses(opts.cc),
		Subject:     opts.subject,
		Body:        body,
		Attachments: attachments,
	}, nil
}
