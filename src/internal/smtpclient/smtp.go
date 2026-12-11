package smtpclient

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"path/filepath"
	"strings"
	"time"

	"merhabmail/internal/debug"
)

type Config struct {
	Address     string
	Host        string
	Identity    string
	Password    string
	Security    string
	AuthType    string
	AccessToken string
	TokenSource func(context.Context) (string, error)
}

type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

type Message struct {
	From        string
	To          []string
	Cc          []string
	Subject     string
	Body        string
	InReplyTo   string
	References  string
	Raw         []byte
	Resend      bool
	Attachments []Attachment
}

func Send(ctx context.Context, cfg Config, msg Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.Address) == "" {
		return fmt.Errorf("smtp address is empty")
	}
	if strings.TrimSpace(cfg.Identity) == "" {
		return fmt.Errorf("smtp identity is empty")
	}
	if strings.TrimSpace(msg.From) == "" {
		msg.From = cfg.Identity
	}
	if len(msg.To) == 0 && len(msg.Cc) == 0 {
		return fmt.Errorf("no recipients")
	}
	host := cfg.Host
	if host == "" {
		host, _, _ = net.SplitHostPort(cfg.Address)
	}
	debug.Info("smtp", "send start addr=%s host=%s security=%s auth=%s from=%s to=%d cc=%d attachments=%d resend=%t", cfg.Address, host, cfg.Security, strings.ToLower(strings.TrimSpace(cfg.AuthType)), addressOf(msg.From), len(msg.To), len(msg.Cc), len(msg.Attachments), msg.Resend)
	conn, err := dial(ctx, cfg.Address, host, cfg.Security)
	if err != nil {
		debug.Error("smtp", "dial failed addr=%s err=%v", cfg.Address, err)
		return err
	}
	defer conn.Close()
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("smtp client: %w", err)
	}
	defer client.Close()
	if !strings.EqualFold(cfg.Security, "tls") {
		ok, _ := client.Extension("STARTTLS")
		if ok {
			debug.Debug("smtp", "starttls enabled host=%s", host)
			if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}
	auth, err := authFor(ctx, cfg, host)
	if err != nil {
		return err
	}
	if err := client.Auth(auth); err != nil {
		debug.Error("smtp", "auth failed host=%s err=%v", host, err)
		return fmt.Errorf("smtp auth: %w", err)
	}
	if err := client.Mail(msg.From); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	rcpts := recipients(msg.To, msg.Cc)
	for _, rcpt := range rcpts {
		if err := client.Rcpt(rcpt); err != nil {
			debug.Error("smtp", "rcpt failed rcpt=%s err=%v", rcpt, err)
			return fmt.Errorf("smtp recipient %s: %w", rcpt, err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	data, err := Build(msg)
	if err != nil {
		_ = w.Close()
		return err
	}
	if _, err := w.Write(data); err != nil {
		_ = w.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close data: %w", err)
	}
	_ = client.Quit()
	debug.Info("smtp", "send ok host=%s recipients=%d bytes=%d", host, len(rcpts), len(data))
	return nil
}

func authFor(ctx context.Context, cfg Config, host string) (smtp.Auth, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.AuthType)) {
	case "", "password":
		if strings.TrimSpace(cfg.Password) == "" {
			return nil, fmt.Errorf("smtp password is required")
		}
		return smtp.PlainAuth("", cfg.Identity, cfg.Password, host), nil
	case "oauth2":
		token := cfg.AccessToken
		if cfg.TokenSource != nil {
			t, err := cfg.TokenSource(ctx)
			if err != nil {
				return nil, err
			}
			token = t
		}
		if strings.TrimSpace(token) == "" {
			return nil, fmt.Errorf("smtp oauth access token is required")
		}
		return XOAUTH2Auth(cfg.Identity, token), nil
	default:
		return nil, fmt.Errorf("unsupported smtp auth type %q", cfg.AuthType)
	}
}

func dial(ctx context.Context, address, host, security string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 20 * time.Second}
	if strings.EqualFold(security, "tls") {
		conn, err := tls.DialWithDialer(dialer, "tcp", address, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		if err != nil {
			return nil, fmt.Errorf("smtp tls dial: %w", err)
		}
		_ = conn.SetDeadline(sendDeadline(ctx))
		return conn, nil
	}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("smtp dial: %w", err)
	}
	_ = conn.SetDeadline(sendDeadline(ctx))
	return conn, nil
}

func sendDeadline(ctx context.Context) time.Time {
	deadline := time.Now().Add(60 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	return deadline
}

func recipients(to, cc []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(to)+len(cc))
	for _, list := range [][]string{to, cc} {
		for _, value := range list {
			addr := addressOf(value)
			if addr == "" || seen[addr] {
				continue
			}
			seen[addr] = true
			out = append(out, addr)
		}
	}
	return out
}

func addressOf(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if parsed, err := mail.ParseAddress(value); err == nil {
		return strings.ToLower(parsed.Address)
	}
	return strings.ToLower(value)
}

func Build(msg Message) ([]byte, error) {
	return buildMessage(msg)
}

