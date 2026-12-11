package registry

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MemoryScopeGeneral = "general"
	MemoryScopeAccount = "account"
	MemoryScopeFolder  = "folder"

	MemoryKindPreference = "preference"
	MemoryKindFact       = "fact"
	MemoryKindRule       = "rule"
)

// Memory is a durable preference, fact or rule the assistant applies to future
// conversations. General memories apply to every account; account and folder
// memories narrow the scope and take precedence over general ones.
type Memory struct {
	ID        int64  `json:"id"`
	Scope     string `json:"scope"`
	AccountID string `json:"account_id,omitempty"`
	Folder    string `json:"folder,omitempty"`
	Kind      string `json:"kind"`
	Topic     string `json:"topic,omitempty"`
	Text      string `json:"text"`
	Source    string `json:"source,omitempty"`
	Active    bool   `json:"active"`
	CreatedAt int64  `json:"created_at,omitempty"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
}

// MemoryResult reports the outcome of an add. When Saved is false and
// Conflicts is non-empty the caller must ask the user how to resolve them.
type MemoryResult struct {
	Memory     Memory   `json:"memory"`
	Saved      bool     `json:"saved"`
	Resolution string   `json:"resolution,omitempty"`
	Conflicts  []Memory `json:"conflicts,omitempty"`
}

// NormalizeMemoryScope validates and canonicalizes a memory scope.
func NormalizeMemoryScope(scope, accountID, folder string) (string, string, string, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	accountID = strings.TrimSpace(accountID)
	folder = strings.TrimSpace(folder)
	switch scope {
	case "":
		switch {
		case folder != "":
			scope = MemoryScopeFolder
		case accountID != "":
			scope = MemoryScopeAccount
		default:
			scope = MemoryScopeGeneral
		}
	case MemoryScopeGeneral:
		accountID, folder = "", ""
	case MemoryScopeAccount:
		if accountID == "" {
			return "", "", "", fmt.Errorf("account scope needs an account id")
		}
		folder = ""
	case MemoryScopeFolder:
		if folder == "" {
			return "", "", "", fmt.Errorf("folder scope needs a folder name")
		}
	default:
		return "", "", "", fmt.Errorf("invalid scope %q (use general, account or folder)", scope)
	}
	return scope, accountID, folder, nil
}

func scopeRank(scope string) int {
	switch scope {
	case MemoryScopeFolder:
		return 2
	case MemoryScopeAccount:
		return 1
	default:
		return 0
	}
}

var memoryStopwords = map[string]bool{
	"the": true, "a": true, "an": true, "to": true, "of": true, "and": true,
	"or": true, "is": true, "are": true, "be": true, "for": true, "with": true,
	"on": true, "in": true, "at": true, "by": true, "my": true, "me": true,
	"i": true, "you": true, "we": true, "it": true, "this": true, "that": true,
	"always": true, "never": true, "not": true, "should": true, "must": true,
	"when": true, "from": true, "into": true, "as": true, "all": true,
}

// DeriveTopic builds a small stable topic key from a memory sentence so related
// memories can be compared for contradictions.
func DeriveTopic(text string) string {
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '@' && r != '.' && r != '-'
	})
	seen := map[string]bool{}
	keys := make([]string, 0, len(fields))
	for _, f := range fields {
		if len(f) < 2 || memoryStopwords[f] || seen[f] {
			continue
		}
		seen[f] = true
		keys = append(keys, f)
	}
	sort.Strings(keys)
	if len(keys) > 6 {
		keys = keys[:6]
	}
	return strings.Join(keys, " ")
}

func (r *DB) scanMemories(rows *sql.Rows) ([]Memory, error) {
	defer rows.Close()
	memories := make([]Memory, 0)
	for rows.Next() {
		var m Memory
		var active int
		if err := rows.Scan(&m.ID, &m.Scope, &m.AccountID, &m.Folder, &m.Kind, &m.Topic, &m.Text, &m.Source, &active, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		m.Active = active != 0
		memories = append(memories, m)
	}
	return memories, rows.Err()
}

// Memories returns every stored memory, newest first.
func (r *DB) Memories(ctx context.Context) ([]Memory, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, scope, account_id, folder, kind, topic, text, source, active, created_at, updated_at
  FROM memories ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	return r.scanMemories(rows)
}

func (r *DB) activeMemories(ctx context.Context) ([]Memory, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, scope, account_id, folder, kind, topic, text, source, active, created_at, updated_at
  FROM memories WHERE active = 1 ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	return r.scanMemories(rows)
}

// EffectiveMemories returns the active memories that apply to an
// account/folder, resolving same-topic collisions by precedence
// (folder > account > general).
func (r *DB) EffectiveMemories(ctx context.Context, accountID, folder string) ([]Memory, error) {
	all, err := r.activeMemories(ctx)
	if err != nil {
		return nil, err
	}
	accountID = strings.TrimSpace(accountID)
	folder = strings.TrimSpace(folder)
	byTopic := map[string]Memory{}
	order := make([]string, 0, len(all))
	for _, m := range all {
		if m.Scope == MemoryScopeAccount && (m.AccountID == "" || m.AccountID != accountID) {
			continue
		}
		if m.Scope == MemoryScopeFolder {
			if m.Folder == "" || m.Folder != folder {
				continue
			}
			if m.AccountID != "" && m.AccountID != accountID {
				continue
			}
		}
		key := "id:" + strconv.FormatInt(m.ID, 10)
		if m.Topic != "" {
			key = "t:" + m.Topic
		}
		if prior, ok := byTopic[key]; ok {
			if scopeRank(m.Scope) <= scopeRank(prior.Scope) {
				continue
			}
		} else {
			order = append(order, key)
		}
		byTopic[key] = m
	}
	out := make([]Memory, 0, len(order))
	for _, key := range order {
		out = append(out, byTopic[key])
	}
	return out, nil
}

func (r *DB) conflictsFor(ctx context.Context, candidate Memory) ([]Memory, error) {
	if candidate.Topic == "" {
		return nil, nil
	}
	all, err := r.activeMemories(ctx)
	if err != nil {
		return nil, err
	}
	conflicts := make([]Memory, 0)
	for _, m := range all {
		if m.ID == candidate.ID || m.Scope == candidate.Scope && m.AccountID == candidate.AccountID && m.Folder == candidate.Folder && strings.EqualFold(m.Text, candidate.Text) {
			continue
		}
		if m.Topic == "" || m.Topic != candidate.Topic || strings.EqualFold(strings.TrimSpace(m.Text), strings.TrimSpace(candidate.Text)) {
			continue
		}
		if !relatedScopes(candidate, m) {
			continue
		}
		conflicts = append(conflicts, m)
	}
	return conflicts, nil
}

// relatedScopes reports whether two memories can actually apply to the same
// mail context, so unrelated account- or folder-scoped rules never block a
// save.
func relatedScopes(candidate, m Memory) bool {
	if candidate.Scope != MemoryScopeGeneral && m.Scope != MemoryScopeGeneral {
		if candidate.AccountID != "" && m.AccountID != "" && candidate.AccountID != m.AccountID {
			return false
		}
	}
	if candidate.Scope == MemoryScopeFolder && m.Scope == MemoryScopeFolder {
		return candidate.AccountID == m.AccountID && candidate.Folder == m.Folder
	}
	return true
}

// AddMemory stores a memory. When the memory collides on topic with existing
// memories it returns Saved=false plus the conflicts so the caller can ask the
// user how to proceed. resolve may be "", "new", "existing", "both",
// "specific-wins" or "general-wins".
func (r *DB) AddMemory(ctx context.Context, m Memory, resolve string) (MemoryResult, error) {
	text := strings.TrimSpace(m.Text)
	if text == "" {
		return MemoryResult{}, fmt.Errorf("memory text is empty")
	}
	scope, accountID, folder, err := NormalizeMemoryScope(m.Scope, m.AccountID, m.Folder)
	if err != nil {
		return MemoryResult{}, err
	}
	kind := strings.TrimSpace(m.Kind)
	if kind == "" {
		kind = MemoryKindPreference
	}
	topic := strings.TrimSpace(m.Topic)
	if topic == "" {
		topic = DeriveTopic(text)
	}
	m.Scope, m.AccountID, m.Folder = scope, accountID, folder
	m.Kind, m.Topic, m.Text = kind, topic, text
	if strings.TrimSpace(m.Source) == "" {
		m.Source = "user_request"
	}

	now := time.Now().Unix()
	conflicts, err := r.conflictsFor(ctx, m)
	if err != nil {
		return MemoryResult{}, err
	}
	resolve = strings.ToLower(strings.TrimSpace(resolve))
	if len(conflicts) > 0 {
		action := resolve
		switch resolve {
		case "", "ask":
			return MemoryResult{Memory: m, Saved: false, Conflicts: conflicts}, nil
		case "specific-wins", "specific":
			action = resolvedBySpecificity(m, conflicts)
		case "general-wins", "general":
			action = resolvedByGenerality(m, conflicts)
		}
		switch action {
		case "existing", "existing-wins":
			return MemoryResult{Memory: m, Saved: false, Resolution: "existing-wins", Conflicts: conflicts}, nil
		case "new", "new-wins", "replace", "both", "keep-both":
			// fall through to insert; genuine same-context replacements deactivate below
		default:
			return MemoryResult{Memory: m, Saved: false, Conflicts: conflicts}, nil
		}
		if action == "new" || action == "new-wins" || action == "replace" {
			ids := make([]int64, 0, len(conflicts))
			for _, c := range conflicts {
				if c.Scope == m.Scope && c.AccountID == m.AccountID && c.Folder == m.Folder {
					ids = append(ids, c.ID)
				}
			}
			if err := r.deactivateMemories(ctx, ids); err != nil {
				return MemoryResult{}, err
			}
		}
	}

	res, err := r.db.ExecContext(ctx, `INSERT OR IGNORE INTO memories (scope, account_id, folder, kind, topic, text, source, active, created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		m.Scope, m.AccountID, m.Folder, m.Kind, m.Topic, m.Text, m.Source, now, now)
	if err != nil {
		return MemoryResult{}, err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		existing, ok, err := r.exactMemory(ctx, m)
		if err != nil {
			return MemoryResult{}, err
		}
		if ok {
			return MemoryResult{Memory: existing, Saved: true, Resolution: "duplicate"}, nil
		}
	}
	id, _ := res.LastInsertId()
	m.ID = id
	m.Active = true
	m.CreatedAt, m.UpdatedAt = now, now
	return MemoryResult{Memory: m, Saved: true, Resolution: resolve}, nil
}

