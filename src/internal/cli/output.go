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
	return `commands:
  list [--account ID] [--mailbox NAME] [--limit N] [--format json|ndjson]
  search [--query TEXT] [--account ID] [--mailbox NAME] [--limit N] [--format json|ndjson]
  show --uid N [--account ID] [--mailbox NAME] [--format json|ndjson]
  stats [--account ID] [--mailbox NAME] [--format json|ndjson]
  status [--format json|ndjson]
  more [--count N] [--account ID] [--mailbox NAME] [--format json|ndjson]
  folders [--account ID] [--format json|ndjson]
  folder-create --name NAME [--account ID] [--format json|ndjson]
  refresh [--account ID] [--mailbox NAME] [--format json|ndjson]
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
  accounts add --host HOST --user USER [--id ID] [--name NAME] [--port N] [--security tls|starttls] [--smtp-host HOST] [--smtp-port N] [--smtp-security tls|starttls] [--smtp-user USER] [--db-path PATH] [--limit N] [--preview-bytes N]
  accounts remove --account ID
  blacklist list [--format json|ndjson]
  blacklist add KIND VALUE [--format json|ndjson]
  blacklist remove KIND VALUE [--format json|ndjson]
  contacts list [--format json|ndjson]
  contacts add --email ADDRESS [--name NAME] [--format json|ndjson]
  contacts remove --email ADDRESS [--format json|ndjson]
  contacts search [--query TEXT | TEXT] [--format json|ndjson]
  help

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
