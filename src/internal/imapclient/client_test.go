package imapclient

import (
	"reflect"
	"testing"

	imap "github.com/emersion/go-imap/v2"
)

func TestSelectPreviewPart(t *testing.T) {
	bs := &imap.BodyStructureMultiPart{
		Subtype: "alternative",
		Children: []imap.BodyStructure{
			&imap.BodyStructureSinglePart{Type: "text", Subtype: "html", Params: map[string]string{"charset": "utf-8"}},
			&imap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Params: map[string]string{"charset": "iso-8859-1"}},
		},
	}
	got := selectPreviewPart(bs)
	if !reflect.DeepEqual(got.path, []int{2}) {
		t.Fatalf("path = %v", got.path)
	}
	if got.charset != "iso-8859-1" {
		t.Fatalf("charset = %q", got.charset)
	}
}

func TestDecodeCharset(t *testing.T) {
	got := string(decodeCharset([]byte("caf\xe9"), "iso-8859-1"))
	if got != "café" {
		t.Fatalf("decoded = %q", got)
	}
}
