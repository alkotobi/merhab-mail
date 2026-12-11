package config

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	EnvConfigDir     = "MERHAB_MAIL_CONFIG_DIR"
	EnvDBPath        = "MERHAB_MAIL_DB_PATH"
	EnvCentralDBPath = "MERHAB_MAIL_CENTRAL_DB_PATH"
	EnvHost          = "MERHAB_MAIL_HOST"
	EnvPort          = "MERHAB_MAIL_PORT"
	EnvUser          = "MERHAB_MAIL_USER"
	EnvMailbox       = "MERHAB_MAIL_BOX"
	EnvSecurity      = "MERHAB_MAIL_SECURITY"
	EnvSMTPHost      = "MERHAB_MAIL_SMTP_HOST"
	EnvSMTPPort      = "MERHAB_MAIL_SMTP_PORT"
	EnvSMTPSecurity  = "MERHAB_MAIL_SMTP_SECURITY"
	EnvSMTPUser      = "MERHAB_MAIL_SMTP_USER"
	EnvLimit         = "MERHAB_MAIL_LIMIT"
	EnvPreviewBytes  = "MERHAB_MAIL_PREVIEW_BYTES"
	EnvPollSeconds   = "MERHAB_MAIL_POLL_SECONDS"
	EnvPassword      = "MERHAB_MAIL_PASSWORD"
	EnvOpenCodeBin   = "MERHAB_MAIL_OPENCODE_BIN"
	EnvAgentModel    = "MERHAB_MAIL_AGENT_MODEL"
	EnvAgentDir      = "MERHAB_MAIL_AGENT_DIR"
	DefaultHost      = "mail.merhab.com"
	DefaultUser      = "merhab@merhab.com"
	DefaultMailbox   = "INBOX"
	DefaultPort      = 993
	DefaultSMTPPort  = 587
	DefaultDBName    = "mail.db"
	DefaultCentralDB = "registry.db"
	DefaultLimit     = 100
	DefaultPreview   = 2048
	DefaultPoll      = 300
	FileMode         = 0o600
	DirMode          = 0o700
	MaxLimit         = 1000
	MaxPreviewBytes  = 1 << 20
	SecurityTLS      = "tls"
	SecurityStartTLS = "starttls"
)

type Config struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	Mailbox      string `json:"mailbox"`
	Security     string `json:"security"`
	SMTPHost     string `json:"smtp_host"`
	SMTPPort     int    `json:"smtp_port"`
	SMTPSecurity string `json:"smtp_security"`
	SMTPUser     string `json:"smtp_user"`
	Limit        int    `json:"limit"`
	PreviewBytes int    `json:"preview_bytes"`
	PollSeconds  int    `json:"poll_seconds"`
	OpenCodeBin  string `json:"opencode_bin,omitempty"`
	AgentModel   string `json:"agent_model,omitempty"`
	AgentDir     string `json:"agent_dir,omitempty"`
	Dir          string `json:"-"`
}

func Dir() (string, error) {
	if v := strings.TrimSpace(os.Getenv(EnvConfigDir)); v != "" {
		return filepath.Abs(v)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("user config dir: %w", err)
	}
	return filepath.Join(base, "merhab-mail"), nil
}

func Load() (*Config, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, DirMode); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}
	c := defaults(dir)
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, c); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	case os.IsNotExist(err):
		if err := writeDefault(path, c); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	c.Dir = dir
	applyEnv(c)
	normalizePoll(c)
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func defaults(dir string) *Config {
	return &Config{
		Host:         DefaultHost,
		Port:         DefaultPort,
		User:         DefaultUser,
		Mailbox:      DefaultMailbox,
		Security:     SecurityTLS,
		SMTPPort:     DefaultSMTPPort,
		SMTPSecurity: SecurityStartTLS,
		Limit:        DefaultLimit,
		PreviewBytes: DefaultPreview,
		PollSeconds:  DefaultPoll,
		OpenCodeBin:  "opencode",
		Dir:          dir,
	}
}

func writeDefault(path string, c *Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), FileMode); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func normalizePoll(c *Config) {
	if c.PollSeconds < DefaultPoll {
		c.PollSeconds = DefaultPoll
	}
}

