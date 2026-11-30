package main

import (
	"encoding/json"
	mcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"os"
	"testing"
)

// Captured from the hosted tools/list response on 2026-11-30; no workspace content.
func updateTool(t *testing.T) *mcp.Tool {
	t.Helper()

	data, err := os.ReadFile("testdata/notion-update-page.json")
	if err != nil {
		t.Fatal(err)
	}

	var tool mcp.Tool
	if err := json.Unmarshal(data, &tool); err != nil {
		t.Fatal(err)
	}

	return &tool
}

func testCatalog(t *testing.T) []*mcp.Tool {
	return []*mcp.Tool{
		{Name: "notion-search", Description: "Search pages", InputSchema: map[string]any{"type": "object"}},
		{Name: "notion-fetch", Description: "Read a page", InputSchema: map[string]any{"type": "object"}},
		updateTool(t),
		{Name: "notion-delete-pages", InputSchema: map[string]any{"type": "object"}},
	}
}

func TestFunctionToolsExposeOnlyReadAndInsertion(t *testing.T) {
	tools, err := functionTools(testCatalog(t))
	if err != nil {
		t.Fatal(err)
	}

	if len(tools) != 3 {
		t.Fatalf("got %d tools, want search/fetch/insertion", len(tools))
	}

	for alias, name := range map[string]string{"notion_search": "notion-search", "notion_fetch": "notion-fetch", "notion_append_log": "notion-update-page"} {
		tool, ok := findTool(tools, alias)
		if !ok || tool.name != name {
			t.Fatalf("missing hosted tool mapping %s -> %s", alias, name)
		}
	}

	for _, name := range []string{"notion_update_page", "notion_delete_pages"} {
		if _, ok := findTool(tools, name); ok {
			t.Fatal("unrestricted mutation exposed")
		}
	}

	tool, _ := findTool(tools, "notion_append_log")
	encoded, _ := json.Marshal(tool.definition.OfFunction.Parameters)

	var schema map[string]any
	if err := json.Unmarshal(encoded, &schema); err != nil {
		t.Fatal(err)
	}

	if _, ok := schema["properties"].(map[string]any)["command"]; ok {
		t.Fatal("model can choose update command")
	}
}

func TestFunctionToolsRequireHostedInsertionSchema(t *testing.T) {
	for _, mutate := range []func([]*mcp.Tool) []*mcp.Tool{
		func(c []*mcp.Tool) []*mcp.Tool { return c[:2] },
		func(c []*mcp.Tool) []*mcp.Tool { c[2].Name = "append_block_children"; return c },
		func(c []*mcp.Tool) []*mcp.Tool { c[2].InputSchema = map[string]any{"type": "object"}; return c },
		func(c []*mcp.Tool) []*mcp.Tool { return append(c, c[0]) },
		func(c []*mcp.Tool) []*mcp.Tool { c[0] = nil; return c },
	} {
		if _, err := functionTools(mutate(testCatalog(t))); err == nil {
			t.Fatal("incompatible catalog accepted")
		}
	}
}

func TestInsertionArgumentsCannotOverwrite(t *testing.T) {
	valid := map[string]any{"page_id": "page", "content": "\nRun log"}

	args, err := appendArguments(valid)
	if err != nil {
		t.Fatal(err)
	}

	if len(args) != 5 || args["command"] != "insert_content" || args["content"] != valid["content"] || args["position"].(map[string]any)["type"] != "end" || args["allow_async"] != false {
		t.Fatal("incorrect native insertion request")
	}

	for _, args := range []map[string]any{
		nil,
		{"page_id": "page", "content": "log", "command": "replace_content"},
		{"page_id": "page", "content": "log", "properties": map[string]any{"title": "changed"}},
		{"page_id": "page", "content": ""},
		{"page_id": "page", "content": 42},
		{"page_id": "page", "content": "log", "position": map[string]any{"type": "start"}},
	} {
		if _, err := appendArguments(args); err == nil {
			t.Fatal("unsafe insertion arguments accepted")
		}
	}
}
