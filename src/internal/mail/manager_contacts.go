package mail

import (
	"context"
	"fmt"
	"strings"

	"merhabmail/internal/registry"
)

func (m *Manager) Contacts(ctx context.Context) ([]registry.Contact, error) {
	if m == nil || m.reg == nil {
		return nil, fmt.Errorf("registry is nil")
	}
	return m.reg.Contacts(m.effective(ctx))
}

func (m *Manager) AddContact(ctx context.Context, email, name string) (registry.Contact, error) {
	if m == nil || m.reg == nil {
		return registry.Contact{}, fmt.Errorf("registry is nil")
	}
	contact, err := m.reg.AddContact(m.effective(ctx), email, name, "manual")
	if err != nil {
		return registry.Contact{}, err
	}
	m.notifyContacts()
	return contact, nil
}

func (m *Manager) RemoveContact(ctx context.Context, email string) error {
	if m == nil || m.reg == nil {
		return fmt.Errorf("registry is nil")
	}
	if err := m.reg.RemoveContact(m.effective(ctx), email); err != nil {
		return err
	}
	m.notifyContacts()
	return nil
}

func (m *Manager) SearchContacts(ctx context.Context, query string) ([]registry.Contact, error) {
	if m == nil || m.reg == nil {
		return nil, fmt.Errorf("registry is nil")
	}
	return m.reg.SearchContacts(m.effective(ctx), query, 50)
}

func (m *Manager) rememberContacts(ctx context.Context, ownEmail string, messages []Message) {
	if m == nil || m.reg == nil || len(messages) == 0 {
		return
	}
	seen := make(map[string]bool)
	candidates := make([]registry.Contact, 0, len(messages))
	for _, item := range messages {
		email := strings.TrimSpace(item.From)
		if email == "" || strings.EqualFold(email, strings.TrimSpace(ownEmail)) {
			continue
		}
		normalized, err := registry.NormalizeEmail(email)
		if err != nil || seen[normalized] {
			continue
		}
		seen[normalized] = true
		candidates = append(candidates, registry.Contact{Email: normalized, Name: strings.TrimSpace(item.FromName), Source: "incoming"})
	}
	added, err := m.reg.AddContacts(m.effective(ctx), candidates)
	if err != nil || added == 0 {
		return
	}
	m.notifyContacts()
}

func (m *Manager) notifyContacts() {
	m.notify("mail.contacts.changed", map[string]any{"count": 1})
}
