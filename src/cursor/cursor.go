// Package cursor builds Cursor files from a Claude Code config.
// Rules are written once, as Claude reads them, and ccc emits the Cursor form on install.
package cursor

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// File is one Cursor file to install. Home files land under the home directory (~/.cursor);
// the others land in the project, at Dest.
type File struct {
	Dest string
	Body []byte
	Home bool
}

// Enabled reports whether this run should install Cursor files.
// forced is the --cursor flag. Otherwise the ccc.yml at the root of the config repo decides.
// That file is not installed: global/ccc.yml is the MCP list, and this one only configures ccc.
func Enabled(content fs.FS, global, forced bool) (bool, error) {
	if forced {
		return true, nil
	}
	data, err := fs.ReadFile(content, "ccc.yml")
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	on, err := cursorEnabled(data, global)
	if err != nil {
		return false, fmt.Errorf("ccc.yml: %w", err)
	}

	return on, nil
}

// cursorValue accepts `cursor: true` or `cursor: {project: true, global: false}`.
type cursorValue struct {
	all     *bool
	project *bool
	global  *bool
	set     bool
}

func (value *cursorValue) UnmarshalYAML(node *yaml.Node) error {
	value.set = true
	switch node.Kind {
	case yaml.ScalarNode:
		var on bool
		if err := node.Decode(&on); err != nil {
			return fmt.Errorf("cursor must be true, false, or a project and global map")
		}
		value.all = &on
	case yaml.MappingNode:
		var sides struct {
			Project *bool `yaml:"project"`
			Global  *bool `yaml:"global"`
		}
		if err := node.Decode(&sides); err != nil {
			return fmt.Errorf("cursor must be true, false, or a project and global map")
		}
		value.project = sides.Project
		value.global = sides.Global
	default:
		return fmt.Errorf("cursor must be true, false, or a project and global map")
	}

	return nil
}

func (value *cursorValue) enabled(global bool) (bool, bool) {
	if value == nil || !value.set {
		return false, false
	}
	if value.all != nil {
		return *value.all, true
	}
	side := value.project
	if global {
		side = value.global
	}
	if side == nil {
		return false, false
	}

	return *side, true
}

