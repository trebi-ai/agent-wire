package agentwire

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// injTestWriteSkill creates one skill directory with a SKILL.md file.
func injTestWriteSkill(t *testing.T, name, body string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	return dir
}

// injTestPlainSkill creates one skill with the given name and description.
func injTestPlainSkill(t *testing.T, name, description string) string {
	t.Helper()
	return injTestWriteSkill(t, name, "---\nname: "+name+"\ndescription: "+description+"\n---\n# "+name+"\n")
}

// injTestSymlinkTo asserts that link is a symlink that resolves to target.
func injTestSymlinkTo(t *testing.T, link, target string) {
	t.Helper()
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat %s: %v", link, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink (mode %s)", link, info.Mode())
	}
	got, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatalf("resolve %s: %v", link, err)
	}
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("resolve %s: %v", target, err)
	}
	if got != want {
		t.Fatalf("%s resolves to %s, want %s", link, got, want)
	}
}

// TestSkillFrontmatterParser checks the YAML subset the SKILL.md files use.
func TestSkillFrontmatterParser(t *testing.T) {
	tests := []struct {
		name string
		text string
		want map[string]string
		// lenient skips the exact key-count check, for documents that carry a
		// key the parser records with an empty value (a nested mapping).
		lenient bool
	}{
		{
			name: "single line",
			text: "---\nname: my-skill\ndescription: A short description.\n---\nbody\n",
			want: map[string]string{"name": "my-skill", "description": "A short description."},
		},
		{
			name: "folded block",
			text: "---\nname: folded\ndescription: >\n  first line\n  second line\n---\nbody\n",
			want: map[string]string{"name": "folded", "description": "first line second line\n"},
		},
		{
			name: "literal block",
			text: "---\ndescription: |\n  line one\n  line two\nname: literal\n---\n",
			want: map[string]string{"name": "literal", "description": "line one\nline two\n"},
		},
		{
			name: "double quotes",
			text: "---\nname: \"quoted name\"\ndescription: \"say \\\"hi\\\"\"\n---\n",
			want: map[string]string{"name": "quoted name", "description": `say "hi"`},
		},
		{
			name: "single quotes",
			text: "---\nname: 'single quoted'\ndescription: 'it''s here'\n---\n",
			want: map[string]string{"name": "single quoted", "description": "it's here"},
		},
		{
			name: "trailing comment",
			text: "---\nname: my-skill # for the session\ndescription: plain\n---\n",
			want: map[string]string{"name": "my-skill", "description": "plain"},
		},
		{
			name:    "nested mapping",
			text:    "---\nname: nested\nmeta:\n  owner: team\n  tags:\n    - a\ndescription: after nested\n---\n",
			want:    map[string]string{"name": "nested", "description": "after nested"},
			lenient: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SkillFrontmatter(tt.text)
			if !tt.lenient && len(got) != len(tt.want) {
				t.Fatalf("SkillFrontmatter = %v, want %v", got, tt.want)
			}
			for k, want := range tt.want {
				if got[k] != want {
					t.Fatalf("SkillFrontmatter[%q] = %q, want %q", k, got[k], want)
				}
			}
		})
	}
	// A document with no frontmatter yields no keys.
	if got := SkillFrontmatter("# just a body\n"); len(got) != 0 {
		t.Fatalf("SkillFrontmatter without a block = %v, want empty", got)
	}
}

