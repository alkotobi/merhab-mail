package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"merhabmail/internal/app"
	"merhabmail/internal/config"
	"merhabmail/internal/filter"
	"merhabmail/internal/mail"
	"merhabmail/internal/registry"
	"merhabmail/internal/secret"
)

type stringList []string

func (s *stringList) String() string {
	return strings.Join(*s, ",")
}

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

type options struct {
	format       string
	limit        int
	count        int
	query        string
	uid          uint
	accountID    string
	mailbox      string
	name         string
	host         string
	user         string
	security     string
	smtpHost     string
	smtpPort     int
	smtpSecurity string
	smtpUser     string
	port         int
	id           string
	dbPath       string
	previewBytes int
	uids         string
	to           string
	cc           string
	email        string
	subject      string
	body         string
	bodyFile     string
	target       string
	attachmentID string
	attachments  stringList
	kind         string
	read         bool
}

type Runner struct {
	cfg    *config.Config
	out    io.Writer
	errOut io.Writer
}

func New(cfg *config.Config, out, errOut io.Writer) *Runner {
	return &Runner{cfg: cfg, out: out, errOut: errOut}
}

func (r *Runner) Run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return r.fail("json", "usage", "missing command")
	}
	cmd := args[0]
	if cmd == "help" {
		return r.write("json", Envelope{OK: true, Data: map[string]any{"usage": Usage()}})
	}
	allowed := map[string]bool{
		"list": true, "search": true, "show": true, "stats": true,
		"status": true, "more": true, "blacklist": true, "contacts": true,
		"accounts": true, "folders": true, "folder-create": true, "create-folder": true,
		"read": true, "unread": true, "archive": true, "delete": true, "move": true,
		"read-many": true, "delete-many": true, "archive-many": true, "move-many": true,
		"compose": true, "send": true, "reply-send": true, "attachment-download": true,
		"refresh": true, "sync": true, "fetch-all": true, "select": true,
	}
	if !allowed[cmd] {
		return r.fail("json", "usage", "unknown command "+cmd)
	}

	action := ""
	parseArgs := args[1:]
	if cmd == "accounts" || cmd == "blacklist" || cmd == "contacts" {
		if len(args) < 2 {
			return r.fail("json", "usage", cmd+" needs an action")
		}
		action = args[1]
		parseArgs = args[2:]
	}

	opts := r.defaultOptions()
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	fs.StringVar(&opts.format, "format", opts.format, "json or ndjson")
	fs.IntVar(&opts.limit, "limit", opts.limit, "maximum messages")
	fs.IntVar(&opts.count, "count", opts.count, "message increment")
	fs.StringVar(&opts.query, "query", "", "search text")
	fs.UintVar(&opts.uid, "uid", 0, "message uid")
	fs.StringVar(&opts.accountID, "account", "", "account id, name or user")
	fs.StringVar(&opts.mailbox, "mailbox", "", "folder name")
	fs.StringVar(&opts.name, "name", "", "account or folder name")
	fs.StringVar(&opts.host, "host", r.cfg.Host, "account imap host")
	fs.StringVar(&opts.user, "user", r.cfg.User, "account username")
	fs.StringVar(&opts.security, "security", r.cfg.Security, "tls or starttls")
	fs.IntVar(&opts.port, "port", r.cfg.Port, "account imap port")
	fs.StringVar(&opts.smtpHost, "smtp-host", opts.smtpHost, "account smtp host")
	fs.IntVar(&opts.smtpPort, "smtp-port", opts.smtpPort, "account smtp port")
	fs.StringVar(&opts.smtpSecurity, "smtp-security", opts.smtpSecurity, "tls or starttls")
	fs.StringVar(&opts.smtpUser, "smtp-user", "", "account smtp username")
	fs.StringVar(&opts.id, "id", "", "account id")
	fs.StringVar(&opts.dbPath, "db-path", "", "account sqlite path")
	fs.IntVar(&opts.previewBytes, "preview-bytes", r.cfg.PreviewBytes, "preview byte limit")
	fs.StringVar(&opts.uids, "uids", "", "comma-separated message uids")
	fs.StringVar(&opts.to, "to", "", "recipient addresses")
	fs.StringVar(&opts.cc, "cc", "", "carbon-copy addresses")
	fs.StringVar(&opts.email, "email", "", "contact email address")
	fs.StringVar(&opts.subject, "subject", "", "message subject")
	fs.StringVar(&opts.body, "body", "", "message body")
	fs.StringVar(&opts.bodyFile, "body-file", "", "file containing the message body")
	fs.StringVar(&opts.target, "to-folder", "", "destination folder")
	fs.StringVar(&opts.target, "target", "", "destination folder alias")
	fs.StringVar(&opts.attachmentID, "attachment-id", "", "attachment id")
	fs.Var(&opts.attachments, "attachment", "attachment file path (repeatable)")
	fs.StringVar(&opts.kind, "kind", mail.DraftReply, "compose kind: reply, reply_all or redirect")
	fs.BoolVar(&opts.read, "read", true, "read state for read-many")
	if err := fs.Parse(parseArgs); err != nil {
		return 2
	}
	if opts.format != "json" && opts.format != "ndjson" {
		return r.fail("json", "usage", "format must be json or ndjson")
	}

	if cmd == "status" {
		return r.runStatus(opts)
	}
	if cmd == "accounts" {
		return r.runAccounts(ctx, opts, action)
	}
	if cmd == "blacklist" {
		return r.runBlacklist(ctx, opts, action, fs.Args())
	}
	if cmd == "contacts" {
		return r.runContacts(ctx, opts, action, fs.Args())
	}
	if code, ok := r.runAction(ctx, cmd, opts, fs.Args()); ok {
		return code
	}
	if opts.limit < 1 || opts.limit > config.MaxLimit {
		return r.fail(opts.format, "usage", fmt.Sprintf("limit must be between 1 and %d", config.MaxLimit))
	}
	if opts.count < 1 || opts.count > config.MaxLimit {
		return r.fail(opts.format, "usage", fmt.Sprintf("count must be between 1 and %d", config.MaxLimit))
	}

	env := r.withManager(ctx, opts, func(ctx context.Context, mgr *mail.Manager, key mail.FolderKey) Envelope {
		switch cmd {
		case "list":
			messages, err := mgr.Refresh(ctx, key)
			if err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: messages}
		case "more":
			messages, err := mgr.More(ctx, key, opts.count)
			if err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: messages}
		case "search":
			if _, err := mgr.Refresh(ctx, key); err != nil {
				return errorEnvelope("imap", err)
			}
			q := strings.TrimSpace(opts.query)
			if q == "" && len(fs.Args()) > 0 {
				q = strings.Join(fs.Args(), " ")
			}
			if q == "" {
				return Envelope{OK: false, Error: &Error{Code: "usage", Message: "search needs --query TEXT"}}
			}
			messages, err := mgr.Search(ctx, key, q)
			if err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: messages}
		case "show":
			if _, err := mgr.Refresh(ctx, key); err != nil {
				return errorEnvelope("imap", err)
			}
			id := opts.uid
			if id == 0 && len(fs.Args()) > 0 {
				parsed, err := strconv.ParseUint(fs.Args()[0], 10, 32)
				if err != nil {
					return Envelope{OK: false, Error: &Error{Code: "usage", Message: "invalid uid"}}
				}
				id = uint(parsed)
			}
			if id == 0 {
				return Envelope{OK: false, Error: &Error{Code: "usage", Message: "show needs --uid N"}}
			}
			detail, err := mgr.Show(ctx, key, uint32(id))
			if err != nil {
				return errorEnvelope("not_found", err)
			}
			return Envelope{OK: true, Data: detail}
		case "stats":
			if _, err := mgr.Refresh(ctx, key); err != nil {
				return errorEnvelope("imap", err)
			}
			stats, err := mgr.Stats(ctx, key)
			if err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: stats}
		case "folders":
			folders, err := mgr.Folders(ctx)
			if err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: folders}
		}
		return Envelope{OK: false, Error: &Error{Code: "usage", Message: "unsupported command"}}
	})
	return r.write(opts.format, env)
}

