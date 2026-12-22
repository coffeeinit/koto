// Package yamlx parses the block-style YAML subset used by firecracker.yml and compose files.
// It supports nested maps, lists of scalars, lists of maps, inline [a, b] lists,
// inline {} empty maps, quoted strings and comments.
package yamlx

import (
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

type yline struct {
	indent int
	text   string
}

func lines(data []byte) ([]yline, error) {
	var out []yline
	for n, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || trimmed == "---" {
			continue
		}
		indent := 0
		for indent < len(line) && line[indent] == ' ' {
			indent++
		}
		if indent < len(line) && line[indent] == '\t' {
			return nil, errs.Fail(errs.ExitUsage, "yaml line %d: tabs are not allowed for indentation (use spaces)", n+1)
		}
		// strip trailing comments outside quotes
		text := line[indent:]
		inS, inD := false, false
		for i := 0; i < len(text); i++ {
			switch text[i] {
			case '\'':
				if !inD {
					inS = !inS
				}
			case '"':
				if !inS {
					inD = !inD
				}
			case '#':
				if !inS && !inD && (i == 0 || text[i-1] == ' ') {
					text = strings.TrimRight(text[:i], " ")
				}
			}
		}
		if text == "" {
			continue
		}
		out = append(out, yline{indent: indent, text: text})
	}
	return out, nil
}

// Parse reads a YAML document whose top level is a map.
func Parse(data []byte) (map[string]any, error) {
	// Reject unclosed flow collections (name: [unclosed) instead of
	// silently treating them as plain strings.
	for _, line := range strings.Split(string(data), "\n") {
		depth := 0
		inS, inD := false, false
		for i := 0; i < len(line); i++ {
			switch line[i] {
			case '\'':
				if !inD {
					inS = !inS
				}
			case '"':
				if !inS {
					inD = !inD
				}
			case '[', '{':
				if !inS && !inD {
					depth++
				}
			case ']', '}':
				if !inS && !inD {
					depth--
				}
			}
		}
		if depth != 0 {
			return nil, errs.Fail(errs.ExitUsage, "yaml: unclosed flow collection in %q", strings.TrimSpace(line))
		}
	}
	ls, err := lines(data)
	if err != nil {
		return nil, err
	}
	if len(ls) == 0 {
		return map[string]any{}, nil
	}
	v, rest, err := parseBlock(ls, ls[0].indent)
	if err != nil {
		return nil, err
	}
	if len(rest) > 0 {
		return nil, errs.Fail(errs.ExitUsage, "yaml: unexpected indentation near %q", rest[0].text)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errs.Fail(errs.ExitUsage, "yaml: top level must be a map")
	}
	return m, nil
}

func parseBlock(ls []yline, indent int) (any, []yline, error) {
	if len(ls) == 0 {
		return nil, ls, nil
	}
	if ls[0].text == "-" || strings.HasPrefix(ls[0].text, "- ") {
		return parseList(ls, indent)
	}
	return parseMap(ls, indent)
}

func parseMap(ls []yline, indent int) (map[string]any, []yline, error) {
	m := map[string]any{}
	for len(ls) > 0 && ls[0].indent == indent && ls[0].text != "-" && !strings.HasPrefix(ls[0].text, "- ") {
		line := ls[0]
		ls = ls[1:]
		k, v, ok := strings.Cut(line.text, ":")
		if !ok {
			return nil, nil, errs.Fail(errs.ExitUsage, "yaml: expected key: value, got %q", line.text)
		}
		k, v = unquoteKey(strings.TrimSpace(k)), strings.TrimSpace(v)
		if v != "" {
			m[k] = parseScalar(v)
			continue
		}
		if len(ls) > 0 && ls[0].indent > indent {
			child, rest, err := parseBlock(ls, ls[0].indent)
			if err != nil {
				return nil, nil, err
			}
			m[k] = child
			ls = rest
		} else if len(ls) > 0 && ls[0].indent == indent && (ls[0].text == "-" || strings.HasPrefix(ls[0].text, "- ")) {
			child, rest, err := parseList(ls, indent)
			if err != nil {
				return nil, nil, err
			}
			m[k] = child
			ls = rest
		} else {
			m[k] = ""
		}
	}
	return m, ls, nil
}

