package filter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type document struct {
	Senders  []string `json:"senders"`
	Domains  []string `json:"domains"`
	Subjects []string `json:"subjects"`
}

func Load(path string) (*List, error) {
	list := New()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return list, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read blacklist: %w", err)
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse blacklist: %w", err)
	}
	for _, v := range doc.Senders {
		if _, err := list.Add(KindSender, v); err != nil {
			return nil, err
		}
	}
	for _, v := range doc.Domains {
		if _, err := list.Add(KindDomain, v); err != nil {
			return nil, err
		}
	}
	for _, v := range doc.Subjects {
		if _, err := list.Add(KindSubject, v); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (l *List) Save(path string) error {
	doc := document{}
	for _, entry := range l.Entries() {
		switch entry.Kind {
		case KindSender:
			doc.Senders = append(doc.Senders, entry.Value)
		case KindDomain:
			doc.Domains = append(doc.Domains, entry.Value)
		case KindSubject:
			doc.Subjects = append(doc.Subjects, entry.Value)
		}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode blacklist: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create blacklist dir: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write blacklist: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace blacklist: %w", err)
	}
	return nil
}
