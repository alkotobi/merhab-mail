package mail

import (
	"context"
	"fmt"
	"strings"

	"merhabmail/internal/store"
)

func withSeenFlag(flags []string, read bool) []string {
	if !read {
		return withoutFlag(flags, "\\Seen")
	}
	for _, flag := range flags {
		if flag == "\\Seen" {
			return flags
		}
	}
	return append(append([]string(nil), flags...), "\\Seen")
}

func (s *Service) visibleCached(ctx context.Context, uids []uint32) (string, uint32, []uint32, map[uint32]store.CachedMessage, error) {
	s.mu.Lock()
	mailbox := s.mailbox
	uidValidity := s.uidValidity
	blocked := s.list.Blocked
	s.mu.Unlock()

	cached, err := s.store.Cached(ctx, mailbox, uidValidity)
	if err != nil {
		return "", 0, nil, nil, err
	}
	visible := make(map[uint32]store.CachedMessage, len(cached))
	for _, message := range cached {
		if s.messageVisible(mailbox, message, blocked) {
			visible[message.UID] = message
		}
	}
	targets := make([]uint32, 0, len(uids))
	seen := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		if seen[uid] {
			continue
		}
		seen[uid] = true
		if _, ok := visible[uid]; ok {
			targets = append(targets, uid)
		}
	}
	return mailbox, uidValidity, targets, visible, nil
}

func (s *Service) SetRead(ctx context.Context, uids []uint32, read bool) error {
	if len(uids) == 0 {
		return nil
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	mailbox, uidValidity, targets, visible, err := s.visibleCached(ctx, uids)
	if err != nil {
		return err
	}
	changes := make([]uint32, 0, len(targets))
	for _, uid := range targets {
		if visible[uid].Seen != read {
			changes = append(changes, uid)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	if err := s.source.SetRead(ctx, changes, read); err != nil {
		return err
	}
	for _, uid := range changes {
		flags := withSeenFlag(visible[uid].Flags, read)
		if err := s.store.UpdateFlags(ctx, mailbox, uidValidity, uid, flags, read); err != nil {
			return err
		}
	}
	changed := make(map[uint32]bool, len(changes))
	for _, uid := range changes {
		changed[uid] = true
	}
	s.mu.Lock()
	for i := range s.messages {
		if changed[s.messages[i].UID] {
			s.messages[i].Seen = read
			s.messages[i].Flags = withSeenFlag(s.messages[i].Flags, read)
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *Service) removeMany(ctx context.Context, uids []uint32, apply func([]uint32) error) error {
	if len(uids) == 0 {
		return nil
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	mailbox, uidValidity, targets, _, err := s.visibleCached(ctx, uids)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	if err := apply(targets); err != nil {
		return err
	}
	if err := s.store.DeleteUIDs(ctx, mailbox, uidValidity, targets); err != nil {
		return err
	}
	if _, err := s.loadCached(ctx); err != nil {
		return err
	}
	return nil
}

func (s *Service) DeleteMany(ctx context.Context, uids []uint32) error {
	return s.removeMany(ctx, uids, func(targets []uint32) error {
		return s.source.DeleteMany(ctx, targets)
	})
}

func (s *Service) ArchiveMany(ctx context.Context, uids []uint32) error {
	return s.removeMany(ctx, uids, func(targets []uint32) error {
		return s.source.ArchiveMany(ctx, targets)
	})
}

func (s *Service) MoveMany(ctx context.Context, uids []uint32, target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("target mailbox is empty")
	}
	s.mu.Lock()
	mailbox := s.mailbox
	s.mu.Unlock()
	if strings.EqualFold(target, mailbox) {
		return fmt.Errorf("target mailbox matches current folder")
	}
	return s.removeMany(ctx, uids, func(targets []uint32) error {
		return s.source.MoveMany(ctx, targets, target)
	})
}
