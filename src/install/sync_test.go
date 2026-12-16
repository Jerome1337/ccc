package install

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Jerome1337/ccc/src/lock"
)

type fakePrompter struct {
	canAsk    bool
	answers   []bool
	questions []string
}

func (prompter *fakePrompter) CanAsk() bool { return prompter.canAsk }

func (prompter *fakePrompter) Confirm(question string) bool {
	prompter.questions = append(prompter.questions, question)
	if len(prompter.answers) == 0 {
		return false
	}
	answer := prompter.answers[0]
	prompter.answers = prompter.answers[1:]

	return answer
}

func content(files map[string]string) fstest.MapFS {
	mapFS := fstest.MapFS{}
	for name, data := range files {
		mapFS[name] = &fstest.MapFile{Data: []byte(data)}
	}

	return mapFS
}

func version1() fstest.MapFS {
	return content(map[string]string{
		"README.md":         "not installed\n",
		"project/CLAUDE.md": "claude v1\n", "project/AGENTS.md": "agents v1\n", "project/RTK.md": "rtk v1\n",
		"project/CODING_STYLE.md":    "style v1\n",
		"project/.claude/rules/a.md": "rule a v1\n", "project/.claude/rules/b.md": "rule b v1\n",
		"project/.claude/skills/review/SKILL.md": "skill v1\n",
		"global/CLAUDE.md":                       "claude v1\n", "global/RTK.md": "rtk v1\n", "global/CODING_STYLE.md": "style v1\n",
		"global/ccc.yml": "plugins: []\n", "global/skills/review/SKILL.md": "skill v1\n",
	})
}

