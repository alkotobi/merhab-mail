package mail

import (
	"fmt"
	"strings"
	"time"
)

type SearchField string

const (
	FieldFrom       SearchField = "from"
	FieldTo         SearchField = "to"
	FieldCC         SearchField = "cc"
	FieldSubject    SearchField = "subject"
	FieldBody       SearchField = "body"
	FieldText       SearchField = "text"
	FieldDate       SearchField = "date"
	FieldSince      SearchField = "since"
	FieldBefore     SearchField = "before"
	FieldAttachment SearchField = "attachment"
)

type SearchQuery struct {
	Fields  []SearchField
	Text    string
	From    string
	To      string
	CC      string
	Subject string
	Body    string
	Since   string
	Before  string
}

func (q SearchQuery) Empty() bool {
	return strings.TrimSpace(q.Text) == "" && strings.TrimSpace(q.From) == "" && strings.TrimSpace(q.To) == "" &&
		strings.TrimSpace(q.CC) == "" && strings.TrimSpace(q.Subject) == "" && strings.TrimSpace(q.Body) == "" &&
		strings.TrimSpace(q.Since) == "" && strings.TrimSpace(q.Before) == "" && len(q.Fields) == 0
}

func ParseSearchFields(values []string) ([]SearchField, error) {
	out := make([]SearchField, 0, len(values))
	seen := map[SearchField]bool{}
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(strings.ToLower(part))
			if part == "" {
				continue
			}
			field := SearchField(part)
			switch field {
			case FieldFrom, FieldTo, FieldCC, FieldSubject, FieldBody, FieldText, FieldDate, FieldSince, FieldBefore, FieldAttachment:
			default:
				return nil, fmt.Errorf("unknown search field %q", part)
			}
			if seen[field] {
				continue
			}
			seen[field] = true
			out = append(out, field)
		}
	}
	return out, nil
}

func (q SearchQuery) HasField(field SearchField) bool {
	for _, f := range q.Fields {
		if f == field {
			return true
		}
	}
	return false
}

func ParseSearchDate(v string) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{"2006-01-02", time.RFC3339, "2006-01-02 15:04:05"} {
		t, err := time.Parse(layout, v)
		if err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date %q (use YYYY-MM-DD)", v)
}
