package opencode

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Session is the subset of an opencode session the UI needs.
type Session struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	ParentID  string    `json:"parentID,omitempty"`
	Directory string    `json:"directory,omitempty"`
	ProjectID string    `json:"projectID,omitempty"`
	Time      TimeStamp `json:"time"`
	Summary   *Summary  `json:"summary,omitempty"`
}

// Summary tracks the aggregate diff of a session.
type Summary struct {
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
	Files     int `json:"files"`
}

// TimeStamp is the created/updated pair opencode returns for most objects.
type TimeStamp struct {
	Created int64 `json:"created"`
	Updated int64 `json:"updated"`
}

// MessageEntry is one item from `opencode export`. Info and Parts are kept as
// raw JSON so the bridge can forward opencode structures unchanged and stay
// resilient to schema evolution.
type MessageEntry struct {
	Info  json.RawMessage   `json:"info"`
	Parts []json.RawMessage `json:"parts"`
}

// ModelRef identifies a model by provider and model id.
type ModelRef struct {
	ProviderID string `json:"providerID"`
	ModelID    string `json:"modelID"`
}

// ParseModelRef parses a "provider/model" string.
func ParseModelRef(s string) (*ModelRef, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	i := strings.Index(s, "/")
	if i <= 0 || i == len(s)-1 {
		return nil, fmt.Errorf("opencode: invalid model %q, expected provider/model", s)
	}
	return &ModelRef{ProviderID: s[:i], ModelID: s[i+1:]}, nil
}

// String renders the ref back to "provider/model".
func (m ModelRef) String() string { return m.ProviderID + "/" + m.ModelID }

// ModelInfo is the UI-facing model descriptor.
type ModelInfo struct {
	ProviderID string `json:"providerID"`
	Provider   string `json:"provider,omitempty"`
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	Default    bool   `json:"default,omitempty"`
}

// AgentInfo is the UI-facing agent descriptor.
type AgentInfo struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	Model       *ModelRef `json:"model,omitempty"`
	BuiltIn     bool      `json:"builtIn,omitempty"`
}

// CommandInfo is the UI-facing slash-command descriptor.
type CommandInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Agent       string `json:"agent,omitempty"`
	Model       string `json:"model,omitempty"`
	Subtask     bool   `json:"subtask,omitempty"`
}

// Part is one input part of a prompt sent over the server API. Only the text
// and file variants are used by the GUI.
type Part struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	URL      string `json:"url,omitempty"`
	Mime     string `json:"mime,omitempty"`
	Filename string `json:"filename,omitempty"`
}

// ToolRef points back at the tool call that raised a question or permission.
type ToolRef struct {
	MessageID string `json:"messageID,omitempty"`
	CallID    string `json:"callID,omitempty"`
}

// QuestionDef is one question inside a question.asked event.
type QuestionDef struct {
	Question string           `json:"question"`
	Header   string           `json:"header,omitempty"`
	Options  []QuestionOption `json:"options"`
	Multiple bool             `json:"multiple,omitempty"`
}

// QuestionOption is a selectable answer option.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// QuestionAsk is the payload of a question.asked event or the GET /question
// pending list.
type QuestionAsk struct {
	ID        string        `json:"id"`
	SessionID string        `json:"sessionID"`
	Questions []QuestionDef `json:"questions"`
	Tool      *ToolRef      `json:"tool,omitempty"`
}

// PermissionAsk is the payload of a permission.asked event or the
// GET /permission pending list (v1 wire shape).
type PermissionAsk struct {
	ID         string         `json:"id"`
	SessionID  string         `json:"sessionID"`
	Permission string         `json:"permission"`
	Patterns   []string       `json:"patterns"`
	Metadata   map[string]any `json:"metadata"`
	Always     []string       `json:"always"`
	Tool       *ToolRef       `json:"tool,omitempty"`
}
