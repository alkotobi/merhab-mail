package mail

import (
	"context"
	"fmt"
	"strconv"

	"merhabmail/internal/imapclient"
	"merhabmail/internal/store"
)

const fetchHeaderBatchSize = 100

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
	for index, uid := range visible {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := cachedByUID[uid]
		if m.HasBody && m.AttachmentsCaptured {
			report(index+1, len(visible), "bodies")
			continue
		}
		raw, bodyErr := source.BodyFull(ctx, uid)
		if bodyErr != nil {
			lastErr = bodyErr
			report(index+1, len(visible), "bodies")
			continue
		}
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
				lastErr = err
			} else {
				hasAttachments = len(attachments) > 0
				captured = true
			}
		} else {
			lastErr = parseErr
		}
		if err := s.store.SetRenderedWithAttachments(ctx, mailbox, uidValidity, uid, text, markup, hasAttachments, captured); err != nil {
			lastErr = err
		}
		report(index+1, len(visible), "bodies")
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
