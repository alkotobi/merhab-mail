package mail

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"merhabmail/internal/debug"
	"merhabmail/internal/filter"
	"merhabmail/internal/imapclient"
	"merhabmail/internal/store"
)

const (
	headerBatch      = 200
	fullSyncInterval = 30 * time.Minute
	maxStaleScan     = 5000
)

func (s *Service) refresh(ctx context.Context) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil || s.source == nil || s.store == nil {
		return nil, fmt.Errorf("mail source is unavailable")
	}
	s.mu.Lock()
	limit := s.limit
	list := s.list
	s.mu.Unlock()

	mailbox := s.source.Mailbox()
	if mailbox == "" {
		mailbox = "INBOX"
	}
	status, err := s.source.SyncStatus(ctx)
	if err != nil {
		return nil, err
	}
	uidValidity := status.UIDValidity
	if uidValidity == 0 {
		uidValidity, err = s.source.UIDValidity(ctx)
		if err != nil {
			return nil, err
		}
	}
	if err := s.prepareMailbox(ctx, mailbox, uidValidity); err != nil {
		return nil, err
	}

	start := s.metaUint(ctx, "uidnext:"+mailbox)
	modseq := s.metaUint(ctx, "modseq:"+mailbox)
	lastFull := s.metaUint(ctx, "last_full_sync:"+mailbox)
	now := time.Now()
	full := start == 0 || lastFull == 0 || now.Sub(time.Unix(int64(lastFull), 0)) >= fullSyncInterval
	if !full {
		if err := s.incremental(ctx, mailbox, uidValidity, status, start, modseq, list); err != nil {
			return nil, err
		}
		count, err := s.store.CachedCount(ctx, mailbox, uidValidity)
		if err != nil {
			return nil, err
		}
		target := int(status.NumMessages)
		if target > limit {
			target = limit
		}
		if target > 0 && count < target {
			full = true
		} else if status.NumMessages > 0 && int(status.NumMessages) <= limit && int(status.NumMessages) != count {
			full = true
		}
	}
	if full {
		if err := s.fullSync(ctx, mailbox, uidValidity, status, limit, list); err != nil {
			return nil, err
		}
	}
	if s.previewBytes > 0 {
		if err := s.cachePreviews(ctx, mailbox, uidValidity, limit); err != nil {
			return nil, err
		}
	}
	if _, err := s.store.Reclassify(ctx, mailbox, uidValidity, list); err != nil {
		return nil, err
	}
	if full {
		s.moveBlacklistedToJunk(ctx, mailbox)
	}
	if err := s.store.SetMeta(ctx, "uidcount:"+mailbox, strconv.Itoa(int(status.NumMessages))); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.syncUIDCount = int(status.NumMessages)
	s.syncUIDNext = status.UIDNext
	s.syncModSeq = status.HighestModSeq
	s.lastFullSyncAt = int64(s.metaUint(ctx, "last_full_sync:"+mailbox))
	s.mu.Unlock()
	return s.loadCached(ctx)
}

func (s *Service) SyncState() (uidValidity uint32, uidCount int, uidNext uint32, modseq uint64, lastFullSyncAt int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uidValidity, s.syncUIDCount, s.syncUIDNext, s.syncModSeq, s.lastFullSyncAt
}