func (r *Runner) defaultOptions() options {
	return options{
		format:       "json",
		limit:        r.cfg.Limit,
		count:        r.cfg.Limit,
		host:         r.cfg.Host,
		user:         r.cfg.User,
		security:     r.cfg.Security,
		smtpHost:     r.cfg.SMTPHost,
		smtpPort:     r.cfg.SMTPPort,
		smtpSecurity: r.cfg.SMTPSecurity,
		port:         r.cfg.Port,
		previewBytes: r.cfg.PreviewBytes,
	}
}

func (r *Runner) runStatus(opts options) int {
	ready, err := secret.Exists(r.cfg.User)
	if err != nil {
		return r.fail(opts.format, "auth", err.Error())
	}
	status := mail.Status{
		AccountID:     registry.AccountID(r.cfg.User, r.cfg.Host),
		AccountName:   r.cfg.User,
		Host:          r.cfg.Host,
		User:          r.cfg.User,
		Mailbox:       r.cfg.Mailbox,
		Security:      r.cfg.Security,
		ConfigDir:     r.cfg.Dir,
		BlacklistPath: r.cfg.BlacklistPath(),
		DBPath:        r.cfg.DBPath(),
		CentralDBPath: r.cfg.CentralDBPath(),
		AccountDBPath: r.cfg.DBPath(),
		PasswordReady: ready,
	}
	return r.write(opts.format, Envelope{OK: true, Data: status})
}