func cursorEnabled(data []byte, global bool) (bool, error) {
	var file struct {
		Cursor *cursorValue `yaml:"cursor"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return false, errors.New(strings.SplitN(err.Error(), "\n", 2)[0])
	}
	on, _ := file.Cursor.enabled(global)

	return on, nil
}

// Generate reads folder ("global" or "project") and returns the Cursor files to add.
// A dest that shipped already lists is left out: a file in the repo wins over a generated one.
func Generate(content fs.FS, folder string, shipped map[string]bool) ([]File, error) {
	if shipped == nil {
		shipped = map[string]bool{}
	}
	files, err := rules(content, folder, shipped)
	if err != nil {
		return nil, err
	}
	used := mapsClone(shipped)
	for _, file := range files {
		used[file.Dest] = true
	}
	memory, err := memories(content, folder, used)
	if err != nil {
		return nil, err
	}
	files = append(files, memory...)
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Dest, b.Dest) })

	return files, nil
}

func mapsClone(source map[string]bool) map[string]bool {
	clone := make(map[string]bool, len(source))
	for key, value := range source {
		clone[key] = value
	}

	return clone
}

func rules(content fs.FS, folder string, shipped map[string]bool) ([]File, error) {
	dir := path.Join(folder, ".claude", "rules")
	home := false
	if folder == "global" {
		dir = path.Join(folder, "rules")
		home = true
	}

	var files []File
	err := fs.WalkDir(content, dir, func(source string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && source == dir {
			return fs.SkipAll
		}
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if source != dir && strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}

			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(entry.Name(), ".md") {
			return nil
		}
		rel := strings.TrimPrefix(source, dir+"/")
		dest := path.Join(".cursor/rules", strings.TrimSuffix(rel, ".md")+".mdc")
		if shipped[dest] {
			return nil
		}
		data, err := fs.ReadFile(content, source)
		if err != nil {
			return err
		}
		body, err := Convert(data)
		if err != nil {
			return fmt.Errorf("%s: %w", strings.TrimPrefix(source, folder+"/"), err)
		}
		files = append(files, File{Dest: dest, Body: body, Home: home})

		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	return files, err
}

// memories turns CLAUDE.md into the file Cursor actually loads.
// In a project that is AGENTS.md, with @imports inlined. Globally it is a user rule
// under ~/.cursor/rules, because Cursor has no home-level AGENTS.md.
func memories(content fs.FS, folder string, shipped map[string]bool) ([]File, error) {
	if folder == "global" {
		return globalMemory(content, folder, shipped)
	}

	return projectMemories(content, folder, shipped)
}

func globalMemory(content fs.FS, folder string, shipped map[string]bool) ([]File, error) {
	dest := path.Join(".cursor/rules", "CLAUDE.mdc")
	if shipped[dest] {
		return nil, nil
	}
	text, ok, err := memoryText(content, folder, "CLAUDE.md")
	if err != nil || !ok {
		return nil, err
	}

	return []File{{Dest: dest, Body: wrapAlways(text), Home: true}}, nil
}

type memoryParts struct {
	primary string
	dot     string
}

func projectMemories(content fs.FS, folder string, shipped map[string]bool) ([]File, error) {
	groups := map[string]*memoryParts{}
	err := fs.WalkDir(content, folder, func(source string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "CLAUDE.md" {
			return err
		}
		dest := strings.TrimPrefix(source, folder+"/")
		agents, ok := agentsDest(dest)
		if !ok || shipped[agents] {
			return nil
		}
		text, found, err := memoryText(content, folder, dest)
		if err != nil || !found {
			return err
		}
		group := groups[agents]
		if group == nil {
			group = &memoryParts{}
			groups[agents] = group
		}
		if dest == ".claude/CLAUDE.md" || strings.HasSuffix(dest, "/.claude/CLAUDE.md") {
			group.dot = text
		} else {
			group.primary = text
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	var files []File
	for dest, group := range groups {
		files = append(files, File{Dest: dest, Body: []byte(group.combine())})
	}

	return files, nil
}

// agentsDest is the AGENTS.md that sits next to a CLAUDE.md. .claude/CLAUDE.md is the
// project's other memory file, so it feeds the AGENTS.md beside that .claude folder.
// A CLAUDE.md inside a rules directory is a rule, not a second memory file.
func agentsDest(dest string) (string, bool) {
	if strings.Contains("/"+dest, "/rules/") {
		return "", false
	}
	switch {
	case dest == "CLAUDE.md" || dest == ".claude/CLAUDE.md":
		return "AGENTS.md", true
	case strings.HasSuffix(dest, "/.claude/CLAUDE.md"):
		return path.Join(path.Dir(path.Dir(dest)), "AGENTS.md"), true
	case strings.HasSuffix(dest, "/CLAUDE.md"):
		return path.Join(path.Dir(dest), "AGENTS.md"), true
	default:
		return "", false
	}
}

func (group *memoryParts) combine() string {
	switch {
	case group.primary != "" && group.dot != "":
		return strings.TrimRight(group.primary, "\n") + "\n\n" + strings.TrimLeft(group.dot, "\n")
	case group.primary != "":
		return group.primary
	default:
		return group.dot
	}
}

func memoryText(content fs.FS, folder, dest string) (string, bool, error) {
	data, err := fs.ReadFile(content, path.Join(folder, dest))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	_, body, hasMeta := splitFrontmatter(string(data))
	if !hasMeta {
		body = string(data)
	}
	text, err := expandImports(content, folder, dest, body)
	if err != nil {
		return "", false, fmt.Errorf("%s: %w", dest, err)
	}

	return text, true, nil
}

func wrapAlways(body string) []byte {
	header := "---\nalwaysApply: true\n---\n"
	if body == "" || !strings.HasPrefix(body, "\n") {
		header += "\n"
	}
	text := header + body
	if body != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}

	return []byte(text)
}
