package mail

import (
	"context"
	"fmt"
	"strconv"

	"merhabmail/internal/imapclient"
	"merhabmail/internal/store"
)

const (
	fetchHeaderBatchSize = 100
	fetchBodyBatchSize   = 8
)

func (s *Service) FetchAll(ctx context.Context, progress func(done, total int, phase string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if _, err := s.List(ctx); err != nil {
		return err
	}
	if err := s.ensureIdentity(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	source := s.source
	mailbox := s.mailbox
	blocklist := s.list
	s.mu.Unlock()
	if source == nil || blocklist == nil {
		return fmt.Errorf("folder is not ready")
	}
	uidValidity, err := source.UIDValidity(ctx)
	if err != nil {
		return err
	}
	if uidValidity == 0 {
		uidValidity = 1
	}
	identityKey := "uidvalidity:" + mailbox
	if stored, ok, metaErr := s.store.Meta(ctx, identityKey); metaErr != nil {
		return metaErr
	} else if ok && stored != strconv.FormatUint(uint64(uidValidity), 10) {
		if err := s.store.DeleteMailbox(ctx, mailbox); err != nil {
			return err
		}
	}
	if err := s.store.SetMeta(ctx, identityKey, strconv.FormatUint(uint64(uidValidity), 10)); err != nil {
		return err
	}
	s.SetIdentity(mailbox, uidValidity)
	report := func(done, total int, phase string) {
		if progress != nil {
			progress(done, total, phase)
		}
	}
	uids, err := source.UIDs(ctx)
	if err != nil {
		return err
	}
	var uidNext uint32 = 1
	for _, uid := range uids {
		if uid >= uidNext {
			uidNext = uid + 1
		}
	}
	s.mu.Lock()
	s.syncUIDCount = len(uids)
	s.syncUIDNext = uidNext
	s.mu.Unlock()
	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return err
	}
	cachedByUID := make(map[uint32]store.CachedMessage, len(cached))
	for _, m := range cached {
		cachedByUID[m.UID] = m
	}
	total := len(uids)
	var lastErr error
	report(0, total, "headers")
	for start := 0; start < len(uids); start += fetchHeaderBatchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + fetchHeaderBatchSize
		if end > len(uids) {
			end = len(uids)
		}
		batch := uids[start:end]
		headers, headerErr := source.Headers(ctx, batch)
		if headerErr != nil {
			lastErr = headerErr
			report(end, total, "headers")
			continue
		}
		info, infoErr := source.AttachmentInfo(ctx, batch)
		if infoErr != nil {
			lastErr = infoErr
		}
		for _, h := range headers {
			hidden := blocklist.Blocked(h.From, h.Subject)
			if hidden {
				if err := source.MoveToJunk(ctx, h.UID); err != nil {
					lastErr = err
				}
				continue
			}
			prior := cachedByUID[h.UID]
			m := store.CachedMessage{
				Mailbox:             mailbox,
				UIDValidity:         uidValidity,
				UID:                 h.UID,
				From:                h.From,
				FromName:            h.FromName,
				Domain:              store.DomainOf(h.From),
				To:                  h.To,
				Subject:             h.Subject,
				Date:                h.Date,
				Flags:               append([]string(nil), h.Flags...),
				Seen:                h.Seen,
				HasAttachments:      prior.HasAttachments || info[h.UID],
				AttachmentsCaptured: prior.AttachmentsCaptured,
				Hidden:              false,
			}
			if err := s.store.UpsertHeader(ctx, m); err != nil {
				lastErr = err
				continue
			}
			cachedByUID[h.UID] = m
		}
		report(end, total, "headers")
	}
	live := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		live[uid] = true
	}
	stale := make([]uint32, 0)
	for uid := range cachedByUID {
		if !live[uid] {
			stale = append(stale, uid)
		}
	}
	if len(stale) > 0 {
		if err := s.store.DeleteUIDs(ctx, mailbox, uidValidity, stale); err != nil {
			lastErr = err
		}
	}
	if err := s.store.SetMeta(ctx, "uidcount:"+mailbox, strconv.Itoa(len(uids))); err != nil {
		lastErr = err
	}
	cached, err = s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return err
	}
	visible := make([]uint32, 0, len(cached))
	for _, m := range cached {
		if !m.Hidden || isJunkMailbox(mailbox) {
			visible = append(visible, m.UID)
		}
	}
	report(0, len(visible), "bodies")
	pending := make([]uint32, 0, len(visible))
	for _, uid := range visible {
		m := cachedByUID[uid]
		if m.HasBody && m.AttachmentsCaptured {
			continue
		}
		pending = append(pending, uid)
	}
	done := len(visible) - len(pending)
	report(done, len(visible), "bodies")
	for start := 0; start < len(pending); start += fetchBodyBatchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + fetchBodyBatchSize
		if end > len(pending) {
			end = len(pending)
		}
		batch := pending[start:end]
		bodies, bodyErr := source.Bodies(ctx, batch)
		if bodyErr != nil {
			lastErr = bodyErr
		} else {
			for _, uid := range batch {
				raw, ok := bodies[uid]
				if !ok {
					continue
				}
				if err := s.storeFetchedBody(ctx, mailbox, uidValidity, uid, raw, cachedByUID[uid]); err != nil {
					lastErr = err
				}
			}
		}
		done += len(batch)
		report(done, len(visible), "bodies")
	}
	s.mu.Lock()
	if total > s.limit {
		s.limit = total
	}
	s.mu.Unlock()
	if _, err := s.loadCached(ctx); err != nil {
		lastErr = err
	}
	report(len(visible), len(visible), "complete")
	return lastErr
}

func (s *Service) storeFetchedBody(ctx context.Context, mailbox string, uidValidity, uid uint32, raw []byte, m store.CachedMessage) error {
	text, markup, renderErr := imapclient.Render(raw)
	if renderErr != nil {
		text = imapclient.Clean(string(raw))
		markup = imapclient.PlainHTML(text)
	}
	attachments, parseErr := imapclient.ParseAttachments(raw)
	hasAttachments := m.HasAttachments
	captured := false
	if parseErr == nil {
		if err := s.storeAttachments(ctx, mailbox, uidValidity, uid, attachments); err != nil {
			return err
		}
		hasAttachments = len(attachments) > 0
		captured = true
	} else {
		return parseErr
	}
	return s.store.SetRenderedWithAttachments(ctx, mailbox, uidValidity, uid, text, markup, hasAttachments, captured)
}
