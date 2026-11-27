package mail

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"merhabmail/internal/config"
	"merhabmail/internal/debug"
	"merhabmail/internal/filter"
	"merhabmail/internal/imapclient"
	"merhabmail/internal/store"
)

const previewLimit = 40

type Service struct {
	source       imapclient.Source
	store        *store.Store
	list         *filter.List
	limit        int
	previewBytes int

	syncMu sync.Mutex
	mu     sync.Mutex

	mailbox     string
	uidValidity uint32
	messages    []Message
	total       int
	blocked     int
	fetched     int
	hasMore     bool
	ready       bool
}

func New(source imapclient.Source, st *store.Store, list *filter.List, limit, previewBytes int) *Service {
	if limit < 1 {
		limit = config.DefaultLimit
	}
	if previewBytes < 0 {
		previewBytes = 0
	}
	return &Service{
		source:       source,
		store:        st,
		list:         list,
		limit:        limit,
		previewBytes: previewBytes,
	}
}

func (s *Service) SetSource(source imapclient.Source) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.source = source
	s.mu.Unlock()
}

func (s *Service) SetIdentity(mailbox string, uidValidity uint32) {
	if s == nil {
		return
	}
	if mailbox == "" {
		mailbox = "INBOX"
	}
	s.mu.Lock()
	s.mailbox = mailbox
	s.uidValidity = uidValidity
	s.mu.Unlock()
}

func (s *Service) Mailboxes(ctx context.Context) ([]Mailbox, error) {
	items, err := s.source.Mailboxes(ctx)
	if err != nil {
		return nil, err
	}
	boxes := make([]Mailbox, 0, len(items))
	for _, item := range items {
		skip := false
		attrs := make([]string, 0, len(item.Attributes))
		for _, attr := range item.Attributes {
			attrs = append(attrs, attr)
			if strings.EqualFold(attr, "\\Noselect") || strings.EqualFold(attr, "\\NonExistent") {
				skip = true
			}
		}
		if skip {
			continue
		}
		boxes = append(boxes, Mailbox{
			Name:       item.Name,
			Delimiter:  item.Delimiter,
			Attributes: attrs,
		})
	}
	return boxes, nil
}

func (s *Service) Refresh(ctx context.Context) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.refresh(ctx)
}

