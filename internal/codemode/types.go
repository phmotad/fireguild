package codemode

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// Declare writes a tool as the TypeScript an agent codes against:
//
//	/** What it does. */
//	tracker__create_issue(args: { title: string; labels?: string[] }): Promise<unknown>;
//
// as a member of the global `tools` object.
func Declare(name, description string, schema json.RawMessage) string {
	var s any
	json.Unmarshal(schema, &s)
	var b strings.Builder
	if d := strings.TrimSpace(description); d != "" {
		if len(d) > 600 {
			d = d[:600] + "…"
		}
		d = strings.ReplaceAll(d, "*/", "* /")
		b.WriteString("/** " + strings.ReplaceAll(d, "\n", "\n * ") + " */\n")
	}
	b.WriteString(name + "(args: " + tsType(s, 0) + "): Promise<unknown>;")
	return b.String()
}

// Preamble explains the global the code sees.
const Preamble = "declare const tools: {\n  /** The names of the tools this run may call. */\n  list(): string[];\n  // one member per tool, as tools_search shows them\n};"

var identRE = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

func tsType(s any, depth int) string {
	m, ok := s.(map[string]any)
	if !ok || depth > 6 {
		return "unknown"
	}
	if v, ok := m["const"]; ok {
		return literal(v)
	}
	if e, ok := m["enum"].([]any); ok && len(e) > 0 {
		parts := make([]string, 0, len(e))
		for _, v := range e {
			parts = append(parts, literal(v))
		}
		return strings.Join(parts, " | ")
	}
	for _, k := range []string{"anyOf", "oneOf"} {
		if alts, ok := m[k].([]any); ok && len(alts) > 0 {
			parts := make([]string, 0, len(alts))
			for _, a := range alts {
				parts = append(parts, tsType(a, depth+1))
			}
			return strings.Join(dedupe(parts), " | ")
		}
	}
	var types []string
	switch t := m["type"].(type) {
	case string:
		types = []string{t}
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok {
				types = append(types, s)
			}
		}
	}
	if len(types) == 0 {
		if _, ok := m["properties"]; ok {
			types = []string{"object"}
		} else if _, ok := m["items"]; ok {
			types = []string{"array"}
		}
	}
	if len(types) == 0 {
		return "unknown"
	}
	parts := make([]string, 0, len(types))
	for _, t := range types {
		switch t {
		case "string":
			parts = append(parts, "string")
		case "number", "integer":
			parts = append(parts, "number")
		case "boolean":
			parts = append(parts, "boolean")
		case "null":
			parts = append(parts, "null")
		case "array":
			item := tsType(m["items"], depth+1)
			if strings.ContainsAny(item, "|&") {
				item = "(" + item + ")"
			}
			parts = append(parts, item+"[]")
		case "object":
			parts = append(parts, objectType(m, depth))
		default:
			parts = append(parts, "unknown")
		}
	}
	return strings.Join(dedupe(parts), " | ")
}

func objectType(m map[string]any, depth int) string {
	props, _ := m["properties"].(map[string]any)
	required := map[string]bool{}
	if r, ok := m["required"].([]any); ok {
		for _, x := range r {
			if s, ok := x.(string); ok {
				required[s] = true
			}
		}
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var fields []string
	for _, k := range keys {
		name := k
		if !identRE.MatchString(k) {
			b, _ := json.Marshal(k)
			name = string(b)
		}
		if !required[k] {
			name += "?"
		}
		f := name + ": " + tsType(props[k], depth+1)
		if p, ok := props[k].(map[string]any); ok {
			if d, ok := p["description"].(string); ok && d != "" && len(d) < 200 && !strings.Contains(d, "*/") {
				f = "/** " + strings.ReplaceAll(d, "\n", " ") + " */ " + f
			}
		}
		fields = append(fields, f)
	}
	switch ap := m["additionalProperties"].(type) {
	case map[string]any:
		fields = append(fields, "[key: string]: "+tsType(ap, depth+1))
	case bool:
		if ap && len(fields) == 0 {
			return "Record<string, unknown>"
		}
	}
	if len(fields) == 0 {
		return "Record<string, unknown>"
	}
	return "{ " + strings.Join(fields, "; ") + " }"
}

func literal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "unknown"
	}
	return string(b)
}

func dedupe(parts []string) []string {
	seen := map[string]bool{}
	out := parts[:0]
	for _, p := range parts {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
