package mail

import (
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
)

func (q SearchQuery) IMAPCriteria() *imap.SearchCriteria {
	crit := &imap.SearchCriteria{}
	if v := strings.TrimSpace(q.From); v != "" {
		crit.Header = append(crit.Header, imap.SearchCriteriaHeaderField{Key: "From", Value: v})
	}
	if v := strings.TrimSpace(q.To); v != "" {
		crit.Header = append(crit.Header, imap.SearchCriteriaHeaderField{Key: "To", Value: v})
	}
	if v := strings.TrimSpace(q.CC); v != "" {
		crit.Header = append(crit.Header, imap.SearchCriteriaHeaderField{Key: "Cc", Value: v})
	}
	if v := strings.TrimSpace(q.Subject); v != "" {
		crit.Header = append(crit.Header, imap.SearchCriteriaHeaderField{Key: "Subject", Value: v})
	}
	if v := strings.TrimSpace(q.Body); v != "" {
		crit.Body = append(crit.Body, v)
	}
	if t, err := ParseSearchDate(q.Since); err == nil && !t.IsZero() {
		crit.Since = t
	}
	if t, err := ParseSearchDate(q.Before); err == nil && !t.IsZero() {
		crit.Before = t
	}

	text := strings.TrimSpace(q.Text)
	if text == "" {
		return crit
	}
	fields := q.Fields
	if len(fields) == 0 {
		fields = []SearchField{FieldFrom, FieldTo, FieldSubject, FieldBody}
	}
	var ors [][2]imap.SearchCriteria
	add := func(c imap.SearchCriteria) {
		if len(ors) == 0 && len(crit.Not) == 0 && len(crit.Or) == 0 && len(crit.Header) == 0 && len(crit.Body) == 0 && len(crit.Text) == 0 && crit.Since.IsZero() && crit.Before.IsZero() {
			// first becomes base
		}
		ors = append(ors, [2]imap.SearchCriteria{c, {}})
	}
	_ = add
	// Build OR list over selected text fields
	parts := make([]imap.SearchCriteria, 0, len(fields))
	for _, f := range fields {
		switch f {
		case FieldFrom:
			parts = append(parts, imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "From", Value: text}}})
		case FieldTo:
			parts = append(parts, imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "To", Value: text}}})
		case FieldCC:
			parts = append(parts, imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Cc", Value: text}}})
		case FieldSubject:
			parts = append(parts, imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: text}}})
		case FieldBody:
			parts = append(parts, imap.SearchCriteria{Body: []string{text}})
		case FieldText:
			parts = append(parts, imap.SearchCriteria{Text: []string{text}})
		case FieldDate, FieldSince, FieldBefore, FieldAttachment:
			// handled client-side / by other params
		}
	}
	if len(parts) == 0 {
		return crit
	}
	if len(parts) == 1 {
		crit.And(&parts[0])
		return crit
	}
	// fold into Or chain: ((a OR b) OR c) ...
	cur := imap.SearchCriteria{Or: [][2]imap.SearchCriteria{{parts[0], parts[1]}}}
	for i := 2; i < len(parts); i++ {
		cur = imap.SearchCriteria{Or: [][2]imap.SearchCriteria{{cur, parts[i]}}}
	}
	crit.And(&cur)
	return crit
}

func (q SearchQuery) Matches(m Message, attachments []string) bool {
	text := strings.ToLower(strings.TrimSpace(q.Text))
	fields := q.Fields
	if len(fields) == 0 && text != "" {
		fields = []SearchField{FieldFrom, FieldTo, FieldSubject, FieldBody}
	}
	matchText := text == ""
	if text != "" {
		for _, f := range fields {
			var hay string
			switch f {
			case FieldFrom:
				hay = m.From + " " + m.FromName
			case FieldTo:
				hay = m.To
			case FieldCC:
				hay = "" // not stored in Message list; server-side covers this
			case FieldSubject:
				hay = m.Subject
			case FieldBody, FieldText:
				hay = m.Preview
			case FieldAttachment:
				hay = strings.Join(attachments, " ")
			case FieldDate, FieldSince, FieldBefore:
				continue
			}
			if strings.Contains(strings.ToLower(hay), text) {
				matchText = true
				break
			}
		}
	}
	if !matchText {
		return false
	}
	contains := func(hay, needle string) bool {
		needle = strings.TrimSpace(strings.ToLower(needle))
		if needle == "" {
			return true
		}
		return strings.Contains(strings.ToLower(hay), needle)
	}
	if !contains(m.From+" "+m.FromName, q.From) {
		return false
	}
	if !contains(m.To, q.To) {
		return false
	}
	if !contains(m.Subject, q.Subject) {
		return false
	}
	if !contains(m.Preview, q.Body) {
		return false
	}
	if t, err := ParseSearchDate(q.Since); err == nil && !t.IsZero() {
		if m.Date.Before(t) {
			return false
		}
	}
	if t, err := ParseSearchDate(q.Before); err == nil && !t.IsZero() {
		// before end of day for date-only
		if len(strings.TrimSpace(q.Before)) <= 10 {
			t = t.Add(24 * time.Hour)
		}
		if !m.Date.Before(t) {
			return false
		}
	}
	if q.HasField(FieldAttachment) && text != "" {
		// already matched above; if no attachments text matched it would have failed unless other field matched
	}
	return true
}
