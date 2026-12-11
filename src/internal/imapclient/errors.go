package imapclient

import (
	"errors"
	"strings"

	imap "github.com/emersion/go-imap/v2"
)

// IsConnectionLimit reports whether the server rejected an operation because
// the account has too many simultaneous IMAP connections.
func IsConnectionLimit(err error) bool {
	if err == nil {
		return false
	}
	var imapErr *imap.Error
	if errors.As(err, &imapErr) {
		switch imapErr.Code {
		case imap.ResponseCodeAuthenticationFailed, imap.ResponseCodeAuthorizationFailed,
			imap.ResponseCodeExpired, imap.ResponseCodeNoPerm:
			return false
		case imap.ResponseCodeLimit, imap.ResponseCodeTooMany:
			return true
		}
		if imapErr.Code == imap.ResponseCodeAlert && looksConnectionLimit(imapErr.Text) {
			return true
		}
	}
	return looksConnectionLimit(err.Error())
}

func looksConnectionLimit(text string) bool {
	text = strings.ToLower(text)
	for _, marker := range []string{
		"too many simultaneous connections", "too many connections",
		"maximum number of connections", "maximum number of simultaneous connections",
		"connection limit", "simultaneous connection limit", "connections exceeded",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}
