package smtpclient

import (
	"strings"
	"testing"
)

func TestBuildMessage(t *testing.T) {
	raw, err := buildMessage(Message{
		From:       "me@example.test",
		To:         []string{"one@example.test"},
		Cc:         []string{"two@example.test"},
		Subject:    "Merhaba dünya",
		Body:       "line one\nline two",
		InReplyTo:  "<abc@example.test>",
		References: "<abc@example.test>",
	})
	if err != nil {
		t.Fatal(err)
	}
	data := string(raw)
	for _, want := range []string{
		"To: <one@example.test>\r\n",
		"Cc: <two@example.test>\r\n",
		"Subject: =?utf-8?q?",
		"In-Reply-To: <abc@example.test>\r\n",
		"line one\r\nline two",
	} {
		if !strings.Contains(data, want) {
			t.Fatalf("message missing %q: %q", want, data)
		}
	}
}

func TestBuildMessageWithAttachment(t *testing.T) {
	raw, err := buildMessage(Message{
		From:    "me@example.test",
		To:      []string{"one@example.test"},
		Subject: "Report",
		Body:    "Please find attached.",
		Attachments: []Attachment{
			{Filename: "report.txt", ContentType: "text/plain", Data: []byte("hello attachment")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	data := string(raw)
	for _, want := range []string{
		"Content-Type: multipart/mixed; boundary=",
		"Content-Disposition: attachment; filename=report.txt",
		"Content-Transfer-Encoding: base64",
		"aGVsbG8gYXR0YWNobWVudA==",
	} {
		if !strings.Contains(data, want) {
			t.Fatalf("message missing %q: %q", want, data)
		}
	}
}

func TestBuildReplyUsesEditedBody(t *testing.T) {
	raw, err := buildMessage(Message{
		From:    "me@example.test",
		To:      []string{"friend@example.test"},
		Subject: "Re: Hello",
		Body:    "MY REPLY\n> original text",
		Raw:     []byte("From: friend@example.test\r\nSubject: Hello\r\n\r\nORIGINAL ONLY"),
		Resend:  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	data := string(raw)
	if !strings.Contains(data, "MY REPLY\r\n> original text") {
		t.Fatalf("edited body missing: %q", data)
	}
	if strings.Contains(data, "ORIGINAL ONLY") {
		t.Fatalf("raw original leaked into reply: %q", data)
	}
}

func TestBuildResent(t *testing.T) {
	raw := "From: sender@example.test\r\nTo: one@example.test\r\nSubject: Original\r\n\r\nbody"
	data := string(buildResent(Message{
		From:   "me@example.test",
		To:     []string{"one@example.test"},
		Raw:    []byte(raw),
		Resend: true,
	}))
	for _, want := range []string{
		"From: sender@example.test\r\n",
		"Resent-From: <me@example.test>\r\n",
		"Resent-To: <one@example.test>\r\n",
		"\r\nbody",
	} {
		if !strings.Contains(data, want) {
			t.Fatalf("resent message missing %q: %q", want, data)
		}
	}
}
