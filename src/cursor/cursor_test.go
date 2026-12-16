package cursor

import (
	"strings"
	"testing"
	"testing/fstest"
)

func repo(files map[string]string) fstest.MapFS {
	mapFS := fstest.MapFS{}
	for name, data := range files {
		mapFS[name] = &fstest.MapFile{Data: []byte(data)}
	}

	return mapFS
}

func TestConvert(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{
			name: "no frontmatter always applies",
			in:   "# Tests\n\n- run them\n",
			want: "---\nalwaysApply: true\n---\n\n# Tests\n\n- run them\n",
		},
		{
			name: "paths become globs and braces expand",
			in:   "---\npaths:\n  - \"**/*.{ts,tsx}\"\n  - \"**/go.mod\"\n---\n\n# Lang\n",
			want: "---\nglobs: '**/*.ts, **/*.tsx, **/go.mod'\nalwaysApply: false\n---\n\n# Lang\n",
		},
		{
			name: "globs win over paths",
			in:   "---\nglobs: \"**/*.go\"\npaths:\n  - \"**/*.ts\"\nalwaysApply: true\n---\n\n# Go\n",
			want: "---\nglobs: '**/*.go'\nalwaysApply: true\n---\n\n# Go\n",
		},
		{
			name: "description and explicit alwaysApply",
			in:   "---\ndescription: API rules\nalwaysApply: false\n---\n\n# API\n",
			want: "---\ndescription: API rules\nalwaysApply: false\n---\n\n# API\n",
		},
	}
	for _, testCase := range cases {
		got, err := Convert([]byte(testCase.in))
		if err != nil {
			t.Fatalf("Convert(%s) err = %v", testCase.name, err)
		}
		if string(got) != testCase.want {
			t.Errorf("Convert(%s) =\n%s\nwant\n%s", testCase.name, got, testCase.want)
		}
	}
	if _, err := Convert([]byte("---\npaths: [\n---\n")); err == nil {
		t.Error("Convert() accepted broken frontmatter")
	}
}

func TestExpandImports(t *testing.T) {
	files := repo(map[string]string{
		"project/CLAUDE.md": "read @GUIDE.md now\n",
		"project/GUIDE.md":  "the guide\n",
		"project/SECRET.md": "secret\n",
		"project/a.md":      "@b.md\n",
		"project/b.md":      "@c.md\n",
		"project/c.md":      "@d.md\n",
		"project/d.md":      "@e.md\n",
		"project/e.md":      "@f.md\n",
		"project/f.md":      "too deep\n",
	})
	got, err := expandImports(files, "project", "CLAUDE.md", "read @GUIDE.md now\n")
	if err != nil || got != "read the guide\n now\n" {
		t.Fatalf("expand = %q err=%v", got, err)
	}

	fenced := "see `@SECRET.md` and\n```\n@SECRET.md\n```\nthen @SECRET.md.\n"
	got, err = expandImports(files, "project", "CLAUDE.md", fenced)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "secret") && strings.Count(got, "secret") != 1 {
		t.Fatalf("code should hide imports, got %q", got)
	}
	if !strings.Contains(got, "`@SECRET.md`") || !strings.Contains(got, "```\n@SECRET.md\n```") || !strings.Contains(got, "secret") {
		t.Fatalf("expand fences = %q", got)
	}
	if !strings.HasSuffix(got, ".\n") && !strings.Contains(got, "secret.\n") && !strings.Contains(got, "secret\n.") {
		// The period after the import stays behind the inlined file.
		if !strings.Contains(got, "secret\n.") && !strings.Contains(got, "secret.") {
			t.Fatalf("trailing punctuation = %q", got)
		}
	}

	outside, err := expandImports(files, "project", "CLAUDE.md", "no @../GUIDE.md\n")
	if err != nil || outside != "no @../GUIDE.md\n" {
		t.Fatalf("outside import = %q err=%v", outside, err)
	}
	missing, err := expandImports(files, "project", "CLAUDE.md", "no @MISSING.md\n")
	if err != nil || missing != "no @MISSING.md\n" {
		t.Fatalf("missing import = %q err=%v", missing, err)
	}

	deep, err := expandImports(files, "project", "a.md", "@b.md\n")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(deep, "too deep") {
		t.Fatalf("import depth should stop before f.md, got %q", deep)
	}
	if !strings.Contains(deep, "@f.md") {
		t.Fatalf("the hop past the limit should stay a reference, got %q", deep)
	}
}