func (r *Runner) runAccounts(ctx context.Context, opts options, action string) int {
	env := r.withRegistry(ctx, func(reg *registry.DB) Envelope {
		switch action {
		case "list":
			accounts, err := reg.ListAccounts(ctx, false)
			if err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: accounts}
		case "add":
			account, err := r.accountFromOptions(opts)
			if err != nil {
				return errorEnvelope("usage", err)
			}
			created, err := reg.UpsertAccount(ctx, account)
			if err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: created}
		case "remove":
			if strings.TrimSpace(opts.id) == "" {
				opts.id = opts.accountID
			}
			if strings.TrimSpace(opts.id) == "" {
				return Envelope{OK: false, Error: &Error{Code: "usage", Message: "accounts remove needs --account ID"}}
			}
			if err := reg.DeleteAccount(ctx, opts.id); err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: map[string]string{"id": opts.id}}
		default:
			return Envelope{OK: false, Error: &Error{Code: "usage", Message: "accounts needs list, add or remove"}}
		}
	})
	return r.write(opts.format, env)
}

func (r *Runner) accountFromOptions(opts options) (registry.Account, error) {
	host := strings.TrimSpace(opts.host)
	user := strings.TrimSpace(opts.user)
	if host == "" || user == "" {
		return registry.Account{}, fmt.Errorf("accounts add needs --host and --user")
	}
	security := strings.ToLower(strings.TrimSpace(opts.security))
	if security != config.SecurityTLS && security != config.SecurityStartTLS {
		return registry.Account{}, fmt.Errorf("security must be tls or starttls")
	}
	smtpSecurity := strings.ToLower(strings.TrimSpace(opts.smtpSecurity))
	if smtpSecurity != config.SecurityTLS && smtpSecurity != config.SecurityStartTLS {
		return registry.Account{}, fmt.Errorf("smtp-security must be tls or starttls")
	}
	if opts.smtpPort < 1 || opts.smtpPort > 65535 {
		return registry.Account{}, fmt.Errorf("smtp-port must be between 1 and 65535")
	}
	id := strings.TrimSpace(opts.id)
	if id == "" {
		id = registry.AccountID(user, host)
	}
	dbPath := strings.TrimSpace(opts.dbPath)
	if dbPath == "" {
		dbPath = registry.AccountDBPath(r.cfg.AccountDBDir(), id)
	}
	name := strings.TrimSpace(opts.name)
	if name == "" {
		name = user
	}
	return registry.Account{
		ID:             id,
		Name:           name,
		Host:           host,
		Port:           opts.port,
		User:           user,
		Security:       security,
		SMTPHost:       strings.TrimSpace(opts.smtpHost),
		SMTPPort:       opts.smtpPort,
		SMTPSecurity:   smtpSecurity,
		SMTPUser:       strings.TrimSpace(opts.smtpUser),
		DefaultMailbox: config.DefaultMailbox,
		KeyringAccount: user,
		DBPath:         dbPath,
		Limit:          opts.limit,
		PreviewBytes:   opts.previewBytes,
		Enabled:        true,
	}, nil
}

func (r *Runner) runBlacklist(ctx context.Context, opts options, action string, args []string) int {
	env := r.withRegistry(ctx, func(reg *registry.DB) Envelope {
		switch action {
		case "list":
			entries, err := reg.Blacklist(ctx)
			if err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: entries}
		case "add", "remove":
			if len(args) < 2 {
				return Envelope{OK: false, Error: &Error{Code: "usage", Message: action + " needs KIND VALUE"}}
			}
			var entry filter.Entry
			var err error
			if action == "add" {
				entry, err = reg.AddBlacklist(ctx, args[0], args[1])
			} else {
				entry, err = reg.RemoveBlacklist(ctx, args[0], args[1])
			}
			if err != nil {
				return errorEnvelope("usage", err)
			}
			return Envelope{OK: true, Data: entry}
		default:
			return Envelope{OK: false, Error: &Error{Code: "usage", Message: "blacklist needs add, remove or list"}}
		}
	})
	return r.write(opts.format, env)
}

