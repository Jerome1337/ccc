package cursor

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
)

// importDepth matches Claude Code: a CLAUDE.md import chain stops after four hops.
const importDepth = 4

// expandImports inlines @path imports the way Claude Code loads CLAUDE.md.
// Cursor does not inline those references, so a generated AGENTS.md has to contain the text.
// Imports inside code spans or fenced blocks stay as written. A path that leaves the config
// folder, or a file that isn't there, stays as the @path too.
func expandImports(content fs.FS, folder, file, text string) (string, error) {
	read := func(name string) (string, bool, error) {
		data, err := fs.ReadFile(content, path.Join(folder, name))
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}

		return string(data), true, nil
	}

	return expand(text, file, 0, nil, read)
}

func expand(text, file string, depth int, stack []string, read func(string) (string, bool, error)) (string, error) {
	if depth >= importDepth {
		return text, nil
	}
	imports := findImports(text)
	if len(imports) == 0 {
		return text, nil
	}

	next := append(append([]string{}, stack...), file)
	var b strings.Builder
	prev := 0
	for _, item := range imports {
		b.WriteString(text[prev:item.start])
		target := resolveImport(file, item.ref)
		if target == "" || contains(next, target) {
			b.WriteString(text[item.start:item.end])
			prev = item.end

			continue
		}
		body, ok, err := read(target)
		if err != nil {
			return "", err
		}
		if !ok {
			b.WriteString(text[item.start:item.end])
			prev = item.end

			continue
		}
		inlined, err := expand(body, target, depth+1, next, read)
		if err != nil {
			return "", err
		}
		b.WriteString(inlined)
		prev = item.end
	}
	b.WriteString(text[prev:])

	return b.String(), nil
}

func resolveImport(file, ref string) string {
	if ref == "" || strings.HasPrefix(ref, "/") || strings.Contains(ref, `\`) {
		return ""
	}
	joined := path.Clean(path.Join(path.Dir(file), ref))
	if !filepath.IsLocal(filepath.FromSlash(joined)) {
		return ""
	}

	return joined
}

func contains(stack []string, name string) bool {
	for _, item := range stack {
		if item == name {
			return true
		}
	}

	return false
}

type reference struct {
	start int
	end   int
	ref   string
}

func findImports(text string) []reference {
	mask := codeMask(text)
	var found []reference
	for i := 0; i < len(text); i++ {
		if text[i] != '@' || mask[i] {
			continue
		}
		if i > 0 && !isBoundary(text[i-1]) {
			continue
		}
		j := i + 1
		for j < len(text) && !mask[j] && !isBoundary(text[j]) {
			j++
		}
		raw := text[i+1 : j]
		ref := strings.TrimRight(raw, ".,;:!?)")
		if ref == "" || strings.ContainsAny(ref, "\"'<>") {
			continue
		}
		found = append(found, reference{start: i, end: i + 1 + len(ref), ref: ref})
	}

	return found
}

func isBoundary(char byte) bool {
	return char == ' ' || char == '\t' || char == '\n' || char == '\r' || char == '\f'
}

// codeMask marks fenced blocks and inline code spans, which Claude does not import from.
func codeMask(text string) []bool {
	mask := make([]bool, len(text))
	inFence := false
	var fenceChar byte
	fenceLen := 0
	for lineStart := 0; lineStart <= len(text); {
		lineEnd := strings.IndexByte(text[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(text)
		} else {
			lineEnd += lineStart
		}
		line := text[lineStart:lineEnd]
		char, n, isFence := fenceMarker(line)
		switch {
		case isFence && !inFence:
			inFence, fenceChar, fenceLen = true, char, n
			mark(mask, lineStart, lineEnd)
		case isFence && inFence && char == fenceChar && n >= fenceLen:
			inFence = false
			mark(mask, lineStart, lineEnd)
		case inFence:
			mark(mask, lineStart, lineEnd)
		default:
			maskSpans(mask, lineStart, line)
		}
		if lineEnd >= len(text) {
			break
		}
		lineStart = lineEnd + 1
	}

	return mask
}

func fenceMarker(line string) (char byte, n int, ok bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0, false
	}
	char = line[i]
	j := i
	for j < len(line) && line[j] == char {
		j++
	}
	if j-i < 3 {
		return 0, 0, false
	}

	return char, j - i, true
}

func maskSpans(mask []bool, offset int, line string) {
	i := 0
	for i < len(line) {
		if line[i] != '`' {
			i++

			continue
		}
		n := 1
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		close := strings.Index(line[i+n:], strings.Repeat("`", n))
		if close < 0 {
			i += n

			continue
		}
		end := i + n + close + n
		mark(mask, offset+i, offset+end)
		i = end
	}
}

func mark(mask []bool, start, end int) {
	for i := start; i < end && i < len(mask); i++ {
		mask[i] = true
	}
}
