package mail

import "time"

type Mailbox struct {
	Name       string   `json:"name"`
	Delimiter  string   `json:"delimiter"`
	Attributes []string `json:"attributes"`
}

type Message struct {
	UID            uint32    `json:"uid"`
	From           string    `json:"from"`
	FromName       string    `json:"from_name"`
	To             string    `json:"to"`
	Subject        string    `json:"subject"`
	Date           time.Time `json:"date"`
	Flags          []string  `json:"flags"`
	Seen           bool      `json:"seen"`
	Preview        string    `json:"preview"`
	HasAttachments bool      `json:"has_attachments"`
}

type Attachment struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

type Detail struct {
	Message
	Body        string       `json:"body"`
	HTML        string       `json:"html"`
	Format      string       `json:"format"`
	Attachments []Attachment `json:"attachments"`
}

type DraftAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type,omitempty"`
	Data        []byte `json:"data"`
}

type SendResult struct {
	Sent    bool   `json:"sent"`
	Saved   bool   `json:"saved"`
	Warning string `json:"warning,omitempty"`
}

type Stats struct {
	Total     int            `json:"total"`
	Important int            `json:"important"`
	Blocked   int            `json:"blocked"`
	Limit     int            `json:"limit"`
	Fetched   int            `json:"fetched"`
	HasMore   bool           `json:"has_more"`
	Blacklist map[string]int `json:"blacklist"`
}

type Status struct {
	AccountID     string `json:"account_id"`
	AccountName   string `json:"account_name"`
	Host          string `json:"host"`
	User          string `json:"user"`
	Mailbox       string `json:"mailbox"`
	Security      string `json:"security"`
	ConfigDir     string `json:"config_dir"`
	BlacklistPath string `json:"blacklist_path"`
	DBPath        string `json:"db_path"`
	CentralDBPath string `json:"central_db_path"`
	AccountDBPath string `json:"account_db_path"`
	PasswordReady bool   `json:"password_ready"`
}
