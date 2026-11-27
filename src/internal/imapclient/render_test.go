package imapclient

import (
	"strings"
	"testing"
)

func TestRenderInlineCIDImage(t *testing.T) {
	raw := []byte("MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/related; boundary=\"rel\"\r\n" +
		"\r\n" +
		"--rel\r\n" +
		"Content-Type: text/html; charset=\"utf-8\"\r\n" +
		"\r\n" +
		"<html><body><p>Hello</p><img src=\"cid:logo.png@x\"><img src=\"http://tracker.example/pixel.png\"><script>alert(1)</script></body></html>\r\n" +
		"--rel\r\n" +
		"Content-Type: image/png\r\n" +
		"Content-ID: <logo.png@x>\r\n" +
		"Content-Disposition: inline\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		"aGk=\r\n" +
		"--rel--\r\n")

	text, markup, err := Render(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Hello") {
		t.Fatalf("text = %q", text)
	}
	if !strings.Contains(markup, `data:image/png;base64,aGk=`) {
		t.Fatalf("markup = %q", markup)
	}
	for _, unwanted := range []string{"cid:", "tracker.example", "<script"} {
		if strings.Contains(markup, unwanted) {
			t.Fatalf("markup contains %q: %s", unwanted, markup)
		}
	}
}

func TestRenderPlainFallback(t *testing.T) {
	_, markup, err := Render([]byte("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=\"utf-8\"\r\n\r\nHello & goodbye"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(markup, `<div class="plain-body">Hello &amp; goodbye</div>`) {
		t.Fatalf("markup = %q", markup)
	}
}
