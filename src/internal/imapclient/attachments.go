package imapclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-message"
)

const maxFetchAllBytes = 25 << 20

type Attachment struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Data        []byte `json:"-"`
}

func ParseAttachments(raw []byte) ([]Attachment, error) {
	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return nil, err
	}
	out := make([]Attachment, 0)
	walkErr := entity.Walk(func(path []int, part *message.Entity, partErr error) error {
		if partErr != nil || part == nil || part.MultipartReader() != nil {
			return nil
		}
		mediaType, params, _ := part.Header.ContentType()
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
		if !isAttachmentPart(part, mediaType, params) {
			return nil
		}
		data, readErr := io.ReadAll(io.LimitReader(part.Body, maxFetchAllBytes))
		if readErr != nil {
			return nil
		}
		id := partID(path)
		out = append(out, Attachment{
			ID:          id,
			Filename:    attachmentFilename(part, params, id),
			ContentType: mediaType,
			Size:        int64(len(data)),
			Data:        data,
		})
		return nil
	})
	if walkErr != nil && len(out) == 0 {
		return nil, walkErr
	}
	return out, nil
}

func (c *Client) BodyFull(ctx context.Context, uid uint32) ([]byte, error) {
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
				Partial: &imap.SectionPartial{Offset: 0, Size: maxFetchAllBytes + 1},
			},
		},
	})
	bufs, err := cmd.Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch full body: %w", err)
	}
	for _, buf := range bufs {
		for _, section := range buf.BodySection {
			if len(section.Bytes) > maxFetchAllBytes {
				return nil, fmt.Errorf("message %d exceeds %d bytes", uid, maxFetchAllBytes)
			}
			return section.Bytes, nil
		}
	}
	return nil, fmt.Errorf("message %d not found", uid)
}

func (c *Client) AttachmentInfo(ctx context.Context, uids []uint32) (map[uint32]bool, error) {
	out := make(map[uint32]bool, len(uids))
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
		values = append(values, imap.UID(uid))
	}
	set := imap.UIDSetNum(values...)
	bufs, err := c.client.Fetch(set, &imap.FetchOptions{
		UID:           true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
	}).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch attachment info: %w", err)
	}
	for _, buf := range bufs {
		out[uint32(buf.UID)] = bodyStructureHasAttachment(buf.BodyStructure)
	}
	return out, nil
}

func bodyStructureHasAttachment(body imap.BodyStructure) bool {
	if body == nil {
		return false
	}
	found := false
	body.Walk(func(_ []int, part imap.BodyStructure) bool {
		single, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		mediaType := strings.ToLower(single.Type + "/" + single.Subtype)
		disposition := single.Disposition()
		if disposition != nil && strings.EqualFold(disposition.Value, "attachment") {
			found = true
			return false
		}
		filename := single.Filename()
		if filename == "" {
			filename = single.Params["name"]
		}
		if filename != "" {
			if strings.HasPrefix(mediaType, "image/") && disposition != nil && strings.EqualFold(disposition.Value, "inline") {
				return true
			}
			found = true
			return false
		}
		if strings.HasPrefix(mediaType, "application/") || strings.HasPrefix(mediaType, "audio/") ||
			strings.HasPrefix(mediaType, "video/") || strings.HasPrefix(mediaType, "image/") {
			found = true
			return false
		}
		return true
	})
	return found
}

func isAttachmentPart(part *message.Entity, mediaType string, params map[string]string) bool {
	if strings.HasPrefix(mediaType, "multipart/") {
		return false
	}
	disposition, dispParams, _ := part.Header.ContentDisposition()
	if strings.EqualFold(disposition, "attachment") {
		return true
	}
	filename := dispParams["filename"]
	if filename == "" {
		filename = params["name"]
	}
	if filename != "" {
		if strings.HasPrefix(mediaType, "image/") && strings.EqualFold(disposition, "inline") && part.Header.Get("Content-Id") != "" {
			return false
		}
		return true
	}
	if mediaType == "text/plain" || mediaType == "text/html" {
		return false
	}
	if strings.EqualFold(disposition, "inline") && part.Header.Get("Content-Id") != "" {
		return false
	}
	return strings.HasPrefix(mediaType, "application/") || strings.HasPrefix(mediaType, "audio/") ||
		strings.HasPrefix(mediaType, "video/") || strings.HasPrefix(mediaType, "image/")
}

func attachmentFilename(part *message.Entity, params map[string]string, id string) string {
	_, dispParams, _ := part.Header.ContentDisposition()
	name := dispParams["filename"]
	if name == "" {
		name = params["name"]
	}
	if name == "" {
		name, _ = part.Header.Text("Content-Description")
	}
	name = strings.TrimSpace(strings.ReplaceAll(name, "\r", " "))
	name = strings.TrimSpace(strings.ReplaceAll(name, "\n", " "))
	if name == "" {
		name = "attachment-" + id
	}
	return name
}

func partID(path []int) string {
	if len(path) == 0 {
		return "1"
	}
	parts := make([]string, 0, len(path))
	for _, index := range path {
		parts = append(parts, strconv.Itoa(index+1))
	}
	return strings.Join(parts, ".")
}
