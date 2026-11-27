package imapclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
)

type Params struct {
	Address  string
	User     string
	Password string
	Mailbox  string
	Security string
}

type Client struct {
	mu             sync.Mutex
	client         *imapclient.Client
	params         Params
	uidValidity    uint32
	archiveMailbox string
	junkMailbox    string
	sentMailbox    string
	closed         bool
}

func Dial(ctx context.Context, p Params) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.Address == "" || p.User == "" || p.Password == "" {
		return nil, fmt.Errorf("imap address, user and password are required")
	}
	if p.Mailbox == "" {
		p.Mailbox = "INBOX"
	}
	if p.Security == "" {
		p.Security = "tls"
	}
	opts := &imapclient.Options{
		Dialer:      &netDialer,
		WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader},
	}
	var c *imapclient.Client
	var err error
	if p.Security == "starttls" {
		c, err = imapclient.DialStartTLS(p.Address, opts)
	} else {
		c, err = imapclient.DialTLS(p.Address, opts)
	}
	if err != nil {
		return nil, fmt.Errorf("connect imap: %w", err)
	}
	if err := c.WaitGreeting(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("imap greeting: %w", err)
	}
	if err := c.Login(p.User, p.Password).Wait(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("imap login failed")
	}
	selected, err := c.Select(p.Mailbox, &imap.SelectOptions{ReadOnly: false}).Wait()
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("select mailbox %q: %w", p.Mailbox, err)
	}
	uidValidity := selected.UIDValidity
	if uidValidity == 0 {
		uidValidity = 1
	}
	return &Client{client: c, params: p, uidValidity: uidValidity}, nil
}

var netDialer = net.Dialer{Timeout: 30 * time.Second}

func (c *Client) Mailbox() string {
	return c.params.Mailbox
}

func (c *Client) Mailboxes(ctx context.Context) ([]Mailbox, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureConnectedLocked(ctx); err != nil {
		return nil, err
	}
	return c.listMailboxes(ctx)
}

func (c *Client) CreateMailbox(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("mailbox name is empty")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureConnectedLocked(ctx); err != nil {
		return err
	}
	if err := c.client.Create(name, nil).Wait(); err != nil {
		return fmt.Errorf("imap create mailbox %q: %w", name, err)
	}
	return nil
}

func (c *Client) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ensureConnectedLocked(ctx)
}

func (c *Client) Alive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed && c.client != nil && c.client.State() != imap.ConnStateLogout
}

func (c *Client) listMailboxes(ctx context.Context) ([]Mailbox, error) {
	if err := c.ensureConnectedLocked(ctx); err != nil {
		return nil, err
	}
	items, err := c.client.List("", "*", nil).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap list mailboxes: %w", err)
	}
	boxes := make([]Mailbox, 0, len(items))
	for _, item := range items {
		if item.Mailbox == "" {
			continue
		}
		attrs := make([]string, 0, len(item.Attrs))
		for _, attr := range item.Attrs {
			attrs = append(attrs, string(attr))
		}
		boxes = append(boxes, Mailbox{
			Name:       item.Mailbox,
			Delimiter:  string(item.Delim),
			Attributes: attrs,
		})
	}
	sort.Slice(boxes, func(i, j int) bool {
		return boxes[i].Name < boxes[j].Name
	})
	return boxes, nil
}

func (c *Client) UIDValidity(ctx context.Context) (uint32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return c.uidValidity, nil
}

func (c *Client) UIDs(ctx context.Context) ([]uint32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return nil, err
	}
	data, err := c.client.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("imap search: %w", err)
	}
	uidSet := data.AllUIDs()
	sort.Slice(uidSet, func(i, j int) bool { return uidSet[i] > uidSet[j] })
	uids := make([]uint32, 0, len(uidSet))
	for _, uid := range uidSet {
		uids = append(uids, uint32(uid))
	}
	return uids, nil
}

func (c *Client) List(ctx context.Context, limit int) ([]Header, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 {
		limit = 100
	}
	uids, err := c.UIDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(uids) > limit {
		uids = uids[:limit]
	}
	return c.Headers(ctx, uids)
}

