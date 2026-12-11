package bridge

import (
	"encoding/json"

	"merhabmail/internal/mail"
)

const (
	MethodRefresh            = "mail.refresh"
	MethodMore               = "mail.more"
	MethodFetchAll           = "mail.fetch_all"
	MethodList               = "mail.list"
	MethodSearch             = "mail.search"
	MethodShow               = "mail.show"
	MethodUnread             = "mail.unread"
	MethodArchive            = "mail.archive"
	MethodDelete             = "mail.delete"
	MethodMove               = "mail.move"
	MethodReadMany           = "mail.read"
	MethodDeleteMany         = "mail.delete_many"
	MethodArchiveMany        = "mail.archive_many"
	MethodMoveMany           = "mail.move_many"
	MethodCompose            = "mail.compose"
	MethodSend               = "mail.send"
	MethodAttachmentDownload = "mail.attachment_download"
	MethodAttachmentPick     = "mail.attachment_pick"
	MethodFolders            = "mail.folders"
	MethodFolderCreate       = "mail.folder_create"
	MethodMailboxes          = "mail.mailboxes"
	MethodSelect             = "mail.select"
	MethodSync               = "mail.sync"
	MethodAccounts           = "accounts.list"
	MethodAccountsAdd        = "accounts.add"
	MethodAccountsRemove     = "accounts.remove"
	MethodAccountsUpdate     = "accounts.update"
	MethodAccountsSetPass    = "accounts.set_password"
	MethodStats              = "app.stats"
	MethodStatus             = "app.status"
	MethodBlacklistList      = "blacklist.list"
	MethodBlacklistAdd       = "blacklist.add"
	MethodBlacklistRemove    = "blacklist.remove"
	MethodContactList        = "contacts.list"
	MethodContactAdd         = "contacts.add"
	MethodContactRemove      = "contacts.remove"
	MethodContactSearch      = "contacts.search"
	MethodAgentSend          = "agent.send"
	MethodAgentAbort         = "agent.abort"
	MethodAgentReset         = "agent.reset"
	MethodAgentAnswer        = "agent.answer"
	MethodAgentQuestionSkip  = "agent.question_reject"
	MethodAgentPermission    = "agent.permission_reply"
	MethodToolsList          = "tools.list"
	MethodToolsToggle        = "tools.toggle"
	MethodToolsRemove        = "tools.remove"
)

type Request struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Response struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  *Error `json:"error,omitempty"`
}

type FolderParams struct {
	AccountID string `json:"account_id"`
	Mailbox   string `json:"mailbox"`
}

func (p FolderParams) Key() mail.FolderKey {
	return mail.FolderKey{AccountID: p.AccountID, Mailbox: p.Mailbox}
}

type FolderCreateParams struct {
	AccountID string `json:"account_id"`
	Name      string `json:"name"`
}

type SearchParams struct {
	FolderParams
	Query string `json:"query"`
}

type ShowParams struct {
	FolderParams
	UID uint32 `json:"uid"`
}

type AttachmentDownloadParams struct {
	ShowParams
	AttachmentID string `json:"attachment_id"`
}

type MoreParams struct {
	FolderParams
	Count int `json:"count"`
}

type MoveParams struct {
	FolderParams
	UID    uint32 `json:"uid"`
	Target string `json:"target"`
}

type UIDListParams struct {
	FolderParams
	UIDs []uint32 `json:"uids"`
}

type ReadManyParams struct {
	UIDListParams
	Read bool `json:"read"`
}

type MoveManyParams struct {
	UIDListParams
	Target string `json:"target"`
}

type ComposeParams struct {
	FolderParams
	UID  uint32 `json:"uid"`
	Kind string `json:"kind"`
}

type SendParams struct {
	FolderParams
	mail.Draft
}

type SelectParams struct {
	AccountID string `json:"account_id"`
	Mailbox   string `json:"mailbox"`
}

type SyncParams struct {
	FolderParams
	All bool `json:"all"`
}

type BlacklistParams struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type ContactParams struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	Query string `json:"query"`
}

type AccountAddParams struct {
	Provider string `json:"provider"`
	User     string `json:"user"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

type AccountRemoveParams struct {
	AccountID string `json:"account_id"`
}

type AccountUpdateParams struct {
	AccountID      string `json:"account_id"`
	Name           string `json:"name"`
	DefaultMailbox string `json:"default_mailbox"`
}

type AccountSetPasswordParams struct {
	AccountID string `json:"account_id"`
	Password  string `json:"password"`
}

type AgentSendParams struct {
	Text    string         `json:"text"`
	Context map[string]any `json:"context"`
}

type AgentAnswerParams struct {
	ID      string     `json:"id"`
	Answers [][]string `json:"answers"`
}

type AgentQuestionSkipParams struct {
	ID string `json:"id"`
}

type AgentPermissionParams struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Response  string `json:"response"`
}

type ToolToggleParams struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type ToolNameParams struct {
	Name string `json:"name"`
}

type Event struct {
	Type       string `json:"type"`
	Properties any    `json:"properties,omitempty"`
}
