package imapclient

import (
	"bytes"
	"encoding/base64"
	"errors"
	htmllib "html"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/emersion/go-message"
	htmlparser "golang.org/x/net/html"
)

var (
	dataImageRe = regexp.MustCompile(`(?i)^data:image/(?:png|jpe?g|gif|webp|bmp);base64,[a-z0-9+/=]+$`)
)

func Render(raw []byte) (string, string, error) {
	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		text := normalizeText(raw)
		return text, renderPlainHTML(text), nil
	}
	var plain, rich strings.Builder
	images := make(map[string]string)
	if err := collectRender(entity, &plain, &rich, images, 0); err != nil {
		if plain.Len() == 0 && rich.Len() == 0 {
			text := normalizeText(raw)
			return text, renderPlainHTML(text), nil
		}
	}
	text := normalizeText([]byte(plain.String()))
	if text == "" && rich.Len() > 0 {
		text = htmlToText([]byte(rich.String()))
	}
	markup := sanitizeHTML(rich.String(), images)
	if markup == "" {
		if text == "" {
			text = normalizeText(raw)
		}
		markup = renderPlainHTML(text)
	}
	return text, markup, nil
}

func collectRender(entity *message.Entity, plain, rich *strings.Builder, images map[string]string, depth int) error {
	if depth > 8 {
		return nil
	}
	mediaType, params, _ := entity.Header.ContentType()
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if mr := entity.MultipartReader(); mr != nil {
		for {
			part, err := mr.NextPart()
			if err == nil {
				if err := collectRender(part, plain, rich, images, depth+1); err != nil {
					return err
				}
				continue
			}
			if isEOFErr(err) {
				return nil
			}
			return err
		}
	}
	if (mediaType == "text/plain" || mediaType == "text/html") && hasAttachmentDisposition(entity) {
		return nil
	}
	switch {
	case mediaType == "text/plain":
		data, err := readLimited(entity)
		if err != nil && len(data) == 0 {
			return err
		}
		plain.Write(data)
	case mediaType == "text/html":
		data, err := readLimited(entity)
		if err != nil && len(data) == 0 {
			return err
		}
		rich.Write(data)
	case strings.HasPrefix(mediaType, "image/"):
		data, err := readLimited(entity)
		if err != nil && len(data) == 0 {
			return err
		}
		addInlineImage(images, entity, mediaType, params, data)
	}
	return nil
}

func hasAttachmentDisposition(entity *message.Entity) bool {
	disposition, _, _ := entity.Header.ContentDisposition()
	return strings.EqualFold(disposition, "attachment")
}

func addInlineImage(images map[string]string, entity *message.Entity, mediaType string, params map[string]string, data []byte) {
	id := normalizeCID(entity.Header.Get("Content-Id"))
	disposition, dispParams, _ := entity.Header.ContentDisposition()
	name := params["name"]
	if dispName := dispParams["filename"]; dispName != "" {
		name = dispName
	}
	if id == "" && disposition != "inline" && name == "" {
		return
	}
	imageURL := "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data)
	if id != "" {
		images[id] = imageURL
	}
	if name := normalizeCID(name); name != "" {
		images[name] = imageURL
	}
}

func normalizeCID(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Trim(value, "<>")
	value = strings.TrimSpace(value)
	if len(value) >= 4 && strings.EqualFold(value[:4], "cid:") {
		value = value[4:]
	}
	return strings.ToLower(strings.Join(strings.Fields(value), ""))
}

func readLimited(entity *message.Entity) ([]byte, error) {
	return io.ReadAll(io.LimitReader(entity.Body, maxBodyBytes))
}

func PlainHTML(text string) string {
	return renderPlainHTML(Clean(text))
}

func renderPlainHTML(text string) string {
	return `<div class="plain-body">` + htmllib.EscapeString(text) + `</div>`
}

func sanitizeHTML(src string, images map[string]string) string {
	doc, err := htmlparser.Parse(strings.NewReader(src))
	if err != nil {
		return ""
	}
	body := findBody(doc)
	if body == nil {
		return ""
	}
	var buf bytes.Buffer
	for child := body.FirstChild; child != nil; {
		next := child.NextSibling
		if sanitizeNode(child, images) {
			_ = htmlparser.Render(&buf, child)
		} else {
			unwrapNode(body, child)
		}
		child = next
	}
	out := strings.TrimSpace(buf.String())
	if out == "" {
		return ""
	}
	return out
}