func (c *Client) Headers(ctx context.Context, uids []uint32) ([]Header, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(uids) == 0 {
		return []Header{}, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return nil, err
	}
	return c.fetchHeaders(ctx, toIMAPUIDs(uids))
}

func (c *Client) Flags(ctx context.Context, uids []uint32) (map[uint32][]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[uint32][]string, len(uids))
	if len(uids) == 0 {
		return out, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return nil, err
	}
	bufs, err := c.client.Fetch(imap.UIDSetNum(toIMAPUIDs(uids)...), &imap.FetchOptions{
		UID:   true,
		Flags: true,
	}).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch flags: %w", err)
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

func toIMAPUIDs(uids []uint32) []imap.UID {
	out := make([]imap.UID, 0, len(uids))
	for _, uid := range uids {
		out = append(out, imap.UID(uid))
	}
	return out
}

func (c *Client) fetchHeaders(ctx context.Context, uids []imap.UID) ([]Header, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	set := imap.UIDSetNum(uids...)
	cmd := c.client.Fetch(set, &imap.FetchOptions{
		UID:          true,
		Flags:        true,
		Envelope:     true,
		InternalDate: true,
	})
	bufs, err := cmd.Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch headers: %w", err)
	}
	out := make([]Header, 0, len(bufs))
	for _, buf := range bufs {
		h := Header{UID: uint32(buf.UID), SeqNum: buf.SeqNum}
		for _, f := range buf.Flags {
			h.Flags = append(h.Flags, string(f))
			if f == imap.FlagSeen {
				h.Seen = true
			}
		}
		if buf.Envelope != nil {
			h.Subject = buf.Envelope.Subject
			h.Date = buf.Envelope.Date
			if len(buf.Envelope.From) > 0 {
				h.From = buf.Envelope.From[0].Addr()
				h.FromName = buf.Envelope.From[0].Name
			}
			var to []string
			for _, a := range buf.Envelope.To {
				if v := a.Addr(); v != "" {
					to = append(to, v)
				}
				if len(to) == 3 {
					break
				}
			}
			for i, v := range to {
				if i > 0 {
					h.To += ", "
				}
				h.To += v
			}
		}
		if h.Date.IsZero() {
			h.Date = buf.InternalDate
		}
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID > out[j].UID })
	return out, nil
}

func (c *Client) Preview(ctx context.Context, uid uint32, size int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if size < 1 {
		size = 2048
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return "", err
	}
	set := imap.UIDSetNum(imap.UID(uid))
	structure, err := c.fetchPreviewStructure(ctx, set)
	if err != nil {
		return "", err
	}
	selection := selectPreviewPart(structure)
	if selection.path == nil {
		return "", nil
	}
	bufs, err := c.client.Fetch(set, &imap.FetchOptions{
		UID: true,
		BodySection: []*imap.FetchItemBodySection{
			{
				Part:    selection.path,
				Peek:    true,
				Partial: &imap.SectionPartial{Offset: 0, Size: int64(size)},
			},
		},
	}).Collect()
	if err != nil {
		return "", fmt.Errorf("imap fetch preview: %w", err)
	}
	for _, buf := range bufs {
		for _, section := range buf.BodySection {
			body := decodeCharset(section.Bytes, selection.charset)
			return cleanSnippet(body, size), nil
		}
	}
	return "", nil
}

func (c *Client) fetchPreviewStructure(ctx context.Context, set imap.NumSet) (imap.BodyStructure, error) {
	bufs, err := c.client.Fetch(set, &imap.FetchOptions{
		UID:           true,
		BodyStructure: &imap.FetchItemBodyStructure{},
	}).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch body structure: %w", err)
	}
	for _, buf := range bufs {
		if buf.BodyStructure != nil {
			return buf.BodyStructure, nil
		}
	}
	return nil, nil
}

type previewSelection struct {
	path      []int
	charset   string
	mediaType string
}

