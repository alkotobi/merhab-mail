package registry

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// CustomTool is a user-created helper the assistant may invoke. Built-in
// commands (mailcli) are intentionally not represented here and can never be
// edited through this table.
type CustomTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ScriptPath  string `json:"script_path"`
	Enabled     bool   `json:"enabled"`
	CreatedAt   int64  `json:"created_at,omitempty"`
	UpdatedAt   int64  `json:"updated_at,omitempty"`
}

func validToolName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func (r *DB) scanTools(rows *sql.Rows) ([]CustomTool, error) {
	defer rows.Close()
	tools := make([]CustomTool, 0)
	for rows.Next() {
		var t CustomTool
		var enabled int
		if err := rows.Scan(&t.Name, &t.Description, &t.ScriptPath, &enabled, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		t.Enabled = enabled != 0
		tools = append(tools, t)
	}
	return tools, rows.Err()
}

// CustomTools lists user-created tools, newest first.
func (r *DB) CustomTools(ctx context.Context) ([]CustomTool, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT name, description, script_path, enabled, created_at, updated_at
  FROM custom_tools ORDER BY created_at DESC, name`)
	if err != nil {
		return nil, err
	}
	return r.scanTools(rows)
}

// CustomTool fetches one tool by name.
func (r *DB) CustomTool(ctx context.Context, name string) (CustomTool, bool, error) {
	var t CustomTool
	var enabled int
	err := r.db.QueryRowContext(ctx, `SELECT name, description, script_path, enabled, created_at, updated_at
  FROM custom_tools WHERE name = ?`, name).Scan(&t.Name, &t.Description, &t.ScriptPath, &enabled, &t.CreatedAt, &t.UpdatedAt)
	if err == sql.ErrNoRows {
		return CustomTool{}, false, nil
	}
	if err != nil {
		return CustomTool{}, false, err
	}
	t.Enabled = enabled != 0
	return t, true, nil
}

// AddCustomTool registers a brand new tool. It refuses to overwrite an
// existing tool so the assistant can create tools but never change them.
func (r *DB) AddCustomTool(ctx context.Context, t CustomTool) (CustomTool, error) {
	name := strings.TrimSpace(t.Name)
	if !validToolName(name) {
		return CustomTool{}, fmt.Errorf("invalid tool name %q (letters, digits, _ and - only)", t.Name)
	}
	path := strings.TrimSpace(t.ScriptPath)
	if path == "" {
		return CustomTool{}, fmt.Errorf("tool script path is empty")
	}
	if _, exists, err := r.CustomTool(ctx, name); err != nil {
		return CustomTool{}, err
	} else if exists {
		return CustomTool{}, fmt.Errorf("tool %q already exists and cannot be changed", name)
	}
	now := time.Now().Unix()
	enabled := 1
	if !t.Enabled {
		enabled = 0
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO custom_tools (name, description, script_path, enabled, created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?)`, name, strings.TrimSpace(t.Description), path, enabled, now, now); err != nil {
		return CustomTool{}, err
	}
	t.Name, t.ScriptPath, t.CreatedAt, t.UpdatedAt = name, path, now, now
	return t, nil
}

// SetCustomToolEnabled toggles a tool without editing its script.
func (r *DB) SetCustomToolEnabled(ctx context.Context, name string, enabled bool) error {
	value := 0
	if enabled {
		value = 1
	}
	res, err := r.db.ExecContext(ctx, `UPDATE custom_tools SET enabled = ?, updated_at = ? WHERE name = ?`, value, time.Now().Unix(), name)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("unknown tool %q", name)
	}
	return nil
}

// RemoveCustomTool deletes a user-created tool registration.
func (r *DB) RemoveCustomTool(ctx context.Context, name string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM custom_tools WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("unknown tool %q", name)
	}
	return nil
}