func (s *Service) More(ctx context.Context, step int) ([]Message, error) {
	if step < 1 {
		step = config.DefaultLimit
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.mu.Lock()
	previous := s.limit
	next := s.limit + step
	if next > config.MaxLimit {
		next = config.MaxLimit
	}
	s.limit = next
	s.mu.Unlock()
	messages, err := s.refresh(ctx)
	if err != nil {
		s.mu.Lock()
		s.limit = previous
		s.mu.Unlock()
		return nil, err
	}
	return messages, nil
}

func (s *Service) List(ctx context.Context) ([]Message, error) {
	s.mu.Lock()
	ready := s.ready
	s.mu.Unlock()
	if ready {
		s.mu.Lock()
		out := cloneMessages(s.messages)
		s.mu.Unlock()
		return out, nil
	}
	return s.loadCached(ctx)
}

func (s *Service) Search(ctx context.Context, query string) ([]Message, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return all, nil
	}
	out := make([]Message, 0, len(all))
	for _, m := range all {
		haystack := strings.ToLower(m.From + " " + m.FromName + " " + m.To + " " + m.Subject + " " + m.Preview)
		if strings.Contains(haystack, q) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *Service) Show(ctx context.Context, uid uint32) (Detail, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if _, err := s.List(ctx); err != nil {
		return Detail{}, err
	}
	if err := s.ensureIdentity(ctx); err != nil {
		return Detail{}, err
	}
	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	blocked := s.list.Blocked
	s.mu.Unlock()

	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return Detail{}, err
	}
	var found store.CachedMessage
	ok := false
	for _, m := range cached {
		if m.UID == uid {
			found = m
			ok = true
			break
		}
	}
	if !ok || !s.messageVisible(mailbox, found, blocked) {
		return Detail{}, fmt.Errorf("message %d is unavailable or blacklisted", uid)
	}
	body, markup, stored, err := s.store.Rendered(ctx, mailbox, uidValidity, uid)
	if err != nil {
		return Detail{}, err
	}
	needAttachments := !found.AttachmentsCaptured
	if !stored || markup == "" || needAttachments {
		raw, fetchErr := s.source.BodyFull(ctx, uid)
		if fetchErr != nil {
			if !stored {
				return Detail{}, fetchErr
			}
		} else {
			if !stored || markup == "" {
				text, rendered, renderErr := imapclient.Render(raw)
				if renderErr != nil {
					if !stored {
						return Detail{}, renderErr
					}
				} else {
					body, markup = text, rendered
				}
			}
			attachments, parseErr := imapclient.ParseAttachments(raw)
			if parseErr == nil {
				if err := s.storeAttachments(ctx, mailbox, uidValidity, uid, attachments); err != nil {
					return Detail{}, err
				}
				hasAttachments := len(attachments) > 0
				if err := s.store.SetRenderedWithAttachments(ctx, mailbox, uidValidity, uid, body, markup, hasAttachments, true); err != nil {
					return Detail{}, err
				}
				found.HasAttachments = hasAttachments
				found.AttachmentsCaptured = true
				s.mu.Lock()
				for i := range s.messages {
					if s.messages[i].UID != uid {
						continue
					}
					s.messages[i].HasAttachments = hasAttachments
				}
				s.mu.Unlock()
			}
		}
	}
	if !found.Seen {
		if err := s.source.MarkSeen(ctx, uid); err != nil {
			return Detail{}, err
		}
		flags := append([]string(nil), found.Flags...)
		if !hasFlag(flags, "\\Seen") {
			flags = append(flags, "\\Seen")
		}
		found.Seen = true
		found.Flags = flags
		if err := s.store.UpdateFlags(ctx, mailbox, uidValidity, uid, flags, true); err != nil {
			return Detail{}, err
		}
		s.mu.Lock()
		for i := range s.messages {
			if s.messages[i].UID != uid {
				continue
			}
			s.messages[i].Seen = true
			s.messages[i].Flags = append([]string(nil), flags...)
		}
		s.mu.Unlock()
	}
	body = imapclient.Clean(body)
	format := "html"
	if markup == "" {
		markup = imapclient.PlainHTML(body)
		format = "text"
	}
	storedAttachments, err := s.attachmentMeta(ctx, mailbox, uidValidity, uid)
	if err != nil {
		return Detail{}, err
	}
	return Detail{Message: toMessage(found), Body: body, HTML: markup, Format: format, Attachments: storedAttachments}, nil
}

func (s *Service) MarkUnread(ctx context.Context, uid uint32) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	blocked := s.list.Blocked
	s.mu.Unlock()

	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return err
	}
	var found store.CachedMessage
	ok := false
	for _, m := range cached {
		if m.UID == uid {
			found = m
			ok = true
			break
		}
	}
	if !ok || !s.messageVisible(mailbox, found, blocked) {
		return fmt.Errorf("message %d is unavailable or blacklisted", uid)
	}
	if !found.Seen {
		return nil
	}
	if err := s.source.MarkUnseen(ctx, uid); err != nil {
		return err
	}
	flags := withoutFlag(found.Flags, "\\Seen")
	if err := s.store.UpdateFlags(ctx, mailbox, uidValidity, uid, flags, false); err != nil {
		return err
	}
	s.mu.Lock()
	for i := range s.messages {
		if s.messages[i].UID != uid {
			continue
		}
		s.messages[i].Seen = false
		s.messages[i].Flags = withoutFlag(s.messages[i].Flags, "\\Seen")
	}
	s.mu.Unlock()
	return nil
}

func (s *Service) Archive(ctx context.Context, uid uint32) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	blocked := s.list.Blocked
	s.mu.Unlock()

	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return err
	}
	found := false
	for _, m := range cached {
		if m.UID == uid {
			if !s.messageVisible(mailbox, m, blocked) {
				return fmt.Errorf("message %d is unavailable", uid)
			}
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("message %d is unavailable", uid)
	}
	if err := s.source.Archive(ctx, uid); err != nil {
		return err
	}
	if err := s.store.DeleteUIDs(ctx, mailbox, uidValidity, []uint32{uid}); err != nil {
		return err
	}
	s.mu.Lock()
	messages := s.messages[:0]
	for _, m := range s.messages {
		if m.UID != uid {
			messages = append(messages, m)
		}
	}
	s.messages = messages
	s.fetched = len(messages)
	s.total--
	if s.total < s.fetched {
		s.total = s.fetched
	}
	s.mu.Unlock()
	return nil
}

