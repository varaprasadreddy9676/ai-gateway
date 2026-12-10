package engines

import "strings"

const maxEventText = 4096

// clipText bounds event payloads. Tool output and commands can be arbitrarily large; traces are
// for humans, and a bounded event keeps the database and the console responsive.
func clipText(v string) string {
	if len(v) <= maxEventText {
		return v
	}
	return strings.ToValidUTF8(v[:maxEventText], "") + "… (truncated)"
}

// clipAny bounds strings inside a decoded JSON value, and caps arrays so a huge tool argument
// list cannot dominate an event.
func clipAny(v any) any {
	switch x := v.(type) {
	case string:
		return clipText(x)
	case []any:
		if len(x) > 20 {
			x = x[:20]
		}
		for i := range x {
			x[i] = clipAny(x[i])
		}
		return x
	case map[string]any:
		for k := range x {
			x[k] = clipAny(x[k])
		}
		return x
	default:
		return v
	}
}

func codexToolInput(item map[string]any) (string, map[string]any) {
	typ := textAt(item["type"])
	switch typ {
	case "command_execution":
		return typ, map[string]any{"command": clipText(textAt(item["command"]))}
	case "mcp_tool_call":
		return typ, map[string]any{"server": textAt(item["server"]), "tool": textAt(item["tool"]), "arguments": clipAny(item["arguments"])}
	case "web_search":
		return typ, map[string]any{"query": clipText(textAt(item["query"]))}
	case "file_change":
		return typ, map[string]any{"changes": clipAny(item["changes"])}
	default:
		return typ, clipAny(item).(map[string]any)
	}
}

// codexItemEvent maps an item.started/item.completed payload to a tool_call or tool_result.
func codexItemEvent(item map[string]any, completed bool) (Event, bool) {
	typ := textAt(item["type"])
	if typ == "" || typ == "agent_message" || typ == "reasoning" || typ == "error" {
		return Event{}, false
	}
	id := textAt(item["id"])
	name, input := codexToolInput(item)
	if !completed {
		return Event{Type: "tool_call", Data: map[string]any{"id": id, "name": name, "input": input}}, true
	}
	data := map[string]any{"id": id, "name": name, "input": input}
	switch typ {
	case "command_execution":
		data["output"] = clipText(textAt(item["aggregated_output"]))
		data["exit_code"] = number(item["exit_code"])
		if number(item["exit_code"]) != 0 {
			data["is_error"] = true
		}
	case "mcp_tool_call":
		data["output"] = clipAny(item["result"])
		if textAt(item["error"]) != "" {
			data["is_error"] = true
			data["output"] = clipText(textAt(item["error"]))
		}
	case "web_search":
		data["output"] = clipAny(item["results"])
	case "file_change":
		data["output"] = clipAny(item["status"])
	default:
		data["output"] = clipAny(item)
	}
	return Event{Type: "tool_result", Data: data}, true
}

// claudeToolResult extracts a tool_result block, whose content is either a string or content blocks.
func claudeToolResult(blocks []any, emit func(Event)) {
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		if textAt(block["type"]) != "tool_result" {
			continue
		}
		data := map[string]any{
			"id":     textAt(block["tool_use_id"]),
			"output": clipAny(block["content"]),
		}
		if block["is_error"] == true {
			data["is_error"] = true
		}
		emit(Event{Type: "tool_result", Data: data})
	}
}