func resolvedBySpecificity(candidate Memory, conflicts []Memory) string {
	maxRank := -1
	for _, c := range conflicts {
		if scopeRank(c.Scope) > maxRank {
			maxRank = scopeRank(c.Scope)
		}
	}
	if scopeRank(candidate.Scope) > maxRank {
		return "new"
	}
	return "existing"
}

func resolvedByGenerality(candidate Memory, conflicts []Memory) string {
	minRank := 3
	for _, c := range conflicts {
		if scopeRank(c.Scope) < minRank {
			minRank = scopeRank(c.Scope)
		}
	}
	if scopeRank(candidate.Scope) < minRank {
		return "new"
	}
	return "existing"
}

func (r *DB) deactivateMemories(ctx context.Context, ids []int64) error {
	now := time.Now().Unix()
	for _, id := range ids {
		if _, err := r.db.ExecContext(ctx, `UPDATE memories SET active = 0, updated_at = ? WHERE id = ?`, now, id); err != nil {
			return err
		}
	}
	return nil
}

// RemoveMemory deletes a memory by id.
func (r *DB) RemoveMemory(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM memories WHERE id = ?`, id)
	return err
}

// CheckMemoryConflicts reports the active memories that would conflict with a
// candidate without writing anything.
func (r *DB) CheckMemoryConflicts(ctx context.Context, m Memory) ([]Memory, error) {
	scope, accountID, folder, err := NormalizeMemoryScope(m.Scope, m.AccountID, m.Folder)
	if err != nil {
		return nil, err
	}
	m.Scope, m.AccountID, m.Folder = scope, accountID, folder
	if strings.TrimSpace(m.Topic) == "" {
		m.Topic = DeriveTopic(m.Text)
	}
	return r.conflictsFor(ctx, m)
}

func (r *DB) exactMemory(ctx context.Context, m Memory) (Memory, bool, error) {
	var out Memory
	var active int
	err := r.db.QueryRowContext(ctx, `SELECT id, scope, account_id, folder, kind, topic, text, source, active, created_at, updated_at
  FROM memories WHERE scope = ? AND account_id = ? AND folder = ? AND lower(text) = lower(?)`,
		m.Scope, m.AccountID, m.Folder, m.Text).Scan(
		&out.ID, &out.Scope, &out.AccountID, &out.Folder, &out.Kind, &out.Topic,
		&out.Text, &out.Source, &active, &out.CreatedAt, &out.UpdatedAt)
	if err == sql.ErrNoRows {
		return Memory{}, false, nil
	}
	if err != nil {
		return Memory{}, false, err
	}
	out.Active = active != 0
	return out, true, nil
}