func (s *Service) Move(ctx context.Context, uid uint32, target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("target mailbox is empty")
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	blocked := s.list.Blocked
	s.mu.Unlock()
	if strings.EqualFold(target, mailbox) {
		return fmt.Errorf("target mailbox matches current folder")
	}
	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return err
	}
	found := false
	for _, m := range cached {
		if m.UID == uid {
			if !s.messageVisible(mailbox, m, blocked) {
				return fmt.Errorf("message %d is unavailable", uid)
			}
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("message %d is unavailable", uid)
	}
	if err := s.source.Move(ctx, uid, target); err != nil {
		return err
	}
	if err := s.store.DeleteUIDs(ctx, mailbox, uidValidity, []uint32{uid}); err != nil {
		return err
	}
	s.mu.Lock()
	messages := s.messages[:0]
	for _, m := range s.messages {
		if m.UID != uid {
			messages = append(messages, m)
		}
	}
	s.messages = messages
	s.fetched = len(messages)
	s.total--
	if s.total < s.fetched {
		s.total = s.fetched
	}
	s.mu.Unlock()
	return nil
}

func (s *Service) AppendSent(ctx context.Context, raw []byte) error {
	if s == nil || s.source == nil {
		return fmt.Errorf("mail source is not available")
	}
	return s.source.AppendSent(ctx, raw)
}

func (s *Service) DeleteMessage(ctx context.Context, uid uint32) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	blocked := s.list.Blocked
	s.mu.Unlock()

	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return err
	}
	found := false
	for _, m := range cached {
		if m.UID == uid {
			if !s.messageVisible(mailbox, m, blocked) {
				return fmt.Errorf("message %d is unavailable", uid)
			}
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("message %d is unavailable", uid)
	}
	if err := s.source.Delete(ctx, uid); err != nil {
		return err
	}
	if err := s.store.DeleteUIDs(ctx, mailbox, uidValidity, []uint32{uid}); err != nil {
		return err
	}
	s.mu.Lock()
	messages := s.messages[:0]
	for _, m := range s.messages {
		if m.UID != uid {
			messages = append(messages, m)
		}
	}
	s.messages = messages
	s.fetched = len(messages)
	s.total--
	if s.total < s.fetched {
		s.total = s.fetched
	}
	s.mu.Unlock()
	return nil
}

func (s *Service) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Stats{
		Total:     s.total,
		Important: len(s.messages),
		Blocked:   s.blocked,
		Limit:     s.limit,
		Fetched:   s.fetched,
		HasMore:   s.hasMore,
		Blacklist: s.list.Counts(),
	}
}

func (s *Service) Blacklist(ctx context.Context) ([]filter.Entry, error) {
	return s.store.Blacklist(ctx)
}

func (s *Service) AddBlacklist(ctx context.Context, kind, value string) (filter.Entry, error) {
	entry, err := s.store.AddBlacklist(ctx, kind, value)
	if err != nil {
		return filter.Entry{}, err
	}
	list, err := s.store.LoadBlacklist(ctx)
	if err != nil {
		return filter.Entry{}, err
	}
	s.mu.Lock()
	s.list = list
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	ready := s.ready
	s.mu.Unlock()
	if ready {
		if _, err := s.store.Reclassify(ctx, mailbox, uidValidity, list); err != nil {
			return filter.Entry{}, err
		}
		if _, err := s.loadCached(ctx); err != nil {
			return filter.Entry{}, err
		}
	}
	return entry, nil
}

func (s *Service) RemoveBlacklist(ctx context.Context, kind, value string) (filter.Entry, error) {
	entry, err := s.store.RemoveBlacklist(ctx, kind, value)
	if err != nil {
		return filter.Entry{}, err
	}
	list, err := s.store.LoadBlacklist(ctx)
	if err != nil {
		return filter.Entry{}, err
	}
	s.mu.Lock()
	s.list = list
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	ready := s.ready
	s.mu.Unlock()
	if ready {
		if _, err := s.store.Reclassify(ctx, mailbox, uidValidity, list); err != nil {
			return filter.Entry{}, err
		}
		if _, err := s.loadCached(ctx); err != nil {
			return filter.Entry{}, err
		}
	}
	return entry, nil
}

func (s *Service) SetBlacklist(list *filter.List) {
	if list == nil {
		list = filter.New()
	}
	s.mu.Lock()
	s.list = list
	s.mu.Unlock()
}

