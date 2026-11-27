package imapclient

import (
	"strings"
	"testing"
)

func TestParseAttachments(t *testing.T) {
	raw := []byte("MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"mix\"\r\n" +
		"\r\n" +
		"--mix\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"Hello\r\n" +
		"--mix\r\n" +
		"Content-Type: application/pdf; name=\"report.pdf\"\r\n" +
		"Content-Disposition: attachment; filename=\"report.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		"cGRm\r\n" +
		"--mix--\r\n")
	attachments, err := ParseAttachments(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(attachments))
	}
	got := attachments[0]
	if got.Filename != "report.pdf" {
		t.Fatalf("filename = %q", got.Filename)
	}
	if got.ContentType != "application/pdf" {
		t.Fatalf("content type = %q", got.ContentType)
	}
	if string(got.Data) != "pdf" {
		t.Fatalf("data = %q", string(got.Data))
	}
	if got.ID != "2" {
		t.Fatalf("part id = %q", got.ID)
	}
	text, markup, err := Render(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Hello") {
		t.Fatalf("text = %q", text)
	}
	if strings.Contains(markup, "pdf") || strings.Contains(text, "pdf") {
		t.Fatalf("attachment leaked into body: text=%q markup=%q", text, markup)
	}
}

func TestParseAttachmentsSkipsInlineCIDImage(t *testing.T) {
	raw := []byte("MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/related; boundary=\"rel\"\r\n" +
		"\r\n" +
		"--rel\r\n" +
		"Content-Type: text/html\r\n" +
		"\r\n" +
		"<html><body><img src=\"cid:logo\"></body></html>\r\n" +
		"--rel\r\n" +
		"Content-Type: image/png\r\n" +
		"Content-ID: <logo>\r\n" +
		"Content-Disposition: inline\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		"aGk=\r\n" +
		"--rel--\r\n")
	attachments, err := ParseAttachments(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(attachments) != 0 {
		t.Fatalf("attachments = %d, want 0", len(attachments))
	}
}

func TestRenderSkipsTextAttachment(t *testing.T) {
	raw := []byte("MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"mix\"\r\n" +
		"\r\n" +
		"--mix\r\n" +
		"Content-Type: text/plain\r\n" +
		"\r\n" +
		"Body text\r\n" +
		"--mix\r\n" +
		"Content-Type: text/plain; name=\"notes.txt\"\r\n" +
		"Content-Disposition: attachment; filename=\"notes.txt\"\r\n" +
		"\r\n" +
		"SECRET ATTACHMENT\r\n" +
		"--mix--\r\n")
	text, _, err := Render(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Body text") {
		t.Fatalf("text = %q", text)
	}
	if strings.Contains(text, "SECRET ATTACHMENT") {
		t.Fatalf("attachment text leaked: %q", text)
	}
}
