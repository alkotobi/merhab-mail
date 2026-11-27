package filter

import (
	"fmt"
	"net/mail"
	"sort"
	"strings"
	"sync"
)

type Kind string

const (
	KindSender  Kind = "sender"
	KindDomain  Kind = "domain"
	KindSubject Kind = "subject"
)

type Entry struct {
	Kind  Kind   `json:"kind"`
	Value string `json:"value"`
}

type List struct {
	mu       sync.RWMutex
	senders  map[string]struct{}
	domains  map[string]struct{}
	subjects []string
}

func New() *List {
	return &List{
		senders: make(map[string]struct{}),
		domains: make(map[string]struct{}),
	}
}

func ParseKind(v string) (Kind, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "sender", "from", "email", "address":
		return KindSender, nil
	case "domain", "host":
		return KindDomain, nil
	case "subject", "word", "text":
		return KindSubject, nil
	default:
		return "", fmt.Errorf("unknown blacklist kind %q", v)
	}
}

func (l *List) Blocked(from, subject string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	sender := strings.ToLower(strings.TrimSpace(from))
	if a, err := mail.ParseAddress(sender); err == nil {
		sender = strings.ToLower(a.Address)
	}
	if _, ok := l.senders[sender]; ok {
		return true
	}
	host := sender
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if host == "" {
		return false
	}
	if _, ok := l.domains[host]; ok {
		return true
	}
	for domain := range l.domains {
		if strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	s := strings.ToLower(strings.TrimSpace(subject))
	for _, word := range l.subjects {
		if word != "" && strings.Contains(s, word) {
			return true
		}
	}
	return false
}

func (l *List) Add(kind Kind, value string) (Entry, error) {
	v, err := normalize(kind, value)
	if err != nil {
		return Entry{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch kind {
	case KindSender:
		l.senders[v] = struct{}{}
	case KindDomain:
		l.domains[v] = struct{}{}
	case KindSubject:
		for _, existing := range l.subjects {
			if existing == v {
				return Entry{Kind: kind, Value: v}, nil
			}
		}
		l.subjects = append(l.subjects, v)
	default:
		return Entry{}, fmt.Errorf("unknown blacklist kind %q", kind)
	}
	return Entry{Kind: kind, Value: v}, nil
}

func (l *List) Remove(kind Kind, value string) (Entry, error) {
	v, err := normalize(kind, value)
	if err != nil {
		return Entry{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch kind {
	case KindSender:
		delete(l.senders, v)
	case KindDomain:
		delete(l.domains, v)
	case KindSubject:
		out := l.subjects[:0]
		for _, existing := range l.subjects {
			if existing != v {
				out = append(out, existing)
			}
		}
		l.subjects = out
	default:
		return Entry{}, fmt.Errorf("unknown blacklist kind %q", kind)
	}
	return Entry{Kind: kind, Value: v}, nil
}

func (l *List) Entries() []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Entry, 0, len(l.senders)+len(l.domains)+len(l.subjects))
	for v := range l.senders {
		out = append(out, Entry{Kind: KindSender, Value: v})
	}
	for v := range l.domains {
		out = append(out, Entry{Kind: KindDomain, Value: v})
	}
	for _, v := range l.subjects {
		out = append(out, Entry{Kind: KindSubject, Value: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind == out[j].Kind {
			return out[i].Value < out[j].Value
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

func (l *List) Counts() map[string]int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return map[string]int{
		string(KindSender):  len(l.senders),
		string(KindDomain):  len(l.domains),
		string(KindSubject): len(l.subjects),
	}
}

func normalize(kind Kind, value string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return "", fmt.Errorf("blacklist value is empty")
	}
	if kind == KindSender {
		if a, err := mail.ParseAddress(v); err == nil {
			v = strings.ToLower(a.Address)
		}
	}
	if kind == KindDomain {
		v = strings.TrimPrefix(v, "@")
		if i := strings.LastIndex(v, "@"); i >= 0 {
			v = v[i+1:]
		}
	}
	return v, nil
}