func buildMessage(msg Message) ([]byte, error) {
	if msg.Resend && len(strings.TrimSpace(string(msg.Raw))) > 0 {
		return buildResent(msg), nil
	}
	var b strings.Builder
	b.WriteString("From: ")
	b.WriteString(headerAddress(msg.From))
	b.WriteString("\r\n")
	if len(msg.To) > 0 {
		b.WriteString("To: ")
		b.WriteString(headerAddresses(msg.To))
		b.WriteString("\r\n")
	}
	if len(msg.Cc) > 0 {
		b.WriteString("Cc: ")
		b.WriteString(headerAddresses(msg.Cc))
		b.WriteString("\r\n")
	}
	b.WriteString("Subject: ")
	b.WriteString(mime.QEncoding.Encode("utf-8", msg.Subject))
	b.WriteString("\r\n")
	b.WriteString("Date: ")
	b.WriteString(time.Now().Format(time.RFC1123Z))
	b.WriteString("\r\n")
	b.WriteString("Message-ID: ")
	b.WriteString(messageID(msg.From))
	b.WriteString("\r\n")
	if strings.TrimSpace(msg.InReplyTo) != "" {
		b.WriteString("In-Reply-To: ")
		b.WriteString(strings.TrimSpace(msg.InReplyTo))
		b.WriteString("\r\n")
	}
	if strings.TrimSpace(msg.References) != "" {
		b.WriteString("References: ")
		b.WriteString(strings.TrimSpace(msg.References))
		b.WriteString("\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	if len(msg.Attachments) == 0 {
		b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
		b.WriteString("Content-Transfer-Encoding: 8bit\r\n")
		b.WriteString("\r\n")
		b.WriteString(normalizeCRLF(msg.Body))
		return []byte(b.String()), nil
	}
	writer := multipart.NewWriter(&b)
	b.WriteString("Content-Type: multipart/mixed; boundary=")
	b.WriteString(fmt.Sprintf("%q", writer.Boundary()))
	b.WriteString("\r\n\r\n")
	bodyHeader := textproto.MIMEHeader{}
	bodyHeader.Set("Content-Type", "text/plain; charset=UTF-8")
	bodyHeader.Set("Content-Transfer-Encoding", "8bit")
	bodyWriter, err := writer.CreatePart(bodyHeader)
	if err != nil {
		return nil, err
	}
	if _, err := bodyWriter.Write([]byte(normalizeCRLF(msg.Body))); err != nil {
		return nil, err
	}
	for _, item := range msg.Attachments {
		contentType := strings.TrimSpace(item.ContentType)
		if contentType == "" {
			contentType = mime.TypeByExtension(filepath.Ext(item.Filename))
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		filename := strings.TrimSpace(item.Filename)
		if filename == "" {
			filename = "attachment"
		}
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", contentType)
		header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		header.Set("Content-Transfer-Encoding", "base64")
		part, err := writer.CreatePart(header)
		if err != nil {
			return nil, err
		}
		if err := writeBase64(part, item.Data); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

func writeBase64(dst io.Writer, data []byte) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	for len(encoded) > 0 {
		step := len(encoded)
		if step > 76 {
			step = 76
		}
		if _, err := io.WriteString(dst, encoded[:step]+"\r\n"); err != nil {
			return err
		}
		encoded = encoded[step:]
	}
	return nil
}

func buildResent(msg Message) []byte {
	raw := strings.ReplaceAll(string(msg.Raw), "\r\n", "\n")
	parts := strings.SplitN(raw, "\n\n", 2)
	header := strings.ReplaceAll(parts[0], "\n", "\r\n")
	body := ""
	if len(parts) == 2 {
		body = strings.ReplaceAll(parts[1], "\n", "\r\n")
	}
	var b strings.Builder
	b.WriteString(header)
	if !strings.HasSuffix(header, "\r\n") {
		b.WriteString("\r\n")
	}
	b.WriteString("Resent-From: ")
	b.WriteString(headerAddress(msg.From))
	b.WriteString("\r\n")
	if len(msg.To) > 0 {
		b.WriteString("Resent-To: ")
		b.WriteString(headerAddresses(msg.To))
		b.WriteString("\r\n")
	}
	if len(msg.Cc) > 0 {
		b.WriteString("Resent-Cc: ")
		b.WriteString(headerAddresses(msg.Cc))
		b.WriteString("\r\n")
	}
	b.WriteString("Resent-Date: ")
	b.WriteString(time.Now().Format(time.RFC1123Z))
	b.WriteString("\r\n")
	b.WriteString("Resent-Message-ID: ")
	b.WriteString(messageID(msg.From))
	b.WriteString("\r\n")
	b.WriteString("\r\n")
	b.WriteString(body)
	return []byte(b.String())
}

func headerAddress(value string) string {
	value = strings.TrimSpace(value)
	if parsed, err := mail.ParseAddress(value); err == nil {
		return parsed.String()
	}
	return mime.QEncoding.Encode("utf-8", value)
}

func headerAddresses(values []string) string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, headerAddress(value))
	}
	return strings.Join(out, ", ")
}

func normalizeCRLF(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\n", "\r\n")
}

func messageID(from string) string {
	domain := "localhost"
	if parsed, err := mail.ParseAddress(from); err == nil {
		if i := strings.LastIndex(parsed.Address, "@"); i >= 0 {
			domain = parsed.Address[i+1:]
		}
	}
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return "<" + hex.EncodeToString(buf) + "@" + domain + ">"
}
