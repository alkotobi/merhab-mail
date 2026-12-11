package mail

import (
	"context"
	"errors"
	"fmt"
	"testing"

	imap "github.com/emersion/go-imap/v2"

	"merhabmail/internal/imapclient"
)

func gmailConnectionLimitError() error {
	return &imap.Error{
		Type: imap.StatusResponseTypeNo,
		Code: imap.ResponseCodeAlert,
		Text: "Too many simultaneous connections",
	}
}

func TestGmailConnectionLimitIsRetryable(t *testing.T) {
	err := gmailConnectionLimitError()
	if !isConnectionLimit(err) {
		t.Fatal("Gmail connection-limit ALERT was not detected")
	}
	if !isRetryable(err) {
		t.Fatal("Gmail connection-limit ALERT should be retryable")
	}
}

func TestWrappedPasswordLoginConnectionLimitIsRetryable(t *testing.T) {
	err := fmt.Errorf("%w: %w", imapclient.ErrAuth, gmailConnectionLimitError())
	if !errors.Is(err, imapclient.ErrAuth) {
		t.Fatal("wrapped password login error lost ErrAuth")
	}
	if !isConnectionLimit(err) {
		t.Fatal("wrapped password login error lost the connection-limit cause")
	}
	if !isRetryable(err) {
		t.Fatal("password-mode connection limit should be retryable")
	}
}

func TestPermanentAuthFailureIsNotRetryable(t *testing.T) {
	err := &imap.Error{
		Type: imap.StatusResponseTypeNo,
		Code: imap.ResponseCodeAuthenticationFailed,
		Text: "Invalid credentials",
	}
	if isRetryable(err) {
		t.Fatal("permanent authentication failure should not be retried")
	}
	if isConnectionLimit(err) {
		t.Fatal("permanent authentication failure was misclassified as a connection limit")
	}
}

func TestAuthFailureWithConnectionTextStaysPermanent(t *testing.T) {
	err := &imap.Error{
		Type: imap.StatusResponseTypeNo,
		Code: imap.ResponseCodeAuthenticationFailed,
		Text: "Too many simultaneous connections",
	}
	if isConnectionLimit(err) {
		t.Fatal("authentication failure was misclassified as a connection limit")
	}
	if isRetryable(err) {
		t.Fatal("authentication failure should not be retried")
	}
}

func TestConnectionLimitCooldownPreventsRepeatedDials(t *testing.T) {
	ctx := context.Background()
	m, _, account, factory := setupManager(t)

	m.mu.Lock()
	source := m.sources[account.ID]
	delete(m.sources, account.ID)
	m.mu.Unlock()
	if source != nil {
		_ = source.Close()
	}

	factory.mu.Lock()
	factory.fail["INBOX"] = gmailConnectionLimitError()
	before := factory.opened["INBOX"]
	factory.mu.Unlock()

	_, err := m.Refresh(ctx, FolderKey{AccountID: account.ID, Mailbox: "INBOX"})
	if !isConnectionLimit(err) {
		t.Fatalf("refresh error = %v, want connection-limit error", err)
	}
	if remaining := m.connectionLimitRemaining(account.ID); remaining <= 0 {
		t.Fatal("connection-limit cooldown was not recorded")
	}

	_, err = m.Refresh(ctx, FolderKey{AccountID: account.ID, Mailbox: "Archive"})
	if !errors.Is(err, errConnectionCooldown) {
		t.Fatalf("second refresh error = %v, want cooldown", err)
	}

	factory.mu.Lock()
	defer factory.mu.Unlock()
	if got := factory.opened["INBOX"]; got != before+1 {
		t.Fatalf("INBOX dials = %d, want %d", got, before+1)
	}
	if got := factory.opened["Archive"]; got != 0 {
		t.Fatalf("Archive dials = %d, want 0 during account cooldown", got)
	}
}

func TestConnectionLimitDoesNotImmediatelyRedial(t *testing.T) {
	ctx := context.Background()
	m, _, account, factory := setupManager(t)

	factory.mu.Lock()
	factory.fail["Archive"] = gmailConnectionLimitError()
	sourceCount := len(factory.sources)
	factory.mu.Unlock()

	_, err := m.Refresh(ctx, FolderKey{AccountID: account.ID, Mailbox: "Archive"})
	if !isConnectionLimit(err) {
		t.Fatalf("refresh error = %v, want connection-limit error", err)
	}
	if remaining := m.connectionLimitRemaining(account.ID); remaining <= 0 {
		t.Fatal("connection-limit cooldown was not recorded")
	}

	factory.mu.Lock()
	defer factory.mu.Unlock()
	if len(factory.sources) != sourceCount {
		t.Fatalf("sources = %d, want %d (live source should not be replaced)", len(factory.sources), sourceCount)
	}
}