func (s *Service) Reload(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.ensureIdentity(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	list := s.list
	s.mu.Unlock()
	if _, err := s.store.Reclassify(ctx, mailbox, uidValidity, list); err != nil {
		return err
	}
	_, err := s.loadCached(ctx)
	return err
}

func (s *Service) refresh(ctx context.Context) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	limit := s.limit
	list := s.list
	s.mu.Unlock()

	mailbox := s.source.Mailbox()
	if mailbox == "" {
		mailbox = "INBOX"
	}
	uidValidity, err := s.source.UIDValidity(ctx)
	if err != nil {
		return nil, err
	}
	key := "uidvalidity:" + mailbox
	current := strconv.FormatUint(uint64(uidValidity), 10)
	stored, ok, err := s.store.Meta(ctx, key)
	if err != nil {
		return nil, err
	}
	if ok && stored != current {
		if err := s.store.DeleteMailbox(ctx, mailbox); err != nil {
			return nil, err
		}
	}
	if !ok || stored != current {
		if err := s.store.SetMeta(ctx, key, current); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	s.mailbox = mailbox
	s.uidValidity = uidValidity
	s.mu.Unlock()

	uids, err := s.source.UIDs(ctx)
	if err != nil {
		return nil, err
	}
	windowSize := len(uids)
	if windowSize > limit {
		windowSize = limit
	}
	window := uids[:windowSize]

	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return nil, err
	}
	cachedByUID := map[uint32]store.CachedMessage{}
	for _, m := range cached {
		cachedByUID[m.UID] = m
	}
	missing := make([]uint32, 0)
	for _, uid := range window {
		if _, found := cachedByUID[uid]; !found {
			missing = append(missing, uid)
		}
	}
	if len(missing) > 0 {
		headers, err := s.source.Headers(ctx, missing)
		if err != nil {
			return nil, err
		}
		for _, h := range headers {
			m := store.CachedMessage{
				Mailbox:     mailbox,
				UIDValidity: uidValidity,
				UID:         h.UID,
				From:        h.From,
				FromName:    h.FromName,
				Domain:      store.DomainOf(h.From),
				To:          h.To,
				Subject:     h.Subject,
				Date:        h.Date,
				Flags:       append([]string(nil), h.Flags...),
				Seen:        h.Seen,
				Hidden:      list.Blocked(h.From, h.Subject),
			}
			if err := s.store.UpsertHeader(ctx, m); err != nil {
				return nil, err
			}
			cachedByUID[h.UID] = m
		}
	}

	if s.previewBytes > 0 {
		previewed := 0
		for _, uid := range window {
			if previewed >= previewLimit {
				break
			}
			m, found := cachedByUID[uid]
			if found && !m.Hidden && m.Preview != "" {
				cleaned := imapclient.Clean(m.Preview)
				if cleaned != m.Preview {
					if err := s.store.SetPreview(ctx, mailbox, uidValidity, uid, cleaned); err != nil {
						return nil, err
					}
					m.Preview = cleaned
					cachedByUID[uid] = m
				}
			}
			if !found || m.Hidden || m.Preview != "" {
				continue
			}
			preview, err := s.source.Preview(ctx, uid, s.previewBytes)
			if err != nil {
				continue
			}
			if err := s.store.SetPreview(ctx, mailbox, uidValidity, uid, preview); err != nil {
				return nil, err
			}
			m.Preview = preview
			cachedByUID[uid] = m
			previewed++
		}
	}

	live := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		live[uid] = true
	}
	cachedUIDs, err := s.store.CachedUIDs(ctx, mailbox, uidValidity)
	if err != nil {
		return nil, err
	}
	stale := make([]uint32, 0)
	for _, uid := range cachedUIDs {
		if !live[uid] {
			stale = append(stale, uid)
		}
	}
	if len(stale) > 0 {
		if err := s.store.DeleteUIDs(ctx, mailbox, uidValidity, stale); err != nil {
			return nil, err
		}
	}

	cached, err = s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return nil, err
	}
	refreshUIDs := make([]uint32, 0, len(cached))
	for _, m := range cached {
		refreshUIDs = append(refreshUIDs, m.UID)
	}
	if len(refreshUIDs) > 0 {
		flagMap, err := s.source.Flags(ctx, refreshUIDs)
		if err != nil {
			return nil, err
		}
		for _, m := range cached {
			flags, found := flagMap[m.UID]
			if !found {
				continue
			}
			seen := hasFlag(flags, "\\Seen")
			if sameStrings(flags, m.Flags) && seen == m.Seen {
				continue
			}
			if err := s.store.UpdateFlags(ctx, mailbox, uidValidity, m.UID, flags, seen); err != nil {
				return nil, err
			}
		}
	}

	if _, err := s.store.Reclassify(ctx, mailbox, uidValidity, list); err != nil {
		return nil, err
	}
	s.moveBlacklistedToJunk(ctx, mailbox, uids)
	if err := s.store.SetMeta(ctx, "uidcount:"+mailbox, strconv.Itoa(len(uids))); err != nil {
		return nil, err
	}
	return s.loadCached(ctx)
}