func selectPreviewPart(bs imap.BodyStructure) previewSelection {
	var plain, html previewSelection
	if bs == nil {
		return previewSelection{}
	}
	bs.Walk(func(path []int, part imap.BodyStructure) bool {
		single, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		mediaType := strings.ToLower(single.Type + "/" + single.Subtype)
		if mediaType != "text/plain" && mediaType != "text/html" {
			return true
		}
		if d := single.Disposition(); d != nil && strings.EqualFold(d.Value, "attachment") {
			return true
		}
		selection := previewSelection{
			path:      append([]int(nil), path...),
			charset:   single.Params["charset"],
			mediaType: mediaType,
		}
		if mediaType == "text/plain" && plain.path == nil {
			plain = selection
		}
		if mediaType == "text/html" && html.path == nil {
			html = selection
		}
		return true
	})
	if plain.path != nil {
		return plain
	}
	return html
}

func decodeCharset(raw []byte, charsetName string) []byte {
	charsetName = strings.TrimSpace(charsetName)
	if charsetName == "" || strings.EqualFold(charsetName, "utf-8") || strings.EqualFold(charsetName, "utf8") {
		return raw
	}
	r, err := charset.Reader(charsetName, bytes.NewReader(raw))
	if err != nil {
		return raw
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return raw
	}
	return out
}

func (c *Client) Body(ctx context.Context, uid uint32) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return nil, err
	}
	set := imap.UIDSetNum(imap.UID(uid))
	cmd := c.client.Fetch(set, &imap.FetchOptions{
		UID: true,
		BodySection: []*imap.FetchItemBodySection{
			{
				Peek:    true,
				Partial: &imap.SectionPartial{Offset: 0, Size: maxBodyBytes},
			},
		},
	})
	bufs, err := cmd.Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch body: %w", err)
	}
	for _, buf := range bufs {
		for _, section := range buf.BodySection {
			return section.Bytes, nil
		}
	}
	return nil, fmt.Errorf("message %d not found", uid)
}

func (c *Client) MarkSeen(ctx context.Context, uid uint32) error {
	return c.storeSeen(ctx, uid, imap.StoreFlagsAdd, "mark seen")
}

func (c *Client) MarkUnseen(ctx context.Context, uid uint32) error {
	return c.storeSeen(ctx, uid, imap.StoreFlagsDel, "mark unseen")
}

func (c *Client) storeSeen(ctx context.Context, uid uint32, op imap.StoreFlagsOp, action string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	_, err := c.client.Store(imap.UIDSetNum(imap.UID(uid)), &imap.StoreFlags{
		Op:     op,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagSeen},
	}, nil).Collect()
	if err != nil {
		return fmt.Errorf("imap %s: %w", action, err)
	}
	return nil
}

func (c *Client) Archive(ctx context.Context, uid uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	mailbox, err := c.archiveMailboxName(ctx)
	if err != nil {
		return err
	}
	if strings.EqualFold(mailbox, c.params.Mailbox) {
		return fmt.Errorf("archive mailbox matches current mailbox")
	}
	if _, err := c.client.Move(imap.UIDSetNum(imap.UID(uid)), mailbox).Wait(); err != nil {
		return fmt.Errorf("imap archive: %w", err)
	}
	return nil
}

func (c *Client) MoveToJunk(ctx context.Context, uid uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	mailbox, err := c.junkMailboxName(ctx)
	if err != nil {
		return err
	}
	if strings.EqualFold(mailbox, c.params.Mailbox) {
		return nil
	}
	if _, err := c.client.Move(imap.UIDSetNum(imap.UID(uid)), mailbox).Wait(); err != nil {
		return fmt.Errorf("imap move to junk: %w", err)
	}
	return nil
}

func (c *Client) Move(ctx context.Context, uid uint32, mailbox string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mailbox = strings.TrimSpace(mailbox)
	if mailbox == "" {
		return fmt.Errorf("target mailbox is empty")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	if strings.EqualFold(mailbox, c.params.Mailbox) {
		return fmt.Errorf("target mailbox matches current mailbox")
	}
	if _, err := c.client.Move(imap.UIDSetNum(imap.UID(uid)), mailbox).Wait(); err != nil {
		return fmt.Errorf("imap move: %w", err)
	}
	return nil
}

func uidNumbers(uids []uint32) []imap.UID {
	values := make([]imap.UID, 0, len(uids))
	for _, uid := range uids {
		if uid > 0 {
			values = append(values, imap.UID(uid))
		}
	}
	return values
}

func (c *Client) SetRead(ctx context.Context, uids []uint32, read bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	values := uidNumbers(uids)
	if len(values) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	op := imap.StoreFlagsAdd
	action := "mark read"
	if !read {
		op = imap.StoreFlagsDel
		action = "mark unread"
	}
	if _, err := c.client.Store(imap.UIDSetNum(values...), &imap.StoreFlags{
		Op:     op,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagSeen},
	}, nil).Collect(); err != nil {
		return fmt.Errorf("imap %s: %w", action, err)
	}
	return nil
}

