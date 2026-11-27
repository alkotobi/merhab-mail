package imapclient

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/quotedprintable"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message"
)

const maxBodyBytes = 1 << 20

var (
	htmlCommentRe  = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlStyleRe    = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style\s*>`)
	htmlScriptRe   = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>`)
	htmlHeadRe     = regexp.MustCompile(`(?is)<head\b[^>]*>.*?</head\s*>`)
	htmlBreakRe    = regexp.MustCompile(`(?i)<br\s*/?>`)
	htmlCellRe     = regexp.MustCompile(`(?i)</?t[dh]\b[^>]*>`)
	htmlBlockRe    = regexp.MustCompile(`(?i)</?(?:p|div|tr|table|h[1-6]|li|ul|ol|blockquote|section|article|header|footer|hr)\b[^>]*>`)
	htmlTagRe      = regexp.MustCompile(`(?s)<[^>]*>`)
	htmlPipeEdge   = regexp.MustCompile(`^\s*\|\s*|\s*\|\s*$`)
	htmlDoublePipe = regexp.MustCompile(`\|\s*\|`)
	markdownLinkRe = regexp.MustCompile(`\[([^\]]+)\]\((?:https?://|www\.)[^)]*\)`)
	urlInParensRe  = regexp.MustCompile(`\s*\(\s*(?:https?://|www\.)[^)]*\)`)
	urlOnlyRe      = regexp.MustCompile(`^(?:https?://|www\.)\S+$`)
	zeroWidthRe    = regexp.MustCompile(`[\x{200b}\x{200c}\x{200d}\x{2060}\x{feff}]`)
	qpEncodedByte  = regexp.MustCompile(`=[0-9A-Fa-f]{2}`)
	mimeBoundaryRe = regexp.MustCompile(`^(?:--|[\p{Pd}ー]{2,})[A-Za-z0-9'()+_,\-./:=?]+(?:--)?$`)
	mimeHeaderRe   = regexp.MustCompile(`(?i)^(?:MIME-Version|Content-[A-Za-z0-9-]+)\s*:`)
	junkLineRe     = regexp.MustCompile(`^[\p{P}\s]+$`)
)

func Clean(s string) string {
	return normalizeText([]byte(s))
}

func PlainText(raw []byte) (string, error) {
	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return normalizeText(raw), nil
	}
	var plain strings.Builder
	var html strings.Builder
	if err := collectText(entity, &plain, &html, 0); err != nil {
		if plain.Len() == 0 && html.Len() == 0 {
			return "", fmt.Errorf("parse message: %w", err)
		}
	}
	if plain.Len() > 0 {
		return normalizeText([]byte(plain.String())), nil
	}
	if html.Len() > 0 {
		return htmlToText([]byte(html.String())), nil
	}
	return "", nil
}

func collectText(entity *message.Entity, plain, html *strings.Builder, depth int) error {
	if depth > 8 {
		return nil
	}
	mediaType, _, _ := entity.Header.ContentType()
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if mr := entity.MultipartReader(); mr != nil {
		for {
			part, err := mr.NextPart()
			if err == nil {
				if err := collectText(part, plain, html, depth+1); err != nil {
					return err
				}
				continue
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(strings.ToLower(err.Error()), "eof") {
				return nil
			}
			return err
		}
	}
	var dst *strings.Builder
	switch mediaType {
	case "text/plain":
		dst = plain
	case "text/html":
		dst = html
	default:
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(entity.Body, maxBodyBytes))
	if err != nil && len(data) == 0 {
		return err
	}
	dst.Write(data)
	return nil
}

func cleanSnippet(raw []byte, max int) string {
	decoded := decodeQuoted(raw)
	s := normalizeText(decoded)
	if looksLikeHTML(string(decoded)) {
		s = htmlToText(decoded)
	}
	return truncate(strings.Join(strings.Fields(s), " "), max)
}

func normalizeText(raw []byte) string {
	s := string(decodeQuoted(raw))
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = html.UnescapeString(s)
	s = cleanInvisibles(s)
	s = stripMIME(s)
	s = stripTags(s)
	return joinLines(s)
}

func decodeQuoted(raw []byte) []byte {
	if !bytes.Contains(raw, []byte("=\r\n")) && !bytes.Contains(raw, []byte("=\n")) && !qpEncodedByte.Match(raw) {
		return raw
	}
	if b, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw))); err == nil {
		return b
	}
	return raw
}

func htmlToText(raw []byte) string {
	s := string(decodeQuoted(raw))
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = htmlCommentRe.ReplaceAllString(s, "")
	s = htmlStyleRe.ReplaceAllString(s, "")
	s = htmlScriptRe.ReplaceAllString(s, "")
	s = htmlHeadRe.ReplaceAllString(s, "")
	s = htmlBreakRe.ReplaceAllString(s, "\n")
	s = htmlCellRe.ReplaceAllString(s, " | ")
	s = htmlBlockRe.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = cleanInvisibles(s)
	s = stripMIME(s)
	return joinLines(s)
}

func stripMIME(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || mimeBoundaryRe.MatchString(trimmed) || mimeHeaderRe.MatchString(trimmed) || junkLineRe.MatchString(trimmed) {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func looksLikeHTML(s string) bool {
	lower := strings.ToLower(s)
	for _, tag := range []string{"<html", "<body", "<div", "<p", "<table", "<br", "<style", "<span"} {
		if strings.Contains(lower, tag) {
			return true
		}
	}
	return false
}

func joinLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = markdownLinkRe.ReplaceAllString(line, "$1")
		line = urlInParensRe.ReplaceAllString(line, "")
		line = strings.Join(strings.Fields(line), " ")
		line = htmlDoublePipe.ReplaceAllString(line, "|")
		line = htmlPipeEdge.ReplaceAllString(line, "")
		line = strings.TrimSpace(line)
		if line == "" || urlOnlyRe.MatchString(line) {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func cleanInvisibles(s string) string {
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return zeroWidthRe.ReplaceAllString(s, "")
}

func stripTags(s string) string {
	return htmlTagRe.ReplaceAllString(s, "")
}

func truncate(s string, max int) string {
	if max < 1 {
		max = 2048
	}
	if len(s) <= max {
		return s
	}
	cut := max
	for !utf8.ValidString(s[:cut]) && cut > 0 {
		cut--
	}
	return strings.TrimSpace(s[:cut]) + "…"
}
