package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"merhabmail/internal/filter"
	"merhabmail/internal/mail"
)

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Envelope struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error *Error `json:"error,omitempty"`
}

type Item struct {
	OK   bool   `json:"ok"`
	Type string `json:"type"`
	Data any    `json:"data"`
}

func Write(w io.Writer, format string, env Envelope) error {
	if format != "ndjson" {
		return encode(w, env)
	}
	switch data := env.Data.(type) {
	case []mail.Message:
		for _, item := range data {
			if err := encode(w, Item{OK: true, Type: "message", Data: item}); err != nil {
				return err
			}
		}
		if len(data) == 0 {
			return encode(w, Item{OK: true, Type: "empty", Data: []any{}})
		}
		return nil
	case []filter.Entry:
		for _, item := range data {
			if err := encode(w, Item{OK: true, Type: "blacklist", Data: item}); err != nil {
				return err
			}
		}
		if len(data) == 0 {
			return encode(w, Item{OK: true, Type: "empty", Data: []any{}})
		}
		return nil
	default:
		return encode(w, env)
	}
}

func WriteError(w io.Writer, format, code, message string) error {
	env := Envelope{OK: false, Error: &Error{Code: code, Message: message}}
	if err := Write(w, format, env); err != nil {
		return err
	}
	return nil
}

func Usage() string {
	return `--remote queries the IMAP server directly and bypasses the local message cache.

commands:
  list [--remote] [--account ID] [--mailbox NAME] [--limit N] [--format json|ndjson]
  search [--query TEXT] [--field from|to|cc|subject|body|text|attachment|date]... [--from TEXT] [--to-contains TEXT] [--cc-contains TEXT] [--subject-contains TEXT] [--body-contains TEXT] [--since YYYY-MM-DD] [--before YYYY-MM-DD] [--account ID] [--mailbox NAME] [--limit N] [--format json|ndjson]
  show --uid N [--remote] [--account ID] [--mailbox NAME] [--format json|ndjson]
  stats [--account ID] [--mailbox NAME] [--format json|ndjson]
  status [--format json|ndjson]
  more [--remote] [--count N] [--account ID] [--mailbox NAME] [--format json|ndjson]
  folders [--account ID] [--format json|ndjson]
  folder-create --name NAME [--account ID] [--format json|ndjson]
  refresh [--remote] [--account ID] [--mailbox NAME] [--format json|ndjson]
  sync [--account ID] [--mailbox NAME] [--format json|ndjson]
  fetch-all [--account ID] [--mailbox NAME] [--format json|ndjson]
  select [--account ID] [--mailbox NAME] [--format json|ndjson]
  read --uid N | read-many --uids 1,2,3 [--read true|false] [--account ID] [--mailbox NAME]
  unread --uid N [--account ID] [--mailbox NAME]
  archive --uid N | archive-many --uids 1,2,3 [--account ID] [--mailbox NAME]
  delete --uid N | delete-many --uids 1,2,3 [--account ID] [--mailbox NAME]
  move --uid N --to-folder NAME | move-many --uids 1,2,3 --to-folder NAME [--account ID] [--mailbox NAME]
  compose --uid N [--kind reply|reply_all|redirect] [--account ID] [--mailbox NAME] [--format json|ndjson]
  reply-send --uid N [--kind reply|reply_all|redirect] [--to A,B] [--cc C,D] [--subject TEXT] [--body TEXT | --body-file PATH] [--attachment PATH]... [--account ID] [--mailbox NAME]
  send --to A,B [--cc C,D] [--subject TEXT] [--body TEXT | --body-file PATH] [--attachment PATH]... [--account ID] [--mailbox NAME]
  attachment-download --uid N --attachment-id ID [--account ID] [--mailbox NAME]
  accounts list [--format json|ndjson]
  accounts add [--provider gmail] --user USER [--host HOST] [--port N] [--security tls|starttls] [--smtp-host HOST] [--smtp-port N] [--smtp-security tls|starttls] [--smtp-user USER] [--auth password|oauth2] [--oauth-provider google] [--oauth-client-id ID] [--id ID] [--name NAME] [--db-path PATH] [--limit N] [--preview-bytes N]
  accounts remove --account ID
  blacklist list [--format json|ndjson]
  blacklist add KIND VALUE [--format json|ndjson]
  blacklist remove KIND VALUE [--format json|ndjson]
  contacts list [--format json|ndjson]
  contacts add --email ADDRESS [--name NAME] [--format json|ndjson]
  contacts remove --email ADDRESS [--format json|ndjson]
  contacts search [--query TEXT | TEXT] [--format json|ndjson]
  memory list [--format json|ndjson]
  memory search [--query TEXT | TEXT] [--format json|ndjson]
  memory add [--query TEXT | TEXT...] [--scope general|account|folder] [--account ID] [--mailbox NAME] [--kind preference|fact|rule] [--topic KEY] [--resolve new|existing|both|specific-wins|general-wins] [--format json|ndjson]
  memory check [--query TEXT | TEXT...] [--scope general|account|folder] [--account ID] [--mailbox NAME] [--format json|ndjson]
  memory remove ID [--format json|ndjson]
  tools list [--format json|ndjson]
  tools create --name NAME --script-file PATH [--description TEXT] [--format json|ndjson]
  tools enable NAME | tools disable NAME [--format json|ndjson]
  tools remove NAME [--format json|ndjson]
  help

auth:
  mailauth --set --account <id|user>                 # store password (IMAP/SMTP password or Gmail app password)
  mailauth --login --account <id> [--client-id ID]   # Google OAuth2 browser login (stores refresh token)
  mailauth --check --account <id|user>
  mailauth --logout --account <id>

gmail oauth2 (real XOAUTH2):
  export MERHAB_MAIL_GOOGLE_CLIENT_ID="...apps.googleusercontent.com"
  # optional for confidential desktop client:
  export MERHAB_MAIL_GOOGLE_CLIENT_SECRET="..."
  mailcli accounts add --provider gmail --user you@gmail.com --auth oauth2 --name Gmail
  mailauth --login --account <account-id>

`
}

func encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode output: %w", err)
	}
	return nil
}