func (c *Client) ArchiveMany(ctx context.Context, uids []uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	values := uidNumbers(uids)
	if len(values) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	mailbox, err := c.archiveMailboxName(ctx)
	if err != nil {
		return err
	}
	if strings.EqualFold(mailbox, c.params.Mailbox) {
		return fmt.Errorf("archive mailbox matches current mailbox")
	}
	if _, err := c.client.Move(imap.UIDSetNum(values...), mailbox).Wait(); err != nil {
		return fmt.Errorf("imap archive: %w", err)
	}
	return nil
}

func (c *Client) MoveMany(ctx context.Context, uids []uint32, mailbox string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mailbox = strings.TrimSpace(mailbox)
	if mailbox == "" {
		return fmt.Errorf("target mailbox is empty")
	}
	values := uidNumbers(uids)
	if len(values) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	if strings.EqualFold(mailbox, c.params.Mailbox) {
		return fmt.Errorf("target mailbox matches current mailbox")
	}
	if _, err := c.client.Move(imap.UIDSetNum(values...), mailbox).Wait(); err != nil {
		return fmt.Errorf("imap move: %w", err)
	}
	return nil
}

func (c *Client) DeleteMany(ctx context.Context, uids []uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	values := uidNumbers(uids)
	if len(values) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	set := imap.UIDSetNum(values...)
	if _, err := c.client.Store(set, &imap.StoreFlags{
		Op:     imap.StoreFlagsAdd,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagDeleted},
	}, nil).Collect(); err != nil {
		return fmt.Errorf("imap mark deleted: %w", err)
	}
	var expunge *imapclient.ExpungeCommand
	if c.client.Caps().Has(imap.CapUIDPlus) || c.client.Caps().Has(imap.CapIMAP4rev2) {
		expunge = c.client.UIDExpunge(set)
	} else {
		expunge = c.client.Expunge()
	}
	if _, err := expunge.Collect(); err != nil {
		return fmt.Errorf("imap expunge: %w", err)
	}
	return nil
}

func (c *Client) junkMailboxName(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.junkMailbox != "" {
		return c.junkMailbox, nil
	}
	items, err := c.listMailboxes(ctx)
	if err != nil {
		return "", err
	}
	byName := make(map[string]string, len(items))
	for _, item := range items {
		byName[strings.ToLower(item.Name)] = item.Name
		for _, attr := range item.Attributes {
			if attr == string(imap.MailboxAttrJunk) {
				c.junkMailbox = item.Name
				return item.Name, nil
			}
		}
	}
	for _, name := range []string{"Junk", "Spam", "[Gmail]/Spam", "INBOX.Junk"} {
		if mailbox, ok := byName[strings.ToLower(name)]; ok {
			c.junkMailbox = mailbox
			return mailbox, nil
		}
	}
	if err := c.client.Create("Junk", nil).Wait(); err != nil {
		return "", fmt.Errorf("create junk mailbox: %w", err)
	}
	c.junkMailbox = "Junk"
	return "Junk", nil
}

func (c *Client) archiveMailboxName(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.archiveMailbox != "" {
		return c.archiveMailbox, nil
	}
	items, err := c.listMailboxes(ctx)
	if err != nil {
		return "", err
	}
	byName := make(map[string]string, len(items))
	for _, item := range items {
		byName[strings.ToLower(item.Name)] = item.Name
		for _, attr := range item.Attributes {
			if attr == string(imap.MailboxAttrArchive) {
				c.archiveMailbox = item.Name
				return item.Name, nil
			}
		}
	}
	for _, name := range []string{"Archive", "[Gmail]/All Mail", "All Mail", "Archived", "INBOX.Archive"} {
		if mailbox, ok := byName[strings.ToLower(name)]; ok {
			c.archiveMailbox = mailbox
			return mailbox, nil
		}
	}
	if err := c.client.Create("Archive", nil).Wait(); err != nil {
		return "", fmt.Errorf("create archive mailbox: %w", err)
	}
	c.archiveMailbox = "Archive"
	return "Archive", nil
}