func (s *Service) moveBlacklistedToJunk(ctx context.Context, mailbox string, uids []uint32) {
	if s == nil || s.source == nil || isJunkMailbox(mailbox) {
		return
	}
	live := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		live[uid] = true
	}
	s.mu.Lock()
	uidValidity := s.uidValidity
	s.mu.Unlock()
	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		debug.Log("mail", "junk scan failed: %v", err)
		return
	}
	for _, item := range cached {
		if !item.Hidden || !live[item.UID] {
			continue
		}
		if err := s.source.MoveToJunk(ctx, item.UID); err != nil {
			debug.Log("mail", "move uid %d to junk failed: %v", item.UID, err)
			continue
		}
		debug.Log("mail", "moved blacklisted uid %d from %s to junk", item.UID, mailbox)
	}
}

func (s *Service) messageVisible(mailbox string, message store.CachedMessage, blocked func(string, string) bool) bool {
	if isJunkMailbox(mailbox) {
		return true
	}
	return !message.Hidden && !blocked(message.From, message.Subject)
}

func isJunkMailbox(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "junk", "spam", "inbox.junk", "[gmail]/spam":
		return true
	default:
		return false
	}
}

func (s *Service) loadCached(ctx context.Context) ([]Message, error) {
	if err := s.ensureIdentity(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	limit := s.limit
	s.mu.Unlock()

	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return nil, err
	}
	if len(cached) > limit {
		cached = cached[:limit]
	}
	messages := make([]Message, 0, len(cached))
	blocked := 0
	for _, m := range cached {
		if !s.messageVisible(mailbox, m, s.list.Blocked) {
			blocked++
			continue
		}
		messages = append(messages, toMessage(m))
	}
	if isJunkMailbox(mailbox) {
		blocked = 0
	}
	total := len(cached)
	if value, ok, err := s.store.Meta(ctx, "uidcount:"+mailbox); err == nil && ok {
		if parsed, err := strconv.Atoi(value); err == nil && parsed >= 0 {
			total = parsed
		}
	}
	s.mu.Lock()
	s.messages = messages
	s.total = total
	s.blocked = blocked
	s.fetched = len(cached)
	s.hasMore = total > limit && limit < config.MaxLimit
	s.ready = true
	s.mu.Unlock()
	return cloneMessages(messages), nil
}

func (s *Service) ensureIdentity(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mailbox != "" {
		return nil
	}
	mailbox := s.source.Mailbox()
	if mailbox == "" {
		mailbox = "INBOX"
	}
	uidValidity := uint32(0)
	if value, ok, err := s.store.Meta(ctx, "uidvalidity:"+mailbox); err != nil {
		return err
	} else if ok {
		if parsed, err := strconv.ParseUint(value, 10, 32); err == nil {
			uidValidity = uint32(parsed)
		}
	}
	s.mailbox = mailbox
	s.uidValidity = uidValidity
	return nil
}

func toMessage(m store.CachedMessage) Message {
	return Message{
		UID:            m.UID,
		From:           m.From,
		FromName:       m.FromName,
		To:             m.To,
		Subject:        m.Subject,
		Date:           m.Date,
		Flags:          append([]string(nil), m.Flags...),
		Seen:           m.Seen,
		Preview:        imapclient.Clean(m.Preview),
		HasAttachments: m.HasAttachments,
	}
}

func cloneMessages(in []Message) []Message {
	out := make([]Message, len(in))
	copy(out, in)
	return out
}

func hasFlag(flags []string, want string) bool {
	for _, flag := range flags {
		if flag == want {
			return true
		}
	}
	return false
}

func withoutFlag(flags []string, drop string) []string {
	out := make([]string, 0, len(flags))
	for _, flag := range flags {
		if flag != drop {
			out = append(out, flag)
		}
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
