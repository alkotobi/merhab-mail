package registry

import (
	"context"
	"testing"
)

func TestCustomToolCreateOnlyAndToggle(t *testing.T) {
	ctx := context.Background()
	reg := openTestRegistry(t)

	tool, err := reg.AddCustomTool(ctx, CustomTool{
		Name: "summarize", Description: "Summarize mail", ScriptPath: "/tmp/summarize.sh", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tool.Name != "summarize" || !tool.Enabled {
		t.Fatalf("tool = %#v", tool)
	}
	if _, err := reg.AddCustomTool(ctx, CustomTool{Name: "summarize", ScriptPath: "/tmp/other.sh"}); err == nil {
		t.Fatal("expected duplicate create to fail")
	}

	if err := reg.SetCustomToolEnabled(ctx, "summarize", false); err != nil {
		t.Fatal(err)
	}
	got, found, err := reg.CustomTool(ctx, "summarize")
	if err != nil || !found {
		t.Fatalf("lookup = %#v found=%v err=%v", got, found, err)
	}
	if got.Enabled {
		t.Fatal("expected tool to be disabled")
	}

	list, err := reg.CustomTools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "summarize" {
		t.Fatalf("list = %#v", list)
	}

	if err := reg.RemoveCustomTool(ctx, "summarize"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := reg.CustomTool(ctx, "summarize"); err != nil || found {
		t.Fatalf("expected tool removed, found=%v err=%v", found, err)
	}
}

func TestCustomToolRejectsInvalidName(t *testing.T) {
	ctx := context.Background()
	reg := openTestRegistry(t)

	if _, err := reg.AddCustomTool(ctx, CustomTool{Name: "bad name!", ScriptPath: "/tmp/x"}); err == nil {
		t.Fatal("expected invalid name to fail")
	}
	if _, err := reg.AddCustomTool(ctx, CustomTool{Name: "ok", ScriptPath: ""}); err == nil {
		t.Fatal("expected empty path to fail")
	}
}