// TestSkillLoad checks name resolution and the missing-file error.
func TestSkillLoad(t *testing.T) {
	dir := injTestPlainSkill(t, "from-front", "the description")

	loaded, err := loadSkills([]Skill{{Dir: dir}})
	if err != nil {
		t.Fatalf("loadSkills: %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("loaded %d skills, want 1", len(loaded))
	}
	if loaded[0].Name != "from-front" {
		t.Fatalf("Name = %q, want from-front", loaded[0].Name)
	}
	if loaded[0].Description != "the description" {
		t.Fatalf("Description = %q", loaded[0].Description)
	}
	if loaded[0].Dir != dir {
		t.Fatalf("Dir = %q, want %q", loaded[0].Dir, dir)
	}

	overridden, err := loadSkills([]Skill{{Name: "explicit", Dir: dir}})
	if err != nil {
		t.Fatalf("loadSkills with explicit name: %v", err)
	}
	if overridden[0].Name != "explicit" {
		t.Fatalf("explicit Name = %q, want explicit", overridden[0].Name)
	}

	noName := injTestWriteSkill(t, "dir-name-wins", "---\ndescription: d\n---\n")
	fallback, err := loadSkills([]Skill{{Dir: noName}})
	if err != nil {
		t.Fatalf("loadSkills without a name: %v", err)
	}
	if fallback[0].Name != "dir-name-wins" {
		t.Fatalf("fallback Name = %q, want dir-name-wins", fallback[0].Name)
	}

	missing := filepath.Join(t.TempDir(), "no-skill-md")
	if err := os.MkdirAll(missing, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSkills([]Skill{{Dir: missing}}); err == nil {
		t.Fatal("loadSkills with no SKILL.md returned no error")
	} else if !strings.Contains(err.Error(), missing) {
		t.Fatalf("error %q does not name the directory %q", err, missing)
	}
}

// TestSkillStrategies checks the per-harness injection and the instruction
// index fallback.
func TestSkillStrategies(t *testing.T) {
	ctx := context.Background()
	first := injTestPlainSkill(t, "alpha", "first skill text")
	second := injTestPlainSkill(t, "beta", "second skill text")
	skills := []Skill{{Dir: first}, {Dir: second}}

	t.Run("claude plugin", func(t *testing.T) {
		rt := injTestRuntime(t)
		req := StartRequest{Harness: Claude, Binary: "/bin/sh", Skills: skills}
		l, err := rt.prepare(ctx, &req, false)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		defer l.cleanup()

		dir, ok := injTestArgValue(l.args, "--plugin-dir")
		if !ok {
			t.Fatalf("no --plugin-dir in %q", l.args)
		}
		meta := filepath.Join(dir, ".claude-plugin", "plugin.json")
		raw, err := os.ReadFile(meta)
		if err != nil {
			t.Fatalf("read %s: %v", meta, err)
		}
		var plugin struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &plugin); err != nil {
			t.Fatalf("plugin.json is not valid JSON: %v", err)
		}
		if plugin.Name == "" {
			t.Fatalf("plugin.json has no name: %s", raw)
		}
		injTestSymlinkTo(t, filepath.Join(dir, "skills", "alpha"), first)
		injTestSymlinkTo(t, filepath.Join(dir, "skills", "beta"), second)
		if l.instructions != "" {
			t.Fatalf("claude kept an instruction index: %q", l.instructions)
		}
	})

	bin := t.TempDir()
	stub(t, bin, "agent", "echo '--skill <path>'")
	// The home is optional: no harness gets a skill through it.
	for _, tt := range []struct {
		h     Harness
		check func(t *testing.T, l *launch)
	}{
		{Codex, func(t *testing.T, l *launch) {
			injTestSymlinkTo(t, filepath.Join(l.skillRoot, "alpha"), first)
			injTestSymlinkTo(t, filepath.Join(l.skillRoot, "beta"), second)
			if !slices.Contains(l.tmp, l.skillRoot) {
				t.Errorf("the skill root %s stays after the session", l.skillRoot)
			}
		}},
		{OpenCode, openCodeSkillCheck(first, second)},
		{OpenCode2, openCodeSkillCheck(first, second)},
		{Pi, func(t *testing.T, l *launch) {
			if !injTestArgPair(l.args, "--skill", first) || !injTestArgPair(l.args, "--skill", second) {
				t.Errorf("args = %q, want --skill for each skill", l.args)
			}
		}},
	} {
		for _, withHome := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s home=%v", tt.h, withHome), func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				t.Setenv("XDG_CACHE_HOME", t.TempDir())
				req := StartRequest{Harness: tt.h, Binary: filepath.Join(bin, "agent"), Skills: skills}
				if withHome {
					req.Home = t.TempDir()
				}
				l, err := injTestRuntime(t).prepare(ctx, &req, false)
				if err != nil {
					t.Fatalf("prepare: %v", err)
				}
				defer l.cleanup()
				tt.check(t, l)
				if l.instructions != "" {
					t.Errorf("the instructions keep an index: %q", l.instructions)
				}
				if withHome {
					if _, err := os.Lstat(filepath.Join(req.Home, "skills")); !os.IsNotExist(err) {
						t.Errorf("the home has a skills folder: %v", err)
					}
				}
			})
		}
	}

	t.Run("cursor index", func(t *testing.T) {
		req := StartRequest{Harness: Cursor, Binary: "/bin/sh", Skills: skills}
		l, err := injTestRuntime(t).prepare(ctx, &req, false)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		defer l.cleanup()
		for _, want := range []string{"alpha", "beta", "first skill text", "second skill text", filepath.Join(first, "SKILL.md")} {
			if !strings.Contains(l.instructions, want) {
				t.Errorf("index does not have %q: %q", want, l.instructions)
			}
		}
	})

	t.Run("index rule text", func(t *testing.T) {
		loaded, err := loadSkills(skills)
		if err != nil {
			t.Fatal(err)
		}
		index := skillIndex(Codex, loaded)
		if !strings.Contains(index, "SKILL.md") {
			t.Fatalf("index does not name the file: %q", index)
		}
		if !strings.Contains(index, "Read the file before you do a task") {
			t.Fatalf("index does not tell the agent to read it first: %q", index)
		}
	})
}

