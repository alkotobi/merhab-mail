package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"merhabmail/internal/app"
	"merhabmail/internal/config"
	"merhabmail/internal/debug"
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
	format        string
	limit         int
	count         int
	query         string
	fields        stringList
	from          string
	toQuery       string
	ccQuery       string
	subjectQuery  string
	bodyQuery     string
	since         string
	before        string
	uid           uint
	accountID     string
	mailbox       string
	name          string
	host          string
	user          string
	security      string
	smtpHost      string
	smtpPort      int
	smtpSecurity  string
	smtpUser      string
	port          int
	id            string
	dbPath        string
	previewBytes  int
	uids          string
	to            string
	cc            string
	email         string
	subject       string
	body          string
	bodyFile      string
	target        string
	attachmentID  string
	attachments   stringList
	kind          string
	read          bool
	remote        bool
	memoryScope   string
	memoryTopic   string
	resolve       string
	description   string
	scriptFile    string
	authType      string
	oauthProvider string
	oauthClientID string
	provider      string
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
	start := time.Now()
	if len(args) == 0 {
		return r.fail("json", "usage", "missing command")
	}
	cmd := args[0]
	debug.Info("cli", "run command=%s", cmd)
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
		"memory": true, "tools": true,
	}
	if !allowed[cmd] {
		return r.fail("json", "usage", "unknown command "+cmd)
	}

	action := ""
	parseArgs := args[1:]
	if cmd == "accounts" || cmd == "blacklist" || cmd == "contacts" || cmd == "memory" || cmd == "tools" {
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
	fs.Var(&opts.fields, "field", "search field: from,to,cc,subject,body,text,date,attachment (repeatable or comma-separated)")
	fs.StringVar(&opts.from, "from", "", "search sender")
	fs.StringVar(&opts.toQuery, "to-contains", "", "search recipient")
	fs.StringVar(&opts.ccQuery, "cc-contains", "", "search cc")
	fs.StringVar(&opts.subjectQuery, "subject-contains", "", "search subject")
	fs.StringVar(&opts.bodyQuery, "body-contains", "", "search body")
	fs.StringVar(&opts.since, "since", "", "search since date YYYY-MM-DD")
	fs.StringVar(&opts.before, "before", "", "search before date YYYY-MM-DD")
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
	fs.StringVar(&opts.authType, "auth", registry.AuthPassword, "auth type: password or oauth2")
	fs.StringVar(&opts.oauthProvider, "oauth-provider", "", "oauth provider: google")
	fs.StringVar(&opts.oauthClientID, "oauth-client-id", "", "oauth client id")
	fs.StringVar(&opts.provider, "provider", "", "account preset: gmail")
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
	fs.BoolVar(&opts.remote, "remote", false, "query the IMAP server and bypass the local message cache")
	fs.StringVar(&opts.memoryScope, "scope", "", "memory scope: general, account or folder")
	fs.StringVar(&opts.memoryTopic, "topic", "", "memory topic key used for conflict checks")
	fs.StringVar(&opts.resolve, "resolve", "", "memory conflict resolution: new, existing, both, specific-wins or general-wins")
	fs.StringVar(&opts.description, "description", "", "custom tool description")
	fs.StringVar(&opts.scriptFile, "script-file", "", "path to the custom tool script")
	if err := fs.Parse(parseArgs); err != nil {
		return 2
	}
	if opts.format != "json" && opts.format != "ndjson" {
		return r.fail("json", "usage", "format must be json or ndjson")
	}
	debug.Info("cli", "parsed cmd=%s action=%s account=%s mailbox=%s uid=%d limit=%d count=%d query_set=%t", cmd, action, opts.accountID, opts.mailbox, opts.uid, opts.limit, opts.count, strings.TrimSpace(opts.query) != "" || len(opts.fields) > 0 || opts.from != "" || opts.subjectQuery != "" || opts.bodyQuery != "")

	if cmd == "status" {
		code := r.runStatus(opts)
		debug.Info("cli", "done cmd=%s code=%d elapsed=%s", cmd, code, time.Since(start).Round(time.Millisecond))
		return code
	}
	if cmd == "accounts" {
		code := r.runAccounts(ctx, opts, action)
		debug.Info("cli", "done cmd=%s action=%s code=%d elapsed=%s", cmd, action, code, time.Since(start).Round(time.Millisecond))
		return code
	}
	if cmd == "blacklist" {
		code := r.runBlacklist(ctx, opts, action, fs.Args())
		debug.Info("cli", "done cmd=%s action=%s code=%d elapsed=%s", cmd, action, code, time.Since(start).Round(time.Millisecond))
		return code
	}
	if cmd == "contacts" {
		code := r.runContacts(ctx, opts, action, fs.Args())
		debug.Info("cli", "done cmd=%s code=%d elapsed=%s", cmd, code, time.Since(start).Round(time.Millisecond))
		return code
	}
	if cmd == "memory" {
		code := r.runMemory(ctx, opts, action, fs.Args())
		debug.Info("cli", "done cmd=%s action=%s code=%d elapsed=%s", cmd, action, code, time.Since(start).Round(time.Millisecond))
		return code
	}
	if cmd == "tools" {
		code := r.runTools(ctx, opts, action, fs.Args())
		debug.Info("cli", "done cmd=%s action=%s code=%d elapsed=%s", cmd, action, code, time.Since(start).Round(time.Millisecond))
		return code
	}
	if code, ok := r.runAction(ctx, cmd, opts, fs.Args()); ok {
		debug.Info("cli", "done cmd=%s code=%d elapsed=%s", cmd, code, time.Since(start).Round(time.Millisecond))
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
			return Envelope{OK: true, Data: messages}
		case "more":
			var messages []mail.Message
			var err error
			if opts.remote {
				messages, err = mgr.RemoteMore(ctx, key, opts.count)
			} else {
				messages, err = mgr.More(ctx, key, opts.count)
			}
			if err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: messages}
		case "search":
			q := strings.TrimSpace(opts.query)
			if q == "" && len(fs.Args()) > 0 {
				q = strings.Join(fs.Args(), " ")
			}
			fields, err := mail.ParseSearchFields(opts.fields)
			if err != nil {
				return Envelope{OK: false, Error: &Error{Code: "usage", Message: err.Error()}}
			}
			query := mail.SearchQuery{
				Fields:  fields,
				Text:    q,
				From:    strings.TrimSpace(opts.from),
				To:      strings.TrimSpace(opts.toQuery),
				CC:      strings.TrimSpace(opts.ccQuery),
				Subject: strings.TrimSpace(opts.subjectQuery),
				Body:    strings.TrimSpace(opts.bodyQuery),
				Since:   strings.TrimSpace(opts.since),
				Before:  strings.TrimSpace(opts.before),
			}
			if query.Empty() {
				return Envelope{OK: false, Error: &Error{Code: "usage", Message: "search needs --query TEXT and/or field filters"}}
			}
			messages, err := mgr.SearchMessages(ctx, key, query)
			if err != nil {
				return errorEnvelope("imap", err)
			}
			return Envelope{OK: true, Data: messages}
		case "show":
			if !opts.remote {
				if _, err := mgr.Refresh(ctx, key); err != nil {
					return errorEnvelope("imap", err)
				}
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
			var detail mail.Detail
			var err error
			if opts.remote {
				detail, err = mgr.RemoteShow(ctx, key, uint32(id))
			} else {
				detail, err = mgr.Show(ctx, key, uint32(id))
			}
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
	code := r.write(opts.format, env)
	debug.Info("cli", "done cmd=%s code=%d elapsed=%s", cmd, code, time.Since(start).Round(time.Millisecond))
	return code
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
	boot, err := app.Start(context.Background(), r.cfg)
	if err != nil {
		return r.fail(opts.format, "config", err.Error())
	}
	defer boot.Close()
	account := boot.Accounts[0]
	for _, a := range boot.Accounts {
		if a.ID == registry.AccountID(r.cfg.User, r.cfg.Host) || strings.EqualFold(a.User, r.cfg.User) {
			account = a
			break
		}
	}
	ready := false
	switch account.AuthType {
	case registry.AuthOAuth2:
		ready = secret.RefreshTokenExists(account.ID)
	default:
		ready, _ = secret.PasswordExists(account.ID, account.KeyringAccount)
	}
	status := mail.Status{
		AccountID:     account.ID,
		AccountName:   account.Name,
		Host:          account.Host,
		User:          account.User,
		Mailbox:       account.DefaultMailbox,
		Security:      account.Security,
		ConfigDir:     r.cfg.Dir,
		BlacklistPath: r.cfg.BlacklistPath(),
		DBPath:        r.cfg.DBPath(),
		CentralDBPath: r.cfg.CentralDBPath(),
		AccountDBPath: account.DBPath,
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
	provider := strings.ToLower(strings.TrimSpace(opts.provider))
	authType := strings.ToLower(strings.TrimSpace(opts.authType))
	if authType == "" {
		authType = registry.AuthPassword
	}
	oauthProvider := strings.ToLower(strings.TrimSpace(opts.oauthProvider))
	host := strings.TrimSpace(opts.host)
	user := strings.TrimSpace(opts.user)
	port := opts.port
	security := strings.ToLower(strings.TrimSpace(opts.security))
	smtpHost := strings.TrimSpace(opts.smtpHost)
	smtpPort := opts.smtpPort
	smtpSecurity := strings.ToLower(strings.TrimSpace(opts.smtpSecurity))
	smtpUser := strings.TrimSpace(opts.smtpUser)
	name := strings.TrimSpace(opts.name)

	if provider == "gmail" {
		if host == "" || host == r.cfg.Host {
			host = "imap.gmail.com"
		}
		if port == 0 || port == r.cfg.Port {
			port = 993
		}
		if security == "" || security == r.cfg.Security {
			security = config.SecurityTLS
		}
		if smtpHost == "" || smtpHost == r.cfg.SMTPHost {
			smtpHost = "smtp.gmail.com"
		}
		if smtpPort == 0 || smtpPort == r.cfg.SMTPPort {
			smtpPort = 587
		}
		if smtpSecurity == "" || smtpSecurity == r.cfg.SMTPSecurity {
			smtpSecurity = config.SecurityStartTLS
		}
		if name == "" {
			name = "Gmail"
		}
		if oauthProvider == "" {
			oauthProvider = registry.OAuthGoogle
		}
	}
	if smtpUser == "" {
		smtpUser = user
	}

	if host == "" || user == "" {
		return registry.Account{}, fmt.Errorf("accounts add needs --host and --user (or --provider gmail --user)")
	}
	if port < 1 || port > 65535 {
		return registry.Account{}, fmt.Errorf("port must be between 1 and 65535")
	}
	if security != config.SecurityTLS && security != config.SecurityStartTLS {
		return registry.Account{}, fmt.Errorf("security must be tls or starttls")
	}
	if smtpSecurity != config.SecurityTLS && smtpSecurity != config.SecurityStartTLS {
		return registry.Account{}, fmt.Errorf("smtp-security must be tls or starttls")
	}
	if smtpPort < 1 || smtpPort > 65535 {
		return registry.Account{}, fmt.Errorf("smtp-port must be between 1 and 65535")
	}
	if authType != registry.AuthPassword && authType != registry.AuthOAuth2 {
		return registry.Account{}, fmt.Errorf("auth must be password or oauth2")
	}
	if authType == registry.AuthOAuth2 && oauthProvider == "" {
		oauthProvider = registry.OAuthGoogle
	}
	id := strings.TrimSpace(opts.id)
	if id == "" {
		id = registry.AccountID(user, host)
	}
	dbPath := strings.TrimSpace(opts.dbPath)
	if dbPath == "" {
		dbPath = registry.AccountDBPath(r.cfg.AccountDBDir(), id)
	}
	if name == "" {
		name = user
	}
	return registry.Account{
		ID:             id,
		Name:           name,
		Host:           host,
		Port:           port,
		User:           user,
		Security:       security,
		SMTPHost:       smtpHost,
		SMTPPort:       smtpPort,
		SMTPSecurity:   smtpSecurity,
		SMTPUser:       smtpUser,
		DefaultMailbox: config.DefaultMailbox,
		KeyringAccount: user,
		DBPath:         dbPath,
		Limit:          opts.limit,
		PreviewBytes:   opts.previewBytes,
		Enabled:        true,
		AuthType:       authType,
		OAuthProvider:  oauthProvider,
		OAuthClientID:  strings.TrimSpace(opts.oauthClientID),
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

func (r *Runner) runMemory(ctx context.Context, opts options, action string, args []string) int {
	env := r.withRegistry(ctx, func(reg *registry.DB) Envelope {
		value := func(index int) string {
			if index < len(args) {
				return strings.TrimSpace(args[index])
			}
			return ""
		}
		switch action {
		case "list":
			memories, err := reg.Memories(ctx)
			if err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: memories}
		case "search":
			query := strings.TrimSpace(opts.query)
			if query == "" {
				query = value(0)
			}
			memories, err := reg.Memories(ctx)
			if err != nil {
				return errorEnvelope("database", err)
			}
			needle := strings.ToLower(query)
			matches := make([]registry.Memory, 0)
			for _, m := range memories {
				if needle == "" || strings.Contains(strings.ToLower(m.Text), needle) || strings.Contains(strings.ToLower(m.Topic), needle) {
					matches = append(matches, m)
				}
			}
			return Envelope{OK: true, Data: matches}
		case "add":
			text := strings.TrimSpace(opts.query)
			if text == "" {
				text = strings.Join(args, " ")
			}
			text = strings.TrimSpace(text)
			if text == "" {
				return usageError(fmt.Errorf("memory add needs text (--query TEXT or trailing words)"))
			}
			accountID, err := r.resolveAccountID(ctx, reg, opts.accountID)
			if err != nil {
				return errorEnvelope("database", err)
			}
			m := registry.Memory{
				Scope:     opts.memoryScope,
				AccountID: accountID,
				Folder:    opts.mailbox,
				Kind:      memoryKind(opts.kind),
				Topic:     strings.TrimSpace(opts.memoryTopic),
				Text:      text,
				Source:    "user_request",
			}
			result, err := reg.AddMemory(ctx, m, strings.TrimSpace(opts.resolve))
			if err != nil {
				return errorEnvelope("usage", err)
			}
			if !result.Saved {
				return Envelope{OK: false, Data: result, Error: &Error{Code: "conflict", Message: "memory conflicts with existing memory; ask the user and retry with --resolve"}}
			}
			return Envelope{OK: true, Data: result}
		case "check":
			text := strings.TrimSpace(opts.query)
			if text == "" {
				text = strings.Join(args, " ")
			}
			accountID, err := r.resolveAccountID(ctx, reg, opts.accountID)
			if err != nil {
				return errorEnvelope("database", err)
			}
			conflicts, err := reg.CheckMemoryConflicts(ctx, registry.Memory{
				Scope: opts.memoryScope, AccountID: accountID, Folder: opts.mailbox,
				Kind: memoryKind(opts.kind), Topic: strings.TrimSpace(opts.memoryTopic), Text: strings.TrimSpace(text),
			})
			if err != nil {
				return errorEnvelope("usage", err)
			}
			return Envelope{OK: true, Data: map[string]any{"conflicts": conflicts}}
		case "remove", "delete":
			raw := value(0)
			if raw == "" {
				raw = strings.TrimSpace(opts.id)
			}
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id <= 0 {
				return usageError(fmt.Errorf("memory remove needs a numeric id"))
			}
			if err := reg.RemoveMemory(ctx, id); err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: map[string]any{"id": id}}
		default:
			return Envelope{OK: false, Error: &Error{Code: "usage", Message: "memory needs add, remove, list, search or check"}}
		}
	})
	return r.write(opts.format, env)
}

func (r *Runner) runTools(ctx context.Context, opts options, action string, args []string) int {
	env := r.withRegistry(ctx, func(reg *registry.DB) Envelope {
		value := func(index int) string {
			if index < len(args) {
				return strings.TrimSpace(args[index])
			}
			return ""
		}
		switch action {
		case "list":
			tools, err := reg.CustomTools(ctx)
			if err != nil {
				return errorEnvelope("database", err)
			}
			return Envelope{OK: true, Data: tools}
		case "create":
			name := strings.TrimSpace(opts.name)
			if name == "" {
				name = value(0)
			}
			source := strings.TrimSpace(opts.scriptFile)
			if name == "" || source == "" {
				return usageError(fmt.Errorf("tools create needs --name NAME and --script-file PATH"))
			}
			if _, exists, err := reg.CustomTool(ctx, name); err != nil {
				return errorEnvelope("database", err)
			} else if exists {
				return errorEnvelope("usage", fmt.Errorf("tool %q already exists and cannot be changed", name))
			}
			data, err := os.ReadFile(source)
			if err != nil {
				return errorEnvelope("usage", err)
			}
			if err := os.MkdirAll(r.cfg.ToolsDir(), 0o700); err != nil {
				return errorEnvelope("config", err)
			}
			dest := filepath.Join(r.cfg.ToolsDir(), name)
			file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
			if err != nil {
				return errorEnvelope("usage", err)
			}
			if _, err := file.Write(data); err != nil {
				file.Close()
				_ = os.Remove(dest)
				return errorEnvelope("usage", err)
			}
			if err := file.Close(); err != nil {
				_ = os.Remove(dest)
				return errorEnvelope("usage", err)
			}
			tool, err := reg.AddCustomTool(ctx, registry.CustomTool{
				Name: name, Description: opts.description, ScriptPath: dest, Enabled: true,
			})
			if err != nil {
				_ = os.Remove(dest)
				return errorEnvelope("usage", err)
			}
			return Envelope{OK: true, Data: tool}
		case "enable", "disable":
			name := strings.TrimSpace(opts.name)
			if name == "" {
				name = value(0)
			}
			if name == "" {
				return usageError(fmt.Errorf("tools %s needs a tool name", action))
			}
			if err := reg.SetCustomToolEnabled(ctx, name, action == "enable"); err != nil {
				return errorEnvelope("usage", err)
			}
			return Envelope{OK: true, Data: map[string]any{"name": name, "enabled": action == "enable"}}
		case "remove", "delete":
			name := strings.TrimSpace(opts.name)
			if name == "" {
				name = value(0)
			}
			if name == "" {
				return usageError(fmt.Errorf("tools remove needs a tool name"))
			}
			tool, found, err := reg.CustomTool(ctx, name)
			if err != nil {
				return errorEnvelope("database", err)
			}
			if err := reg.RemoveCustomTool(ctx, name); err != nil {
				return errorEnvelope("usage", err)
			}
			if found && strings.TrimSpace(tool.ScriptPath) != "" {
				_ = os.Remove(tool.ScriptPath)
			}
			return Envelope{OK: true, Data: map[string]any{"name": name}}
		default:
			return Envelope{OK: false, Error: &Error{Code: "usage", Message: "tools needs create, list, enable, disable or remove"}}
		}
	})
	return r.write(opts.format, env)
}

func (r *Runner) resolveAccountID(ctx context.Context, reg *registry.DB, needle string) (string, error) {
	needle = strings.TrimSpace(needle)
	if needle == "" {
		return "", nil
	}
	accounts, err := reg.ListAccounts(ctx, false)
	if err != nil {
		return needle, err
	}
	lower := strings.ToLower(needle)
	for _, a := range accounts {
		if strings.ToLower(a.ID) == lower || strings.ToLower(a.Name) == lower || strings.ToLower(a.User) == lower {
			return a.ID, nil
		}
	}
	return needle, nil
}

func memoryKind(raw string) string {
	switch strings.TrimSpace(raw) {
	case "fact", "rule", "preference":
		return strings.TrimSpace(raw)
	default:
		return "preference"
	}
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