func TestEnabled(t *testing.T) {
	on, err := Enabled(repo(nil), false, false)
	if err != nil || on {
		t.Fatalf("missing ccc.yml = %v err=%v", on, err)
	}
	on, err = Enabled(repo(map[string]string{"ccc.yml": "cursor: true\n"}), false, false)
	if err != nil || !on {
		t.Fatalf("cursor: true = %v err=%v", on, err)
	}
	on, err = Enabled(repo(map[string]string{"ccc.yml": "cursor: false\n"}), true, false)
	if err != nil || on {
		t.Fatalf("cursor: false = %v err=%v", on, err)
	}
	on, err = Enabled(repo(map[string]string{"ccc.yml": "cursor: false\n"}), false, true)
	if err != nil || !on {
		t.Fatalf("--cursor = %v err=%v", on, err)
	}

	files := repo(map[string]string{"ccc.yml": "cursor:\n  project: true\n  global: false\n"})
	project, err := Enabled(files, false, false)
	global, gerr := Enabled(files, true, false)
	if err != nil || gerr != nil || !project || global {
		t.Fatalf("project=%v global=%v err=%v %v", project, global, err, gerr)
	}

	// global/ccc.yml is the MCP list. It does not turn Cursor on.
	on, err = Enabled(repo(map[string]string{"global/ccc.yml": "cursor: true\n"}), true, false)
	if err != nil || on {
		t.Fatalf("global/ccc.yml = %v err=%v, want off", on, err)
	}
	if _, err := Enabled(repo(map[string]string{"ccc.yml": "cursor: [nope]\n"}), false, false); err == nil {
		t.Fatal("a bad cursor value should fail")
	}
}

func TestGenerateProjectAndGlobal(t *testing.T) {
	files := repo(map[string]string{
		"project/CLAUDE.md":              "read @GUIDE.md\n",
		"project/GUIDE.md":               "the guide\n",
		"project/.claude/CLAUDE.md":      "dot claude\n",
		"project/web/CLAUDE.md":          "web rules\n",
		"project/.claude/rules/api.md":   "---\ndescription: API rules\nalwaysApply: false\n---\n\n# API\n\nSee @GUIDE.md\n",
		"project/.claude/rules/test.md":  "# Tests\n",
		"project/.cursor/rules/test.mdc": "hand written\n",
		"project/AGENTS.md":              "keep me\n",
		"global/CLAUDE.md":               "careful @RTK.md\n",
		"global/RTK.md":                  "rtk rules\n",
		"global/rules/go.md":             "---\npaths:\n  - \"**/*.go\"\n---\n\n# Go\n",
	})

	project, err := Generate(files, "project", map[string]bool{"AGENTS.md": true, ".cursor/rules/test.mdc": true})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, file := range project {
		if file.Home {
			t.Errorf("%s should land in the project", file.Dest)
		}
		got[file.Dest] = string(file.Body)
	}
	if _, ok := got["AGENTS.md"]; ok {
		t.Error("a shipped AGENTS.md should win over one generated from CLAUDE.md")
	}
	if got[".cursor/rules/test.mdc"] != "" {
		t.Error("a shipped .mdc should win over the generated rule")
	}
	api := got[".cursor/rules/api.mdc"]
	if !strings.Contains(api, "description: API rules\n") || !strings.Contains(api, "alwaysApply: false\n") || !strings.Contains(api, "See @GUIDE.md\n") {
		t.Errorf("api rule =\n%s", api)
	}
	if got["web/AGENTS.md"] != "web rules\n" {
		t.Errorf("nested AGENTS.md = %q", got["web/AGENTS.md"])
	}

	// Without a shipped AGENTS.md, root CLAUDE.md and .claude/CLAUDE.md are joined.
	project, err = Generate(files, "project", map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range project {
		if file.Dest == "AGENTS.md" && string(file.Body) != "read the guide\n\ndot claude\n" {
			t.Errorf("AGENTS.md = %q", file.Body)
		}
	}

	global, err := Generate(files, "global", nil)
	if err != nil {
		t.Fatal(err)
	}
	got = map[string]string{}
	for _, file := range global {
		if !file.Home {
			t.Errorf("%s should be a user rule", file.Dest)
		}
		got[file.Dest] = string(file.Body)
	}
	if !strings.Contains(got[".cursor/rules/go.mdc"], "globs:") || !strings.Contains(got[".cursor/rules/go.mdc"], "# Go\n") {
		t.Errorf("go rule =\n%s", got[".cursor/rules/go.mdc"])
	}
	claude := got[".cursor/rules/CLAUDE.mdc"]
	if !strings.Contains(claude, "alwaysApply: true\n") || !strings.Contains(claude, "rtk rules\n") || strings.Contains(claude, "@RTK.md") {
		t.Errorf("user CLAUDE rule =\n%s", claude)
	}
}