func (r *Runner) runContacts(ctx context.Context, opts options, action string, args []string) int {
	env := r.withRegistry(ctx, func(reg *registry.DB) Envelope {
		value := func(index int) string {
			if index < len(args) {
				return args[index]
			}
			return ""
		}
		switch action {
		case "list":
			contacts, err := reg.Contacts(ctx)
			if err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: contacts}
		case "search":
			query := opts.query
			if query == "" {
				query = value(0)
			}
			contacts, err := reg.SearchContacts(ctx, query, 50)
			if err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: contacts}
		case "add":
			email := opts.email
			if email == "" {
				email = value(0)
			}
			name := opts.name
			if name == "" {
				name = value(1)
			}
			contact, err := reg.AddContact(ctx, email, name, "manual")
			if err != nil {
				return errorEnvelope("usage", err)
			}
			return Envelope{OK: true, Data: contact}
		case "remove":
			email := opts.email
			if email == "" {
				email = value(0)
			}
			if err := reg.RemoveContact(ctx, email); err != nil {
				return errorEnvelope("usage", err)
			}
			return Envelope{OK: true, Data: map[string]any{"email": email}}
		default:
			return Envelope{OK: false, Error: &Error{Code: "usage", Message: "contacts needs add, remove, search or list"}}
		}
	})
	return r.write(opts.format, env)
}

func (r *Runner) withRegistry(ctx context.Context, fn func(*registry.DB) Envelope) Envelope {
	boot, err := app.Start(ctx, r.cfg)
	if err != nil {
		return errorEnvelope("config", err)
	}
	defer func() { _ = boot.Close() }()
	return fn(boot.Registry)
}

func (r *Runner) withManager(ctx context.Context, opts options, fn func(context.Context, *mail.Manager, mail.FolderKey) Envelope) Envelope {
	boot, err := app.Start(ctx, r.cfg)
	if err != nil {
		return errorEnvelope("config", err)
	}
	mgr := mail.NewManager(ctx, boot.Registry, boot.Blacklist, app.DialSource, opts.limit, opts.previewBytes)
	if err := mgr.QuickLoad(ctx); err != nil {
		_ = mgr.Close()
		_ = boot.Close()
		return errorEnvelope("config", err)
	}
	defer func() {
		_ = mgr.Close()
		_ = boot.Close()
	}()
	account, err := resolveAccount(ctx, mgr, opts.accountID)
	if err != nil {
		return errorEnvelope("usage", err)
	}
	key := mail.FolderKey{AccountID: account.ID, Mailbox: opts.mailbox}
	if key.Mailbox == "" {
		key.Mailbox = account.DefaultMailbox
	}
	return fn(ctx, mgr, key)
}

func resolveAccount(ctx context.Context, mgr *mail.Manager, id string) (registry.Account, error) {
	accounts, err := mgr.Accounts(ctx)
	if err != nil {
		return registry.Account{}, err
	}
	if len(accounts) == 0 {
		return registry.Account{}, fmt.Errorf("no enabled accounts")
	}
	needle := strings.TrimSpace(id)
	if needle == "" {
		return accounts[0], nil
	}
	for _, account := range accounts {
		if strings.EqualFold(account.ID, needle) || strings.EqualFold(account.User, needle) || strings.EqualFold(account.Name, needle) {
			return account, nil
		}
	}
	return registry.Account{}, fmt.Errorf("unknown account %q", id)
}

func (r *Runner) write(format string, env Envelope) int {
	if err := Write(r.out, format, env); err != nil {
		fmt.Fprintln(r.errOut, err)
		return 3
	}
	if env.OK {
		return 0
	}
	return 1
}

func (r *Runner) fail(format, code, message string) int {
	_ = WriteError(r.out, format, code, message)
	return 2
}

func errorEnvelope(code string, err error) Envelope {
	msg := err.Error()
	if code == "auth" {
		msg = "mail password unavailable"
	}
	return Envelope{OK: false, Error: &Error{Code: code, Message: msg}}
}
