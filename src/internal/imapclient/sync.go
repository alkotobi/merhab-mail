package imapclient

import (
	"context"
	"fmt"
	"sort"

	imap "github.com/emersion/go-imap/v2"
)

func (c *Client) SelectMailbox(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name = normalizeMailbox(name)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureConnectedLocked(ctx); err != nil {
		return err
	}
	if c.client.State() == imap.ConnStateSelected && c.params.Mailbox == name {
		return nil
	}
	opts := &imap.SelectOptions{ReadOnly: false, CondStore: c.client.Caps().Has(imap.CapCondStore)}
	selected, err := c.client.Select(name, opts).Wait()
	if err != nil && opts.CondStore {
		opts.CondStore = false
		selected, err = c.client.Select(name, opts).Wait()
	}
	if err != nil {
		return fmt.Errorf("select mailbox %q: %w", name, err)
	}
	c.params.Mailbox = name
	c.applySelectData(selected)
	return nil
}

func (c *Client) SyncStatus(ctx context.Context) (SyncStatus, error) {
	if err := ctx.Err(); err != nil {
		return SyncStatus{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureConnectedLocked(ctx); err != nil {
		return SyncStatus{}, err
	}
	condStore := c.client.Caps().Has(imap.CapCondStore)
	data, err := c.client.Status(c.params.Mailbox, &imap.StatusOptions{
		NumMessages:   true,
		UIDNext:       true,
		UIDValidity:   true,
		HighestModSeq: condStore,
	}).Wait()
	if err != nil {
		if !condStore {
			return SyncStatus{}, fmt.Errorf("imap status: %w", err)
		}
		condStore = false
		data, err = c.client.Status(c.params.Mailbox, &imap.StatusOptions{
			NumMessages: true,
			UIDNext:     true,
			UIDValidity: true,
		}).Wait()
		if err != nil {
			return SyncStatus{}, fmt.Errorf("imap status: %w", err)
		}
	}
	status := SyncStatus{
		UIDNext:     uint32(data.UIDNext),
		UIDValidity: data.UIDValidity,
		CondStore:   condStore,
	}
	if data.UIDValidity == 0 {
		status.UIDValidity = c.uidValidity
	}
	if data.NumMessages != nil {
		status.NumMessages = *data.NumMessages
	}
	if condStore {
		status.HighestModSeq = data.HighestModSeq
	}
	if status.UIDValidity != 0 {
		c.uidValidity = status.UIDValidity
	}
	c.uidNext = status.UIDNext
	c.highestModSeq = status.HighestModSeq
	c.numMessages = status.NumMessages
	c.condStore = condStore
	return status, nil
}

func (c *Client) HeadersSince(ctx context.Context, uid uint32) ([]Header, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return nil, err
	}
	var set imap.UIDSet
	if uid == 0 {
		set.AddRange(1, 0)
	} else {
		set.AddRange(imap.UID(uid), 0)
	}
	headers, err := c.fetchHeadersSet(ctx, set)
	if err != nil {
		return nil, err
	}
	sortHeadersAsc(headers)
	return headers, nil
}

func (c *Client) FlagsChangedSince(ctx context.Context, modseq uint64) (map[uint32][]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[uint32][]string)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return nil, err
	}
	if modseq == 0 {
		return out, nil
	}
	var set imap.UIDSet
	set.AddRange(1, 0)
	bufs, err := c.client.Fetch(set, &imap.FetchOptions{
		UID:          true,
		Flags:        true,
		ModSeq:       true,
		ChangedSince: modseq,
	}).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch changed flags: %w", err)
	}
	for _, buf := range bufs {
		flags := make([]string, 0, len(buf.Flags))
		for _, flag := range buf.Flags {
			flags = append(flags, string(flag))
		}
		out[uint32(buf.UID)] = flags
	}
	return out, nil
}

func (c *Client) Bodies(ctx context.Context, uids []uint32) (map[uint32][]byte, error) {
	out := make(map[uint32][]byte, len(uids))
	if len(uids) == 0 {
		return out, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return nil, err
	}
	values := make([]imap.UID, 0, len(uids))
	for _, uid := range uids {
		if uid > 0 {
			values = append(values, imap.UID(uid))
		}
	}
	if len(values) == 0 {
		return out, nil
	}
	bufs, err := c.client.Fetch(imap.UIDSetNum(values...), &imap.FetchOptions{
		UID: true,
		BodySection: []*imap.FetchItemBodySection{
			{
				Peek:    true,
				Partial: &imap.SectionPartial{Offset: 0, Size: maxFetchAllBytes + 1},
			},
		},
	}).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch bodies: %w", err)
	}
	for _, buf := range bufs {
		for _, section := range buf.BodySection {
			if len(section.Bytes) > maxFetchAllBytes {
				break
			}
			out[uint32(buf.UID)] = append([]byte(nil), section.Bytes...)
			break
		}
	}
	return out, nil
}

func normalizeMailbox(name string) string {
	if name == "" {
		return "INBOX"
	}
	return name
}

func sortHeadersAsc(headers []Header) {
	sort.Slice(headers, func(i, j int) bool { return headers[i].UID < headers[j].UID })
}