func (c *Client) AppendSent(ctx context.Context, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(raw) == 0 {
		return fmt.Errorf("sent message is empty")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	mailbox, err := c.sentMailboxName(ctx)
	if err != nil {
		return err
	}
	cmd := c.client.Append(mailbox, int64(len(raw)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}})
	if _, err := cmd.Write(raw); err != nil {
		_ = cmd.Close()
		return fmt.Errorf("append sent message: %w", err)
	}
	if err := cmd.Close(); err != nil {
		return fmt.Errorf("close sent append: %w", err)
	}
	if _, err := cmd.Wait(); err != nil {
		return fmt.Errorf("append sent message: %w", err)
	}
	return nil
}

func (c *Client) sentMailboxName(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.sentMailbox != "" {
		return c.sentMailbox, nil
	}
	items, err := c.listMailboxes(ctx)
	if err != nil {
		return "", err
	}
	byName := make(map[string]string, len(items))
	for _, item := range items {
		byName[strings.ToLower(item.Name)] = item.Name
		for _, attr := range item.Attributes {
			if attr == string(imap.MailboxAttrSent) {
				c.sentMailbox = item.Name
				return item.Name, nil
			}
		}
	}
	for _, name := range []string{"Sent", "INBOX.Sent", "[Gmail]/Sent Mail", "Sent Mail", "Sent Items"} {
		if mailbox, ok := byName[strings.ToLower(name)]; ok {
			c.sentMailbox = mailbox
			return mailbox, nil
		}
	}
	if err := c.client.Create("Sent", nil).Wait(); err != nil {
		return "", fmt.Errorf("create sent mailbox: %w", err)
	}
	c.sentMailbox = "Sent"
	return "Sent", nil
}

func (c *Client) Delete(ctx context.Context, uid uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureSelected(ctx); err != nil {
		return err
	}
	set := imap.UIDSetNum(imap.UID(uid))
	if _, err := c.client.Store(set, &imap.StoreFlags{
		Op:     imap.StoreFlagsAdd,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagDeleted},
	}, nil).Collect(); err != nil {
		return fmt.Errorf("imap mark deleted: %w", err)
	}
	var expunge *imapclient.ExpungeCommand
	if c.client.Caps().Has(imap.CapUIDPlus) || c.client.Caps().Has(imap.CapIMAP4rev2) {
		expunge = c.client.UIDExpunge(set)
	} else {
		expunge = c.client.Expunge()
	}
	if _, err := expunge.Collect(); err != nil {
		return fmt.Errorf("imap expunge: %w", err)
	}
	return nil
}

func (c *Client) ensureConnectedLocked(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.closed {
		return fmt.Errorf("imap client is closed")
	}
	if c.client == nil || c.client.State() == imap.ConnStateLogout {
		return c.reconnectLocked(ctx)
	}
	if err := c.client.Noop().Wait(); err != nil {
		return c.reconnectLocked(ctx)
	}
	return nil
}

func (c *Client) reconnectLocked(ctx context.Context) error {
	if c.client != nil {
		_ = c.client.Logout().Wait()
		_ = c.client.Close()
		c.client = nil
	}
	fresh, err := Dial(ctx, c.params)
	if err != nil {
		return fmt.Errorf("reconnect imap: %w", err)
	}
	c.client = fresh.client
	c.uidValidity = fresh.uidValidity
	fresh.client = nil
	fresh.closed = true
	return nil
}

func (c *Client) ensureSelected(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.ensureConnectedLocked(ctx); err != nil {
		return err
	}
	if c.client.State() == imap.ConnStateSelected {
		return nil
	}
	if _, err := c.client.Select(c.params.Mailbox, &imap.SelectOptions{ReadOnly: false}).Wait(); err != nil {
		return fmt.Errorf("select mailbox: %w", err)
	}
	return nil
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	if c.client == nil {
		return nil
	}
	_ = c.client.Logout().Wait()
	if err := c.client.Close(); err != nil {
		return fmt.Errorf("close imap: %w", err)
	}
	return nil
}
