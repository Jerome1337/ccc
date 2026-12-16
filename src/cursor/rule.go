package cursor

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Convert turns a Claude rule (.md, optional paths frontmatter) into a Cursor rule (.mdc).
// Cursor reads description, globs and alwaysApply. paths is Claude's field: it becomes globs
// when the file doesn't set globs itself. A rule with no paths loads every session in Claude,
// so it becomes alwaysApply unless the file says otherwise.
func Convert(data []byte) ([]byte, error) {
	meta, body, hasMeta := splitFrontmatter(string(data))
	description, globs, alwaysApply, err := ruleFields(meta, hasMeta)
	if err != nil {
		return nil, err
	}
	header, err := formatFrontmatter(description, globs, alwaysApply)
	if err != nil {
		return nil, err
	}
	if body != "" && !strings.HasPrefix(body, "\n") {
		header += "\n"
	}

	return []byte(header + body), nil
}

func ruleFields(meta string, hasMeta bool) (description, globs string, alwaysApply bool, err error) {
	alwaysApply = true
	if !hasMeta {
		return "", "", true, nil
	}

	var raw map[string]any
	if err := yaml.Unmarshal([]byte(meta), &raw); err != nil {
		return "", "", false, fmt.Errorf("frontmatter: %w", err)
	}
	if text, ok := raw["description"].(string); ok {
		description = strings.TrimSpace(text)
	}
	patterns := patternsFrom(raw["globs"])
	if len(patterns) == 0 {
		patterns = patternsFrom(raw["paths"])
	}
	globs = strings.Join(patterns, ", ")
	if value, ok := raw["alwaysApply"].(bool); ok {
		alwaysApply = value
	} else if globs != "" {
		alwaysApply = false
	}

	return description, globs, alwaysApply, nil
}

// patternsFrom reads a string or a list of strings. Commas split patterns, except inside braces,
// and braces are expanded so Cursor's comma-separated globs don't have to understand them.
func patternsFrom(value any) []string {
	var raw []string
	switch typed := value.(type) {
	case string:
		raw = splitPatterns(typed)
	case []any:
		for _, item := range typed {
			if text, ok := item.(string); ok {
				raw = append(raw, splitPatterns(text)...)
			}
		}
	}

	var patterns []string
	for _, pattern := range raw {
		patterns = append(patterns, expandBraces(pattern)...)
	}

	return patterns
}

func splitPatterns(value string) []string {
	var patterns []string
	var current strings.Builder
	depth := 0
	for _, char := range value {
		switch char {
		case '{':
			depth++
			current.WriteRune(char)
		case '}':
			if depth > 0 {
				depth--
			}
			current.WriteRune(char)
		case ',':
			if depth == 0 {
				if pattern := strings.TrimSpace(current.String()); pattern != "" {
					patterns = append(patterns, pattern)
				}
				current.Reset()

				continue
			}
			current.WriteRune(char)
		default:
			current.WriteRune(char)
		}
	}
	if pattern := strings.TrimSpace(current.String()); pattern != "" {
		patterns = append(patterns, pattern)
	}

	return patterns
}

// braceLimit stops a pattern like {a,b}/{c,d}/… from turning into a huge glob list.
const braceLimit = 32

func expandBraces(pattern string) []string {
	expanded := expandBrace(pattern)
	if len(expanded) > braceLimit {
		return []string{pattern}
	}

	return expanded
}

func expandBrace(pattern string) []string {
	start := strings.Index(pattern, "{")
	end := strings.Index(pattern, "}")
	if start < 0 || end < start {
		return []string{pattern}
	}

	prefix, suffix := pattern[:start], pattern[end+1:]
	var expanded []string
	for _, alt := range strings.Split(pattern[start+1:end], ",") {
		alt = strings.TrimSpace(alt)
		if alt == "" {
			continue
		}
		expanded = append(expanded, expandBrace(prefix+alt+suffix)...)
	}
	if len(expanded) == 0 {
		return []string{pattern}
	}

	return expanded
}

func formatFrontmatter(description, globs string, alwaysApply bool) (string, error) {
	var header strings.Builder
	header.WriteString("---\n")
	if err := writeScalar(&header, "description", description); err != nil {
		return "", err
	}
	if err := writeScalar(&header, "globs", globs); err != nil {
		return "", err
	}
	if alwaysApply {
		header.WriteString("alwaysApply: true\n")
	} else {
		header.WriteString("alwaysApply: false\n")
	}
	header.WriteString("---\n")

	return header.String(), nil
}

func writeScalar(header *strings.Builder, key, value string) error {
	if value == "" {
		return nil
	}
	if strings.Contains(value, "\n") {
		return fmt.Errorf("%s must be one line", key)
	}
	data, err := yaml.Marshal(value)
	if err != nil {
		return err
	}
	header.WriteString(key)
	header.WriteString(": ")
	header.WriteString(strings.TrimSpace(string(data)))
	header.WriteByte('\n')

	return nil
}

// splitFrontmatter returns the YAML between the opening and closing --- lines.
// The opening --- has to be the first line, which is how Claude Code reads it.
func splitFrontmatter(data string) (meta, body string, ok bool) {
	nl := "\n"
	switch {
	case strings.HasPrefix(data, "---\r\n"):
		nl = "\r\n"
		data = strings.TrimPrefix(data, "---\r\n")
	case strings.HasPrefix(data, "---\n"):
		data = strings.TrimPrefix(data, "---\n")
	default:
		return "", data, false
	}

	index := strings.Index(data, nl+"---")
	if index < 0 {
		return "", "---" + nl + data, false
	}
	after := data[index+len(nl+"---"):]
	if after != "" && !strings.HasPrefix(after, nl) {
		return "", "---" + nl + data, false
	}

	return data[:index], strings.TrimPrefix(after, nl), true
}