func (s *Service) prepareMailbox(ctx context.Context, mailbox string, uidValidity uint32) error {
	key := "uidvalidity:" + mailbox
	stored, ok, err := s.store.Meta(ctx, key)
	if err != nil {
		return err
	}
	current := strconv.FormatUint(uint64(uidValidity), 10)
	if ok && stored != current {
		if err := s.store.DeleteMailbox(ctx, mailbox); err != nil {
			return err
		}
		for _, prefix := range []string{"uidnext:", "modseq:", "uidcount:", "last_full_sync:"} {
			if err := s.store.SetMeta(ctx, prefix+mailbox, "0"); err != nil {
				return err
			}
		}
	}
	if !ok || stored != current {
		if err := s.store.SetMeta(ctx, key, current); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.mailbox = mailbox
	s.uidValidity = uidValidity
	s.mu.Unlock()
	return nil
}

func (s *Service) incremental(ctx context.Context, mailbox string, uidValidity uint32, status imapclient.SyncStatus, start, modseq uint64, list *filter.List) error {
	headers, err := s.source.HeadersSince(ctx, uint32(start))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sort.Slice(headers, func(i, j int) bool { return headers[i].UID < headers[j].UID })
	next := status.UIDNext
	if len(headers) > headerBatch {
		headers = headers[:headerBatch]
		next = headers[len(headers)-1].UID + 1
	}
	if err := s.cacheHeaders(ctx, mailbox, uidValidity, headers, list); err != nil {
		return err
	}
	if next == 0 {
		next = uint32(start)
	}
	if err := s.store.SetMeta(ctx, "uidnext:"+mailbox, strconv.FormatUint(uint64(next), 10)); err != nil {
		return err
	}
	if status.HighestModSeq > 0 && modseq > 0 && status.HighestModSeq >= modseq {
		flags, err := s.source.FlagsChangedSince(ctx, modseq)
		if err != nil {
			return err
		}
		if err := s.applyFlags(ctx, mailbox, uidValidity, flags); err != nil {
			return err
		}
	} else if err := s.refreshWindowFlags(ctx, mailbox, uidValidity); err != nil {
		return err
	}
	if status.HighestModSeq > 0 {
		if err := s.store.SetMeta(ctx, "modseq:"+mailbox, strconv.FormatUint(status.HighestModSeq, 10)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) fullSync(ctx context.Context, mailbox string, uidValidity uint32, status imapclient.SyncStatus, limit int, list *filter.List) error {
	uids, err := s.source.UIDs(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	window := uids
	if len(window) > limit {
		window = window[len(window)-limit:]
	}
	cached, err := s.store.CachedWindow(ctx, mailbox, uidValidity, len(window)+headerBatch)
	if err != nil {
		return err
	}
	found := make(map[uint32]bool, len(cached))
	for _, m := range cached {
		found[m.UID] = true
	}
	missing := make([]uint32, 0, len(window))
	for _, uid := range window {
		if !found[uid] {
			missing = append(missing, uid)
		}
	}
	if len(missing) > headerBatch {
		missing = missing[:headerBatch]
	}
	if len(missing) > 0 {
		headers, err := s.source.Headers(ctx, missing)
		if err != nil {
			return err
		}
		if err := s.cacheHeaders(ctx, mailbox, uidValidity, headers, list); err != nil {
			return err
		}
	}
	if len(uids) <= maxStaleScan {
		if err := s.deleteStale(ctx, mailbox, uidValidity, uids); err != nil {
			return err
		}
	}
	if err := s.applyFlagsForUIDs(ctx, mailbox, uidValidity, window); err != nil {
		return err
	}
	now := strconv.FormatInt(time.Now().Unix(), 10)
	if err := s.store.SetMeta(ctx, "uidnext:"+mailbox, strconv.FormatUint(uint64(status.UIDNext), 10)); err != nil {
		return err
	}
	if err := s.store.SetMeta(ctx, "modseq:"+mailbox, strconv.FormatUint(status.HighestModSeq, 10)); err != nil {
		return err
	}
	if err := s.store.SetMeta(ctx, "last_full_sync:"+mailbox, now); err != nil {
		return err
	}
	return nil
}

func (s *Service) cacheHeaders(ctx context.Context, mailbox string, uidValidity uint32, headers []imapclient.Header, list *filter.List) error {
	for _, h := range headers {
		if err := ctx.Err(); err != nil {
			return err
		}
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
			return err
		}
	}
	return nil
}

func (s *Service) applyFlags(ctx context.Context, mailbox string, uidValidity uint32, flags map[uint32][]string) error {
	for uid, f := range flags {
		seen := hasFlag(f, "\\Seen")
		if err := s.store.UpdateFlags(ctx, mailbox, uidValidity, uid, f, seen); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) applyFlagsForUIDs(ctx context.Context, mailbox string, uidValidity uint32, uids []uint32) error {
	if len(uids) == 0 {
		return nil
	}
	flags, err := s.source.Flags(ctx, uids)
	if err != nil {
		return err
	}
	return s.applyFlags(ctx, mailbox, uidValidity, flags)
}

func (s *Service) refreshWindowFlags(ctx context.Context, mailbox string, uidValidity uint32) error {
	s.mu.Lock()
	limit := s.limit
	s.mu.Unlock()
	window, err := s.store.CachedWindow(ctx, mailbox, uidValidity, limit)
	if err != nil {
		return err
	}
	uids := make([]uint32, 0, len(window))
	for _, m := range window {
		uids = append(uids, m.UID)
	}
	return s.applyFlagsForUIDs(ctx, mailbox, uidValidity, uids)
}

func (s *Service) deleteStale(ctx context.Context, mailbox string, uidValidity uint32, live []uint32) error {
	liveSet := make(map[uint32]bool, len(live))
	for _, uid := range live {
		liveSet[uid] = true
	}
	cached, err := s.store.CachedUIDs(ctx, mailbox, uidValidity)
	if err != nil {
		return err
	}
	stale := make([]uint32, 0)
	for _, uid := range cached {
		if !liveSet[uid] {
			stale = append(stale, uid)
		}
	}
	if len(stale) == 0 {
		return nil
	}
	return s.store.DeleteUIDs(ctx, mailbox, uidValidity, stale)
}

func (s *Service) cachePreviews(ctx context.Context, mailbox string, uidValidity uint32, limit int) error {
	window, err := s.store.CachedWindow(ctx, mailbox, uidValidity, limit)
	if err != nil {
		return err
	}
	previewed := 0
	for _, m := range window {
		if err := ctx.Err(); err != nil {
			return err
		}
		if m.Hidden {
			continue
		}
		if m.Preview != "" {
			if cleaned := imapclient.Clean(m.Preview); cleaned != m.Preview {
				if err := s.store.SetPreview(ctx, mailbox, uidValidity, m.UID, cleaned); err != nil {
					return err
				}
			}
			continue
		}
		if previewed >= previewLimit {
			break
		}
		preview, err := s.source.Preview(ctx, m.UID, s.previewBytes)
		if err != nil {
			continue
		}
		if err := s.store.SetPreview(ctx, mailbox, uidValidity, m.UID, imapclient.Clean(preview)); err != nil {
			return err
		}
		previewed++
	}
	return nil
}

func (s *Service) moveBlacklistedToJunk(ctx context.Context, mailbox string) {
	if s == nil || s.source == nil || isJunkMailbox(mailbox) {
		return
	}
	s.mu.Lock()
	uidValidity := s.uidValidity
	s.mu.Unlock()
	cached, err := s.store.CachedWindow(ctx, mailbox, uidValidity, s.limit)
	if err != nil {
		debug.Log("mail", "junk scan failed: %v", err)
		return
	}
	for _, item := range cached {
		if !item.Hidden {
			continue
		}
		if err := s.source.MoveToJunk(ctx, item.UID); err != nil {
			debug.Log("mail", "move uid %d to junk failed: %v", item.UID, err)
			continue
		}
		debug.Log("mail", "moved blacklisted uid %d from %s to junk", item.UID, mailbox)
	}
}

func (s *Service) metaUint(ctx context.Context, key string) uint64 {
	value, ok, err := s.store.Meta(ctx, key)
	if err != nil || !ok {
		return 0
	}
	parsed, _ := strconv.ParseUint(value, 10, 64)
	return parsed
}
