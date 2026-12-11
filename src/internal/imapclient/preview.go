package imapclient

import (
	"bytes"
	"io"
	"strings"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-message/charset"
)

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
