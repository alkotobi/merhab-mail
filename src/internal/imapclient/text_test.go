package imapclient

import (
	"strings"
	"testing"
)

func TestPlainTextTruncatedMultipart(t *testing.T) {
	raw := []byte("MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"b\"\r\n" +
		"\r\n" +
		"--b\r\n" +
		"Content-Type: text/plain; charset=\"utf-8\"\r\n" +
		"\r\n" +
		"طلب وثائق\r\n" +
		"--b\r\n" +
		"Content-Type: text/plain\r\n")

	got, err := PlainText(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "طلب وثائق") {
		t.Fatalf("unexpected text %q", got)
	}
}

func TestHTMLToText(t *testing.T) {
	raw := []byte(`<html><head><style>body { font-family: "Public Sans"; }</style></head>` +
		`<body><div>This e-mail delivers to:&nbsp;merhab@gmail.com</div>` +
		`<p>Description:&nbsp;We have received your approval</p>` +
		`<table><tr><td>25-Nov-2026 21:27</td><td>Please do not reply</td></tr></table>` +
		`IDEALTM<br>Please do not reply</body></html>`)

	got := htmlToText(raw)
	for _, want := range []string{
		"This e-mail delivers to: merhab@gmail.com",
		"Description: We have received your approval",
		"25-Nov-2026 21:27 | Please do not reply",
		"IDEALTM\nPlease do not reply",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"font-family", "&nbsp;", "IDEALTMPlease"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in:\n%s", unwanted, got)
		}
	}
}

func TestPlainTextLinksAndEntities(t *testing.T) {
	raw := []byte("Privilege Club (https://example.com/club?a=1&b=2)\n" +
		"[Offers](https://example.com/offers)\n" +
		"https://example.com/standalone\n" +
		"Hello\u200c\u200b&nbsp;world")

	got := normalizeText(raw)
	for _, want := range []string{"Privilege Club", "Offers", "Hello world"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"https://", "&nbsp;", "\u200b", "\u200c"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in:\n%s", unwanted, got)
		}
	}
}

func TestPlainTextQuotedPrintableUTF8(t *testing.T) {
	got := normalizeText([]byte("caf=C3=A9 &amp; more"))
	if got != "café & more" {
		t.Fatalf("unexpected text %q", got)
	}
}

func TestCleanSnippetStripsMIME(t *testing.T) {
	raw := []byte("--=_Part_123\r\nContent-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: 7bit\r\n\r\nYour monthly statement has arrived")
	got := cleanSnippet(raw, 200)
	if got != "Your monthly statement has arrived" {
		t.Fatalf("unexpected snippet %q", got)
	}
}

func TestCleanSnippetHTML(t *testing.T) {
	got := cleanSnippet([]byte(`<div>Hello&nbsp;world</div><p>Second&nbsp;line</p>`), 200)
	if got != "Hello world Second line" {
		t.Fatalf("unexpected snippet: %q", got)
	}
}