// openCodeSkillCheck checks the skill folder in the config content.
func openCodeSkillCheck(first, second string) func(*testing.T, *launch) {
	return func(t *testing.T, l *launch) {
		var cfg struct {
			Skills struct {
				Paths []string `json:"paths"`
			} `json:"skills"`
		}
		if err := json.Unmarshal([]byte(l.env["OPENCODE_CONFIG_CONTENT"]), &cfg); err != nil || len(cfg.Skills.Paths) != 1 {
			t.Fatalf("content %q: %v", l.env["OPENCODE_CONFIG_CONTENT"], err)
		}
		injTestSymlinkTo(t, filepath.Join(cfg.Skills.Paths[0], "alpha"), first)
		injTestSymlinkTo(t, filepath.Join(cfg.Skills.Paths[0], "beta"), second)
	}
}

// TestSkillSetDir checks that equal skill sets share one folder, also when
// two sessions make it at the same time.
func TestSkillSetDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	a, b := Skill{Dir: injTestPlainSkill(t, "a", "x")}, Skill{Dir: injTestPlainSkill(t, "b", "x")}
	rt := injTestRuntime(t)
	content := func(skills ...Skill) (string, error) {
		req := StartRequest{Harness: OpenCode, Binary: "/bin/sh", Skills: skills}
		l, err := rt.prepare(context.Background(), &req, false)
		if err != nil {
			return "", err
		}
		return l.env["OPENCODE_CONFIG_CONTENT"], nil
	}

	const sessions = 8
	got, errs := make([]string, sessions), make([]error, sessions)
	var wg sync.WaitGroup
	for i := range sessions {
		wg.Go(func() {
			if i%2 == 0 {
				got[i], errs[i] = content(a, b)
			} else {
				got[i], errs[i] = content(b, a)
			}
		})
	}
	wg.Wait()
	for i := range sessions {
		if errs[i] != nil || got[i] != got[0] {
			t.Fatalf("session %d: %q, %v, want %q", i, got[i], errs[i], got[0])
		}
	}
	other, err := content(a)
	if err != nil || other == got[0] {
		t.Fatalf("another set gives %q, %v", other, err)
	}
	var cfg struct {
		Skills struct{ Paths []string }
	}
	if err := json.Unmarshal([]byte(got[0]), &cfg); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadDir(filepath.Dir(cfg.Skills.Paths[0]))
	if err != nil || len(left) != 2 {
		t.Fatalf("the cache has %v, %v, want the two sets", left, err)
	}
}