func syncWith(t *testing.T, options Options) (Result, string) {
	t.Helper()
	out := &bytes.Buffer{}
	options.Out = out
	if options.Prompter == nil {
		options.Prompter = &fakePrompter{}
	}
	result, err := Sync(options)
	if err != nil {
		t.Fatalf("Sync() error = %v\n%s", err, out.String())
	}

	return result, out.String()
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestManifest(t *testing.T) {
	cases := []struct {
		mode Mode
		want []string
	}{
		{Global, []string{"CLAUDE.md", "CODING_STYLE.md", "RTK.md", "ccc.yml", "skills/review/SKILL.md"}},
		{Project, []string{".claude/rules/a.md", ".claude/rules/b.md", ".claude/skills/review/SKILL.md", "AGENTS.md", "CLAUDE.md", "CODING_STYLE.md", "RTK.md"}},
	}
	for _, testCase := range cases {
		entries, err := Manifest(version1(), testCase.mode)
		if err != nil {
			t.Fatal(err)
		}
		var dests []string
		for _, entry := range entries {
			dests = append(dests, entry.Dest)
		}
		if !slices.Equal(dests, testCase.want) {
			t.Errorf("Manifest(%v) = %v\nwant %v", testCase.mode, dests, testCase.want)
		}
	}
}

func TestSyncFromSource(t *testing.T) {
	repo := content(map[string]string{
		"README.md": "not installed\n", "global/CLAUDE.md": "global\n", "global/agents/a.md": "agent\n",
		"project/CLAUDE.md": "project\n", "project/.claude/settings.json": "{}\n",
	})
	target := t.TempDir()
	result, _ := syncWith(t, Options{Content: repo, Source: "someone/config", Target: target, Mode: Global})
	if result.Changed != 2 || readFile(t, filepath.Join(target, "agents", "a.md")) != "agent\n" {
		t.Errorf("global sync = %+v, want global/ copied into the target", result)
	}
	if source, err := LockedSource(target, Global); err != nil || source != "someone/config" {
		t.Errorf("LockedSource() = %q err=%v", source, err)
	}

	project := t.TempDir()
	syncWith(t, Options{Content: repo, Source: "someone/config", Target: project, Mode: Project})
	if readFile(t, filepath.Join(project, ".claude", "settings.json")) != "{}\n" {
		t.Error("project/.claude/settings.json should land in the project's .claude folder")
	}

	delete(repo, "project/CLAUDE.md")
	delete(repo, "project/.claude/settings.json")
	_, err := Sync(Options{Content: repo, Source: "someone/config", Target: t.TempDir(), Mode: Project, Prompter: &fakePrompter{}, Out: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "no project/ folder") {
		t.Errorf("Sync() err = %v, want a missing project/ folder error", err)
	}
}

// TestSwitchSource reports the switch, and an empty folder in the new source deletes nothing.
func TestSwitchSource(t *testing.T) {
	target := t.TempDir()
	if IsManaged(target, Project) {
		t.Fatal("an empty folder isn't managed")
	}
	syncWith(t, Options{Content: version1(), Target: target, Mode: Project})
	if !IsManaged(target, Project) {
		t.Fatal("a folder with a lock is managed")
	}
	edited := filepath.Join(target, "AGENTS.md")
	if err := os.WriteFile(edited, []byte("my agents\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	empty := fstest.MapFS{"project": &fstest.MapFile{Mode: fs.ModeDir}}
	_, err := Sync(Options{Content: empty, Source: "someone/empty", Target: target, Mode: Project, Prompter: &fakePrompter{}, Out: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("Sync() err = %v, want an empty project/ folder error", err)
	}
	if readFile(t, filepath.Join(target, "RTK.md")) != "rtk v1\n" {
		t.Error("an empty source must not delete the installed files")
	}

	repo := content(map[string]string{"project/CLAUDE.md": "from the repo\n"})
	_, out := syncWith(t, Options{Content: repo, Source: "someone/config", Target: target, Mode: Project})
	if !strings.Contains(out, "the built-in config → someone/config") {
		t.Errorf("output should report the source switch\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(target, "RTK.md")); !os.IsNotExist(err) {
		t.Error("RTK.md, unedited and not in the new source, should be deleted")
	}
	if readFile(t, edited) != "my agents\n" || !strings.Contains(out, "no longer managed") {
		t.Errorf("an edited file of the old source should be kept\n%s", out)
	}
}

func TestInitThenRerun(t *testing.T) {
	target := t.TempDir()
	result, _ := syncWith(t, Options{Content: version1(), Target: target, Mode: Project, Version: "2.0.0"})
	if result.Changed != 7 {
		t.Errorf("first init changed %d files, want 7", result.Changed)
	}

	result, out := syncWith(t, Options{Content: version1(), Target: target, Mode: Project})
	if result.Changed != 0 || result.Skipped != 0 || strings.Count(out, "ok") != 7 {
		t.Errorf("rerun = %+v, want everything up to date\n%s", result, out)
	}

	current, exists, err := lock.Read(filepath.Join(target, ".claude", lock.FileName))
	if err != nil || !exists || len(current.Files) != 7 {
		t.Fatalf("lock = %+v exists=%v err=%v", current, exists, err)
	}
}

func TestUpdateKeepsEditsAndRemovesDroppedFiles(t *testing.T) {
	target := t.TempDir()
	syncWith(t, Options{Content: version1(), Target: target, Mode: Project})
	if err := os.WriteFile(filepath.Join(target, "CLAUDE.md"), []byte("my own claude\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	version2 := version1()
	version2["project/RTK.md"] = &fstest.MapFile{Data: []byte("rtk v2\n")}
	version2["project/CLAUDE.md"] = &fstest.MapFile{Data: []byte("claude v2\n")}
	delete(version2, "project/.claude/rules/b.md")

	prompter := &fakePrompter{canAsk: true, answers: []bool{false}}
	result, out := syncWith(t, Options{Content: version2, Target: target, Mode: Project, IsUpdate: true, Prompter: prompter})

	if readFile(t, filepath.Join(target, "RTK.md")) != "rtk v2\n" {
		t.Error("unedited RTK.md should update silently")
	}
	if readFile(t, filepath.Join(target, "CLAUDE.md")) != "my own claude\n" {
		t.Error("edited CLAUDE.md was overwritten after answering no")
	}
	if len(prompter.questions) != 1 || !strings.Contains(out, "- my own claude") || !strings.Contains(out, "+ claude v2") {
		t.Errorf("want one prompt with a diff, got questions=%v\n%s", prompter.questions, out)
	}
	if _, err := os.Stat(filepath.Join(target, ".claude", "rules", "b.md")); !os.IsNotExist(err) {
		t.Error("rules/b.md is no longer shipped and unedited, it should be deleted")
	}
	if result.Changed != 2 || result.Skipped != 1 {
		t.Errorf("result = %+v, want 2 changed (RTK.md, b.md) and 1 skipped", result)
	}

	// The same shipped version isn't asked about again.
	prompter = &fakePrompter{canAsk: true}
	_, out = syncWith(t, Options{Content: version2, Target: target, Mode: Project, IsUpdate: true, Prompter: prompter})
	if len(prompter.questions) != 0 || !strings.Contains(out, "keeping yours") {
		t.Errorf("declined version asked again: %v\n%s", prompter.questions, out)
	}

	// --force overwrites it.
	syncWith(t, Options{Content: version2, Target: target, Mode: Project, IsUpdate: true, IsForced: true})
	if readFile(t, filepath.Join(target, "CLAUDE.md")) != "claude v2\n" {
		t.Error("--force should overwrite the edited CLAUDE.md")
	}
}

func TestUpdateWithoutTerminalSkipsEdits(t *testing.T) {
	target := t.TempDir()
	syncWith(t, Options{Content: version1(), Target: target, Mode: Global})
	if err := os.WriteFile(filepath.Join(target, "ccc.yml"), []byte("plugins: [mine]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	version2 := version1()
	version2["global/ccc.yml"] = &fstest.MapFile{Data: []byte("plugins: [new]\n")}

	_, out := syncWith(t, Options{Content: version2, Target: target, Mode: Global, IsUpdate: true})
	if readFile(t, filepath.Join(target, "ccc.yml")) != "plugins: [mine]\n" || !strings.Contains(out, "in a terminal") {
		t.Errorf("edited ccc.yml should be skipped with a hint\n%s", out)
	}
}

func TestEditedFileNoLongerShippedIsKept(t *testing.T) {
	target := t.TempDir()
	syncWith(t, Options{Content: version1(), Target: target, Mode: Project})
	path := filepath.Join(target, ".claude", "rules", "a.md")
	if err := os.WriteFile(path, []byte("my rule\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	version2 := version1()
	delete(version2, "project/.claude/rules/a.md")

	_, out := syncWith(t, Options{Content: version2, Target: target, Mode: Project, IsUpdate: true})
	if readFile(t, path) != "my rule\n" || !strings.Contains(out, "no longer managed") {
		t.Errorf("edited dropped file should be kept\n%s", out)
	}
	current, _, _ := lock.Read(filepath.Join(target, ".claude", lock.FileName))
	if _, isTracked := current.Files[".claude/rules/a.md"]; isTracked {
		t.Error("a released file should leave the lock")
	}
}

func TestCursorProject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := content(map[string]string{
		"ccc.yml":                       "cursor: true\n",
		"project/CLAUDE.md":             "read @GUIDE.md\n",
		"project/GUIDE.md":              "the guide\n",
		"project/.claude/rules/test.md": "# Tests\n\n- run them\n",
		"project/.claude/rules/go.md":   "---\npaths:\n  - \"**/*.go\"\n---\n\n# Go\n",
		"project/.claude/settings.json": "{\"permissions\":{\"deny\":[\"Read(./.env)\"]}}\n",
	})
	target := t.TempDir()
	result, out := syncWith(t, Options{Content: repo, Source: "someone/config", Target: target, Mode: Project})
	if !strings.Contains(out, "cursor") {
		t.Fatalf("output should say cursor is on\n%s", out)
	}
	if !strings.Contains(readFile(t, filepath.Join(target, "AGENTS.md")), "the guide") {
		t.Fatal("AGENTS.md should inline the CLAUDE.md import")
	}
	if strings.Contains(readFile(t, filepath.Join(target, "AGENTS.md")), "@GUIDE.md") {
		t.Fatal("AGENTS.md should not leave the import as a reference")
	}
	rule := readFile(t, filepath.Join(target, ".cursor", "rules", "go.mdc"))
	if !strings.Contains(rule, "alwaysApply: false") || !strings.Contains(rule, "# Go") {
		t.Fatalf("go rule =\n%s", rule)
	}
	if !strings.Contains(readFile(t, filepath.Join(target, ".cursor", "rules", "test.mdc")), "alwaysApply: true") {
		t.Fatal("a rule without paths should always apply")
	}
	if _, err := os.Stat(filepath.Join(target, ".cursor", "permissions.json")); !os.IsNotExist(err) {
		t.Fatal("settings.json is not translated into Cursor permissions")
	}
	if readFile(t, filepath.Join(target, ".claude", "rules", "go.md")) == rule {
		t.Fatal("the Claude rule should stay as it is in the repo")
	}
	current, _, err := lock.Read(filepath.Join(target, ".claude", lock.FileName))
	if err != nil || current.Schema != 3 || current.Files["AGENTS.md"].Root != lock.RootCursor {
		t.Fatalf("lock = %+v err=%v", current, err)
	}
	if result.Changed < 4 {
		t.Errorf("changed %d files, want the Claude files and the Cursor ones", result.Changed)
	}

	// An edit to a generated file is kept, same as any other file ccc writes.
	agents := filepath.Join(target, "AGENTS.md")
	if err := os.WriteFile(agents, []byte("my agents\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out = syncWith(t, Options{Content: repo, Source: "someone/config", Target: target, Mode: Project, IsUpdate: true})
	if readFile(t, agents) != "my agents\n" || !strings.Contains(out, "in a terminal") {
		t.Fatalf("edited AGENTS.md should be kept\n%s", out)
	}

	// Turning Cursor off drops the generated files that were not edited.
	delete(repo, "ccc.yml")
	_, out = syncWith(t, Options{Content: repo, Source: "someone/config", Target: target, Mode: Project, IsUpdate: true})
	if _, err := os.Stat(filepath.Join(target, ".cursor", "rules", "go.mdc")); !os.IsNotExist(err) {
		t.Fatal("a generated rule should be removed when Cursor is turned off")
	}
	if readFile(t, agents) != "my agents\n" || !strings.Contains(out, "no longer managed") {
		t.Fatalf("the edited AGENTS.md should stay\n%s", out)
	}
}

func TestCursorExplicitFileWins(t *testing.T) {
	repo := content(map[string]string{
		"ccc.yml":                        "cursor:\n  project: true\n  global: false\n",
		"project/CLAUDE.md":              "generated\n",
		"project/AGENTS.md":              "hand written\n",
		"project/.claude/rules/test.md":  "# Tests\n",
		"project/.cursor/rules/test.mdc": "hand rule\n",
		"global/CLAUDE.md":               "global\n",
	})
	target := t.TempDir()
	syncWith(t, Options{Content: repo, Target: target, Mode: Project})
	if readFile(t, filepath.Join(target, "AGENTS.md")) != "hand written\n" {
		t.Fatal("the repo's AGENTS.md should be copied as it is")
	}
	if readFile(t, filepath.Join(target, ".cursor", "rules", "test.mdc")) != "hand rule\n" {
		t.Fatal("the repo's .mdc should be copied as it is")
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	global := t.TempDir()
	syncWith(t, Options{Content: repo, Target: global, Mode: Global})
	if readFile(t, filepath.Join(global, "CLAUDE.md")) != "global\n" {
		t.Fatal("global Claude files should still install when Cursor is off for that mode")
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor")); !os.IsNotExist(err) {
		t.Fatal("cursor.global: false should not write ~/.cursor")
	}
}

func TestCursorGlobalUserRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := content(map[string]string{
		"ccc.yml":            "cursor: true\n",
		"global/CLAUDE.md":   "careful @RTK.md\n",
		"global/RTK.md":      "rtk rules\n",
		"global/rules/go.md": "---\npaths:\n  - \"**/*.go\"\n---\n\n# Go\n",
	})
	target := t.TempDir()
	syncWith(t, Options{Content: repo, Target: target, Mode: Global})

	rule := readFile(t, filepath.Join(home, ".cursor", "rules", "go.mdc"))
	if !strings.Contains(rule, "# Go") || !strings.Contains(rule, "alwaysApply: false") {
		t.Fatalf("user rule =\n%s", rule)
	}
	claude := readFile(t, filepath.Join(home, ".cursor", "rules", "CLAUDE.mdc"))
	if !strings.Contains(claude, "rtk rules") || strings.Contains(claude, "@RTK.md") {
		t.Fatalf("user CLAUDE rule =\n%s", claude)
	}
	if _, err := os.Stat(filepath.Join(target, ".cursor")); !os.IsNotExist(err) {
		t.Fatal("user rules should not be written inside ~/.claude")
	}
	if readFile(t, filepath.Join(target, "rules", "go.md")) == "" {
		t.Fatal("the Claude rule should still be installed")
	}
	current, _, err := lock.Read(filepath.Join(target, lock.FileName))
	if err != nil || current.Files[".cursor/rules/go.mdc"].Root != lock.RootHome {
		t.Fatalf("lock root = %+v err=%v", current.Files[".cursor/rules/go.mdc"], err)
	}

	// A lock entry must not escape ~/.cursor, even if it claims to.
	secret := filepath.Join(home, "secret.txt")
	if err := os.WriteFile(secret, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current.Files[".cursor/../../secret.txt"] = lock.File{SHA256: hash([]byte("keep\n")), Root: lock.RootHome}
	data, _ := json.Marshal(current)
	if err := os.WriteFile(filepath.Join(target, lock.FileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	syncWith(t, Options{Content: repo, Target: target, Mode: Global})
	if readFile(t, secret) != "keep\n" {
		t.Fatal("a home lock entry deleted a file outside ~/.cursor")
	}
}

func TestCursorFlagAndBadConfig(t *testing.T) {
	repo := content(map[string]string{"project/CLAUDE.md": "# Hi\n"})
	target := t.TempDir()
	syncWith(t, Options{Content: repo, Target: target, Mode: Project, Cursor: true})
	if _, err := os.Stat(filepath.Join(target, "AGENTS.md")); err != nil {
		t.Fatal("--cursor should generate AGENTS.md without a ccc.yml")
	}

	bad := content(map[string]string{"ccc.yml": "cursor: [nope]\n", "project/CLAUDE.md": "# Hi\n"})
	_, err := Sync(Options{Content: bad, Target: t.TempDir(), Mode: Project, Prompter: &fakePrompter{}, Out: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "ccc.yml") {
		t.Fatalf("Sync() err = %v, want a ccc.yml error", err)
	}
}

func TestLockPathsOutsideTargetAreIgnored(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "claude")
	outside := filepath.Join(root, "precious.txt")
	if err := os.WriteFile(outside, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(lock.Lock{Schema: 1, Files: map[string]lock.File{"../precious.txt": {SHA256: hash([]byte("keep me\n"))}}})
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, lock.FileName), data, 0o644); err != nil {
		t.Fatal(err)
	}

	syncWith(t, Options{Content: version1(), Target: target, Mode: Global, IsUpdate: true})
	if readFile(t, outside) != "keep me\n" {
		t.Fatal("a lock entry outside the target folder deleted a file")
	}
}