func applyEnv(c *Config) {
	c.Host = envString(EnvHost, c.Host)
	c.User = envString(EnvUser, c.User)
	c.Mailbox = envString(EnvMailbox, c.Mailbox)
	c.Security = strings.ToLower(envString(EnvSecurity, c.Security))
	c.SMTPHost = envString(EnvSMTPHost, c.SMTPHost)
	c.SMTPPort = envInt(EnvSMTPPort, c.SMTPPort)
	c.SMTPSecurity = strings.ToLower(envString(EnvSMTPSecurity, c.SMTPSecurity))
	c.SMTPUser = envString(EnvSMTPUser, c.SMTPUser)
	c.Port = envInt(EnvPort, c.Port)
	c.Limit = envInt(EnvLimit, c.Limit)
	c.PreviewBytes = envInt(EnvPreviewBytes, c.PreviewBytes)
	c.PollSeconds = envInt(EnvPollSeconds, c.PollSeconds)
	c.OpenCodeBin = envString(EnvOpenCodeBin, c.OpenCodeBin)
	c.AgentModel = envString(EnvAgentModel, c.AgentModel)
	c.AgentDir = envString(EnvAgentDir, c.AgentDir)
	if strings.TrimSpace(c.OpenCodeBin) == "" {
		c.OpenCodeBin = "opencode"
	}
}

func envString(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func (c *Config) validate() error {
	if strings.TrimSpace(c.Host) == "" {
		return fmt.Errorf("mail host is empty")
	}
	if strings.TrimSpace(c.User) == "" {
		return fmt.Errorf("mail user is empty")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("invalid mail port %d", c.Port)
	}
	switch c.Security {
	case SecurityTLS, SecurityStartTLS:
	default:
		return fmt.Errorf("invalid security %q (use tls or starttls)", c.Security)
	}
	if c.SMTPPort < 1 || c.SMTPPort > 65535 {
		return fmt.Errorf("invalid smtp port %d", c.SMTPPort)
	}
	switch c.SMTPSecurity {
	case SecurityTLS, SecurityStartTLS:
	default:
		return fmt.Errorf("invalid smtp security %q (use tls or starttls)", c.SMTPSecurity)
	}
	if c.Limit < 1 || c.Limit > MaxLimit {
		return fmt.Errorf("limit must be between 1 and %d", MaxLimit)
	}
	if c.PreviewBytes < 0 || c.PreviewBytes > MaxPreviewBytes {
		return fmt.Errorf("preview_bytes must be between 0 and %d", MaxPreviewBytes)
	}
	if c.PollSeconds < 0 {
		return fmt.Errorf("poll_seconds cannot be negative")
	}
	return nil
}

func (c *Config) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

func (c *Config) SMTPAddress() string {
	host := strings.TrimSpace(c.SMTPHost)
	if host == "" {
		host = c.Host
	}
	port := c.SMTPPort
	if port < 1 {
		port = DefaultSMTPPort
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func (c *Config) SMTPIdentity() (string, string) {
	user := strings.TrimSpace(c.SMTPUser)
	if user == "" {
		user = c.User
	}
	security := strings.ToLower(strings.TrimSpace(c.SMTPSecurity))
	if security == "" {
		security = SecurityStartTLS
	}
	return user, security
}

func (c *Config) BlacklistPath() string {
	return filepath.Join(c.Dir, "blacklist.json")
}

func (c *Config) DBPath() string {
	if v := strings.TrimSpace(os.Getenv(EnvDBPath)); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
	}
	return filepath.Join(c.Dir, DefaultDBName)
}

func (c *Config) CentralDBPath() string {
	if v := strings.TrimSpace(os.Getenv(EnvCentralDBPath)); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
	}
	return filepath.Join(c.Dir, DefaultCentralDB)
}

func (c *Config) AccountDBDir() string {
	return filepath.Join(c.Dir, "accounts")
}

// ToolsDir is where user-created custom tool scripts live.
func (c *Config) ToolsDir() string {
	return filepath.Join(c.Dir, "tools")
}