func unquoteKey(k string) string {
	if len(k) >= 2 && ((k[0] == '\'' && k[len(k)-1] == '\'') || (k[0] == '"' && k[len(k)-1] == '"')) {
		return k[1 : len(k)-1]
	}
	return k
}

func parseList(ls []yline, indent int) ([]any, []yline, error) {
	var out []any
	for len(ls) > 0 && ls[0].indent == indent && (ls[0].text == "-" || strings.HasPrefix(ls[0].text, "- ")) {
		item := strings.TrimSpace(strings.TrimPrefix(ls[0].text, "-"))
		ls = ls[1:]
		if item == "" {
			if len(ls) > 0 && ls[0].indent > indent {
				child, rest, err := parseBlock(ls, ls[0].indent)
				if err != nil {
					return nil, nil, err
				}
				out = append(out, child)
				ls = rest
			} else {
				out = append(out, "")
			}
			continue
		}
		isMapItem := (strings.Contains(item, ": ") || strings.HasSuffix(item, ":")) &&
			!strings.HasPrefix(item, "'") && !strings.HasPrefix(item, "\"")
		if isMapItem {
			m := map[string]any{}
			k, v, _ := strings.Cut(item, ":")
			k, v = unquoteKey(strings.TrimSpace(k)), strings.TrimSpace(v)
			if v != "" {
				m[k] = parseScalar(v)
			} else if len(ls) > 0 && ls[0].indent > indent {
				child, rest, err := parseBlock(ls, ls[0].indent)
				if err != nil {
					return nil, nil, err
				}
				m[k] = child
				ls = rest
			} else {
				m[k] = ""
			}
			if len(ls) > 0 && ls[0].indent > indent {
				child, rest, err := parseMap(ls, ls[0].indent)
				if err != nil {
					return nil, nil, err
				}
				for kk, vv := range child {
					m[kk] = vv
				}
				ls = rest
			}
			out = append(out, m)
			continue
		}
		out = append(out, parseScalar(item))
	}
	return out, ls, nil
}

func parseScalar(s string) any {
	s = strings.TrimSpace(s)
	if s == "{}" {
		return map[string]any{}
	}
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		m := map[string]any{}
		if inner != "" {
			for _, part := range splitTopLevel(inner, ',') {
				k, v, ok := strings.Cut(part, ":")
				if ok {
					m[unquoteKey(strings.TrimSpace(k))] = parseScalar(v)
				}
			}
		}
		return m
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		var out []any
		if inner != "" {
			for _, part := range splitTopLevel(inner, ',') {
				out = append(out, parseScalar(part))
			}
		}
		return out
	}
	if len(s) >= 2 && (s[0] == '\'' && s[len(s)-1] == '\'' || s[0] == '"' && s[len(s)-1] == '"') {
		body := s[1 : len(s)-1]
		if s[0] == '"' {
			body = strings.ReplaceAll(body, `\"`, `"`)
			body = strings.ReplaceAll(body, `\\`, `\`)
		}
		return body
	}
	return s
}

func splitTopLevel(s string, sep byte) []string {
	var parts []string
	inS, inD := false, false
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'':
			if !inD {
				inS = !inS
			}
		case '"':
			if !inS {
				inD = !inD
			}
		case '[', '{':
			if !inS && !inD {
				depth++
			}
		case ']', '}':
			if !inS && !inD && depth > 0 {
				depth--
			}
		default:
			if s[i] == sep && !inS && !inD && depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

// Map returns v as a map, or an empty map.
func Map(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// Str returns v as a string, or "".
func Str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// Int returns v as an int, or 0.
func Int(v any) int {
	n, _ := strconv.Atoi(Str(v))
	return n
}

// IntOk returns v as an int and whether parsing succeeded.
func IntOk(v any) (int, bool) {
	s := strings.TrimSpace(Str(v))
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// Bool returns v as a bool, or false.
func Bool(v any) bool {
	b, _ := BoolOk(v)
	return b
}

// BoolOk returns v as a bool and whether it was explicitly set.
func BoolOk(v any) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(Str(v))) {
	case "true", "yes", "on":
		return true, true
	case "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

// List returns v as a list. A single string becomes a one-item list.
func List(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case nil:
		return nil
	case string:
		if t == "" {
			return nil
		}
		return []any{t}
	}
	return []any{v}
}

// StrList returns v as a list of strings.
func StrList(v any) []string {
	var out []string
	for _, item := range List(v) {
		out = append(out, Str(item))
	}
	return out
}
