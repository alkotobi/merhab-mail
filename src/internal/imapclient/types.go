package imapclient

import (
	"context"
	"time"
)

type Header struct {
	UID      uint32    `json:"uid"`
	SeqNum   uint32    `json:"seq_num"`
	From     string    `json:"from"`
	FromName string    `json:"from_name"`
	To       string    `json:"to"`
	Subject  string    `json:"subject"`
	Date     time.Time `json:"date"`
	Flags    []string  `json:"flags"`
	Seen     bool      `json:"seen"`
}

type Mailbox struct {
	Name       string   `json:"name"`
	Delimiter  string   `json:"delimiter"`
	Attributes []string `json:"attributes"`
}

type Source interface {
	Mailbox() string
	Mailboxes(ctx context.Context) ([]Mailbox, error)
	CreateMailbox(ctx context.Context, name string) error
	Ping(ctx context.Context) error
	Alive() bool
	UIDValidity(ctx context.Context) (uint32, error)
	UIDs(ctx context.Context) ([]uint32, error)
	List(ctx context.Context, limit int) ([]Header, error)
	Headers(ctx context.Context, uids []uint32) ([]Header, error)
	Flags(ctx context.Context, uids []uint32) (map[uint32][]string, error)
	Preview(ctx context.Context, uid uint32, size int) (string, error)
	Body(ctx context.Context, uid uint32) ([]byte, error)
	BodyFull(ctx context.Context, uid uint32) ([]byte, error)
	AttachmentInfo(ctx context.Context, uids []uint32) (map[uint32]bool, error)
	MarkSeen(ctx context.Context, uid uint32) error
	MarkUnseen(ctx context.Context, uid uint32) error
	SetRead(ctx context.Context, uids []uint32, read bool) error
	Archive(ctx context.Context, uid uint32) error
	ArchiveMany(ctx context.Context, uids []uint32) error
	MoveToJunk(ctx context.Context, uid uint32) error
	Move(ctx context.Context, uid uint32, mailbox string) error
	MoveMany(ctx context.Context, uids []uint32, mailbox string) error
	AppendSent(ctx context.Context, raw []byte) error
	Delete(ctx context.Context, uid uint32) error
	DeleteMany(ctx context.Context, uids []uint32) error
	Close() error
}
