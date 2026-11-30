package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	mcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
)

func functionTools(catalog []*mcp.Tool) ([]mcpTool, error) {
	var tools []mcpTool

	seen := make(map[string]bool)

	for _, tool := range catalog {
		if tool == nil {
			return nil, errors.New("nil Notion tool in catalog")
		}

		var alias string

		switch tool.Name {
		case "notion-search":
			alias = "notion_search"
		case "notion-fetch":
			alias = "notion_fetch"
		case "notion-update-page":
			alias = "notion_append_log"
		default:
			continue
		}

		if seen[tool.Name] {
			return nil, fmt.Errorf("duplicate Notion tool name %q", tool.Name)
		}

		seen[tool.Name] = true

		var schema map[string]any

		encoded, err := json.Marshal(tool.InputSchema)
		if err != nil || json.Unmarshal(encoded, &schema) != nil || schema == nil || schema["type"] != "object" {
			return nil, fmt.Errorf("invalid input schema for Notion tool %q", tool.Name)
		}

		description := tool.Description
		prepare := func(args map[string]any) (map[string]any, error) {
			if args == nil {
				return nil, errors.New("tool arguments must be an object")
			}

			return args, nil
		}

		if tool.Name == "notion-update-page" {
			schema, err = appendSchema(schema)
			if err != nil {
				return nil, err
			}

			description = "Append content as new blocks at the end of the fetched page. Before writing, use notion_fetch to read notion://docs/notion-flavored-markdown-spec. This operation cannot replace content, choose another insertion position, or modify page properties."
			prepare = appendArguments
		}

		tools = append(tools, mcpTool{name: tool.Name, prepare: prepare, definition: responses.ToolUnionParam{OfFunction: &responses.FunctionToolParam{
			Name: alias, Description: param.NewOpt(description), Parameters: schema,
		}}})
	}

	for _, required := range []string{"notion-search", "notion-fetch", "notion-update-page"} {
		if !seen[required] {
			return nil, fmt.Errorf("the Notion MCP catalog is missing required tool %q", required)
		}
	}

	return tools, nil
}

// Use the advertised MCP schema, not the unrelated REST Markdown API shape.
// The model never receives the general page-update tool or its command field.
func appendSchema(schema map[string]any) (map[string]any, error) {
	properties, _ := schema["properties"].(map[string]any)
	command, _ := properties["command"].(map[string]any)
	commands, _ := command["enum"].([]any)
	supported := false

	for _, value := range commands {
		if name, ok := value.(string); ok && name == "insert_content" {
			supported = true
		}
	}

	if !supported {
		return nil, errors.New("the Notion page-update schema does not advertise insert_content")
	}

	selected := make(map[string]any)

	for _, name := range []string{"page_id", "content"} {
		property, _ := properties[name].(map[string]any)
		if property["type"] != "string" {
			return nil, fmt.Errorf("unsupported Notion insertion schema for %q", name)
		}
		// Keep the advertised string constraints, but require a nonempty value.
		copy := maps.Clone(property)
		if minimum, ok := copy["minLength"].(float64); !ok || minimum < 1 {
			copy["minLength"] = 1
		}

		selected[name] = copy
	}

	return map[string]any{
		"type": "object", "properties": selected,
		"required": []string{"page_id", "content"}, "additionalProperties": false,
	}, nil
}

func appendArguments(args map[string]any) (map[string]any, error) {
	if len(args) != 2 {
		return nil, errors.New("append requires only page_id and content")
	}

	result := map[string]any{"command": "insert_content", "position": map[string]any{"type": "end"}, "allow_async": false}

	for _, name := range []string{"page_id", "content"} {
		value, ok := args[name].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("insertion requires nonempty %s", name)
		}

		result[name] = value
	}

	return result, nil
}
