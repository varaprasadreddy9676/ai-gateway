package models

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func ParseCodexModels(raw []byte) ([]store.AccountModel, error) {
	var doc struct {
		Models []struct {
			Slug        string `json:"slug"`
			Name        string `json:"display_name"`
			Description string `json:"description"`
			Visibility  string `json:"visibility"`
			Levels      []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
			Default string          `json:"default_reasoning_level"`
			Tiers   json.RawMessage `json:"service_tiers"`
			Context int             `json:"context_window"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if len(doc.Models) == 0 {
		return nil, fmt.Errorf("codex model catalog is empty")
	}
	out := make([]store.AccountModel, 0, len(doc.Models))
	for _, m := range doc.Models {
		if m.Slug == "" {
			continue
		}
		efforts := []string{}
		for _, x := range m.Levels {
			if x.Effort != "" {
				efforts = append(efforts, x.Effort)
			}
		}
		tiers := m.Tiers
		if len(tiers) == 0 || string(tiers) == "null" {
			tiers = []byte("[]")
		}
		label := m.Name
		if label == "" {
			label = m.Slug
		}
		var context *int
		if m.Context > 0 {
			context = &m.Context
		}
		out = append(out, store.AccountModel{Model: m.Slug, Label: label, Description: m.Description, Efforts: marshal(efforts), DefaultEffort: m.Default, Speeds: tiers, Visible: m.Visibility != "hide", ContextWindow: context})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("codex model catalog has no model slugs")
	}
	return out, nil
}

func ParseAgyModels(raw []byte) ([]store.AccountModel, error) {
	var decoded any
	if json.Unmarshal(raw, &decoded) == nil {
		var entries []any
		switch v := decoded.(type) {
		case []any:
			entries = v
		case map[string]any:
			if a, ok := v["models"].([]any); ok {
				entries = a
			}
		}
		if len(entries) > 0 {
			out := []store.AccountModel{}
			for _, entry := range entries {
				m, ok := entry.(map[string]any)
				if !ok {
					if name, ok := entry.(string); ok && name != "" {
						out = append(out, store.AccountModel{Model: name, Label: name, Efforts: []byte("[]"), Speeds: []byte("[]"), Visible: true})
					}
					continue
				}
				name := stringField(m, "id", "slug", "name", "model")
				if name == "" {
					continue
				}
				label := stringField(m, "display_name", "label")
				if label == "" {
					label = name
				}
				efforts := stringSlice(m["efforts"])
				if len(efforts) == 0 {
					efforts = stringSlice(m["supported_reasoning_levels"])
				}
				out = append(out, store.AccountModel{Model: name, Label: label, Description: stringField(m, "description"), Efforts: marshal(efforts), DefaultEffort: stringField(m, "default_effort"), Speeds: []byte("[]"), Visible: true})
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	out := []store.AccountModel{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		name := strings.TrimSpace(sc.Text())
		if name == "" {
			continue
		}
		if i := strings.IndexAny(name, " \t"); i > 0 {
			name = name[:i]
		}
		if strings.HasPrefix(name, "-") {
			name = strings.TrimSpace(name[1:])
		}
		if name != "" {
			out = append(out, store.AccountModel{Model: name, Label: name, Efforts: []byte("[]"), Speeds: []byte("[]"), Visible: true})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("agy model catalog is empty")
	}
	return out, nil
}

func ClaudeCodeModels() []store.AccountModel {
	out := []store.AccountModel{}
	for _, n := range []string{"fable", "opus", "sonnet", "haiku"} {
		out = append(out, store.AccountModel{Model: n, Label: strings.Title(n), Description: "Claude Code model alias", Efforts: marshal([]string{"low", "medium", "high", "xhigh", "max"}), Speeds: []byte("[]"), Visible: true})
	}
	return out
}
func marshal(v any) []byte { b, _ := json.Marshal(v); return b }
func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}
func stringSlice(v any) []string {
	a, _ := v.([]any)
	out := []string{}
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		} else if m, ok := x.(map[string]any); ok {
			if s, ok := m["effort"].(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