func findBody(n *htmlparser.Node) *htmlparser.Node {
	if n.Type == htmlparser.ElementNode && strings.EqualFold(n.Data, "body") {
		return n
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if found := findBody(child); found != nil {
			return found
		}
	}
	return nil
}

func sanitizeNode(n *htmlparser.Node, images map[string]string) bool {
	switch n.Type {
	case htmlparser.TextNode:
		return true
	case htmlparser.ElementNode:
	default:
		return false
	}
	tag := strings.ToLower(n.Data)
	switch tag {
	case "script", "style", "head", "meta", "link", "base", "iframe", "object", "embed", "form", "input", "button", "video", "audio", "source", "svg", "template":
		return false
	case "img":
		return sanitizeImage(n, images)
	case "a":
		return sanitizeLink(n)
	}
	if !allowedTag(tag) {
		sanitizeChildren(n, images)
		return false
	}
	attrs := make([]htmlparser.Attribute, 0, len(n.Attr))
	for _, attr := range n.Attr {
		if (tag == "td" || tag == "th") && (attr.Key == "colspan" || attr.Key == "rowspan") && isPositiveInt(attr.Val) {
			attrs = append(attrs, attr)
		}
	}
	n.Attr = attrs
	sanitizeChildren(n, images)
	return true
}

func sanitizeChildren(parent *htmlparser.Node, images map[string]string) {
	for child := parent.FirstChild; child != nil; {
		next := child.NextSibling
		if sanitizeNode(child, images) {
			child = next
			continue
		}
		unwrapNode(parent, child)
		child = next
	}
}

func unwrapNode(parent, n *htmlparser.Node) {
	for child := n.FirstChild; child != nil; {
		next := child.NextSibling
		n.RemoveChild(child)
		parent.InsertBefore(child, n)
		child = next
	}
	parent.RemoveChild(n)
}

func sanitizeImage(n *htmlparser.Node, images map[string]string) bool {
	var attrs []htmlparser.Attribute
	for _, attr := range n.Attr {
		switch strings.ToLower(attr.Key) {
		case "src":
			if resolved := resolveImage(attr.Val, images); resolved != "" {
				attrs = append(attrs, htmlparser.Attribute{Key: "src", Val: resolved})
			}
		case "alt":
			attrs = append(attrs, htmlparser.Attribute{Key: "alt", Val: truncate(attr.Val, 200)})
		case "width", "height":
			if isPositiveInt(attr.Val) {
				attrs = append(attrs, htmlparser.Attribute{Key: strings.ToLower(attr.Key), Val: attr.Val})
			}
		}
	}
	if len(attrs) == 0 || !hasAttr(attrs, "src") {
		return false
	}
	n.Attr = attrs
	return true
}

func resolveImage(src string, images map[string]string) string {
	src = strings.TrimSpace(src)
	if dataImageRe.MatchString(src) {
		return src
	}
	if len(src) < 4 || !strings.EqualFold(src[:4], "cid:") {
		return ""
	}
	return images[normalizeCID(src[4:])]
}

func sanitizeLink(n *htmlparser.Node) bool {
	href := ""
	for _, attr := range n.Attr {
		if strings.EqualFold(attr.Key, "href") && safeHref(attr.Val) {
			href = attr.Val
		}
	}
	sanitizeChildren(n, nil)
	if href == "" {
		return false
	}
	n.Attr = []htmlparser.Attribute{
		{Key: "href", Val: href},
		{Key: "rel", Val: "noopener noreferrer"},
	}
	return true
}

func safeHref(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "#") {
		return false
	}
	u, err := url.Parse(value)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return true
	default:
		return false
	}
}

func allowedTag(tag string) bool {
	switch tag {
	case "a", "abbr", "b", "blockquote", "br", "caption", "code", "col", "colgroup",
		"div", "em", "font", "h1", "h2", "h3", "h4", "h5", "h6", "hr", "i", "li",
		"ol", "p", "pre", "small", "span", "strong", "sub", "sup", "table", "tbody",
		"td", "tfoot", "th", "thead", "tr", "u", "ul":
		return true
	default:
		return false
	}
}

func hasAttr(attrs []htmlparser.Attribute, key string) bool {
	for _, attr := range attrs {
		if attr.Key == key {
			return true
		}
	}
	return false
}

func isPositiveInt(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isEOFErr(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(strings.ToLower(err.Error()), "eof")
}
