package agentwire

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// ownTestTree is a user home with a setup for each harness, and a repository.
type ownTestTree struct {
	home, repo, request string
}

func newOwnTestTree(t *testing.T) ownTestTree {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tree := ownTestTree{filepath.Join(root, "home"), filepath.Join(root, "repo"), filepath.Join(root, "mine")}
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{
		tree.request,
		filepath.Join(tree.home, ".agents/skills/plain"),
		filepath.Join(tree.home, ".agents/skills/group/nested"),
		filepath.Join(tree.home, ".agents/skills/linked"),
		filepath.Join(tree.home, ".agents/skills/same"),
		filepath.Join(tree.home, ".claude/skills/other"),
		filepath.Join(tree.home, ".config/opencode/skills/own"),
		filepath.Join(tree.repo, ".agents/skills/project"),
		filepath.Join(tree.repo, ".claude/skills/same"),
	} {
		write(filepath.Join(dir, "SKILL.md"), "---\nname: "+filepath.Base(dir)+"\ndescription: d\n---\n")
	}
	if err := os.Symlink(filepath.Join(tree.home, ".agents/skills/linked"), filepath.Join(tree.repo, ".agents/skills/linked")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(tree.home, ".config/opencode/opencode.jsonc"), `{
  // the servers of the user
  "mcp": {
    "wanted": {"type": "local", "command": ["user"]}, /* the request has it too */
    "user": {"type": "remote", "url": "https://example.test//x", "headers": {"Authorization": "secret"}},
  },
}`)
	write(filepath.Join(tree.home, ".omp/agent/rules/tone.md"), "x")
	write(filepath.Join(tree.repo, ".git"), "gitdir: x")
	write(filepath.Join(tree.repo, "sub/x"), "")

	t.Setenv("HOME", tree.home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("OPENCODE_CONFIG", "")
	return tree
}

// skillArgs lists the values of --skill.
func skillArgs(args []string) []string {
	var out []string
	for i, a := range args {
		if a == "--skill" {
			out = append(out, args[i+1])
		}
	}
	return out
}

// TestOwnSetup checks what each harness gets with OwnSetup.
func TestOwnSetup(t *testing.T) {
	all := OwnParts{Skills: true, MCP: true, Instructions: true}
	type launched struct {
		tree ownTestTree
		req  StartRequest
		*launch
	}
	openCode := func(t *testing.T, l launched) {
		var cfg struct {
			MCP        map[string]map[string]any `json:"mcp"`
			Skills     struct{ Paths []string }  `json:"skills"`
			Permission struct {
				Skill map[string]string `json:"skill"`
			} `json:"permission"`
		}
		if err := json.Unmarshal([]byte(l.env["OPENCODE_CONFIG_CONTENT"]), &cfg); err != nil {
			t.Fatal(err)
		}
		want := map[string]map[string]any{
			"wanted": {"type": "local", "command": []any{"request"}},
			"user":   {"type": "remote", "url": "https://example.test//x", "enabled": false},
		}
		if !reflect.DeepEqual(cfg.MCP, want) {
			t.Errorf("servers %v, want %v", cfg.MCP, want)
		}
		off := map[string]string{"plain": "deny", "nested": "deny", "other": "deny", "own": "deny"}
		if !reflect.DeepEqual(cfg.Permission.Skill, off) {
			t.Errorf("skills off %v, want %v", cfg.Permission.Skill, off)
		}
		// The user and the project both have "same" and "linked": the folders
		// of the project come again, before the skills of the request.
		project := []string{filepath.Join(l.tree.repo, ".claude/skills"), filepath.Join(l.tree.repo, ".agents/skills")}
		if p := cfg.Skills.Paths; len(p) != 3 || !slices.Equal(p[:2], project) {
			t.Errorf("skill paths %v, want %v and the request", p, project)
		}
		if fi, err := os.Stat(filepath.Join(l.req.Home, "AGENTS.md")); err != nil || fi.Size() != 0 {
			t.Errorf("AGENTS.md of the home: %v, %v, want an empty file", fi, err)
		}
	}
	for _, tt := range []struct {
		h     Harness
		parts OwnParts
		mode  PermissionMode
		check func(t *testing.T, l launched)
	}{
		{Claude, all, "", nil},
		{Cursor, OwnParts{}, "", nil},
		{Codex, all, "", func(t *testing.T, l launched) {
			skills := filepath.Join(l.tree.home, ".agents/skills")
			want := `skills.config=[{path="` + skills + `/group/nested/SKILL.md",enabled=false},{path="` +
				skills + `/plain/SKILL.md",enabled=false},{path="` + skills + `/same/SKILL.md",enabled=false}]`
			if !injTestArgPair(l.args, "-c", want) {
				t.Errorf("args %q, want -c %s", l.args, want)
			}
		}},
		{OpenCode, all, "", openCode},
		{OpenCode2, all, "", openCode},
		{Pi, all, PermissionAuto, func(t *testing.T, l launched) {
			want := []string{l.tree.request, filepath.Join(l.tree.repo, ".agents/skills")}
			if got := skillArgs(l.args); !slices.Contains(l.args, "--no-skills") || !slices.Equal(got, want) {
				t.Errorf("args %q, want --no-skills and the skills %q", l.args, want)
			}
		}},
		// pi does not trust the project, so its skills stay out.
		{Pi, all, PermissionAsk, func(t *testing.T, l launched) {
			if got, want := skillArgs(l.args), []string{l.tree.request}; !slices.Equal(got, want) {
				t.Errorf("skills %q, want %q", got, want)
			}
		}},
		{OMP, all, "", func(t *testing.T, l launched) {
			want := []string{l.tree.request, filepath.Join(l.tree.repo, ".claude/skills"), filepath.Join(l.tree.repo, ".agents/skills")}
			if got := skillArgs(l.args); !slices.Contains(l.args, "--no-skills") || !slices.Equal(got, want) {
				t.Errorf("args %q, want --no-skills and the skills %q", l.args, want)
			}
			path, _ := injTestArgValue(l.args, "--config")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var cfg struct {
				Off []string                       `json:"disabledExtensions"`
				MCP struct{ ACPServers *[]string } `json:"mcp"`
			}
			if err := json.Unmarshal(data, &cfg); err != nil {
				t.Fatal(err)
			}
			off := []string{"context-file:user:AGENTS.md", "context-file:user:CLAUDE.md", "rule:RULES", "rule:tone"}
			if !slices.Equal(cfg.Off, off) || cfg.MCP.ACPServers == nil || len(*cfg.MCP.ACPServers) != 0 {
				t.Errorf("overlay %s", data)
			}
			if !slices.Contains(l.tmp, filepath.Dir(path)) {
				t.Errorf("the overlay %s stays after the session", path)
			}
		}},
		{Grok, OwnParts{MCP: true, Instructions: true}, "", func(t *testing.T, l launched) {
			for _, key := range []string{"GROK_CLAUDE_MCPS_ENABLED", "GROK_CURSOR_MCPS_ENABLED", "GROK_CLAUDE_AGENTS_ENABLED", "GROK_CLAUDE_RULES_ENABLED"} {
				if l.env[key] != "false" {
					t.Errorf("%s = %q, want false", key, l.env[key])
				}
			}
		}},
	} {
		t.Run(string(tt.h)+string(tt.mode), func(t *testing.T) {
			tree := newOwnTestTree(t)
			bin := t.TempDir()
			stub(t, bin, "agent", "echo '--skill <path>'")
			req := StartRequest{
				Harness: tt.h, Binary: filepath.Join(bin, "agent"), Home: t.TempDir(), WorkingDir: filepath.Join(tree.repo, "sub"), OwnSetup: true,
				Permissions: PermissionPolicy{Mode: tt.mode},
				Skills:      []Skill{{Dir: tree.request}},
				MCPServers:  []MCPServer{{Name: "wanted", Command: "request"}},
			}
			if tt.h == OMP {
				req.Home = ""
			}
			l, err := injTestRuntime(t).prepare(t.Context(), &req, false)
			if err != nil {
				t.Fatal(err)
			}
			defer l.cleanup()
			if got := OwnSetupSupport(tt.h); got != tt.parts {
				t.Errorf("OwnSetupSupport = %+v, want %+v", got, tt.parts)
			}
			if tt.check != nil {
				tt.check(t, launched{tree, req, l})
			}

			if tt.h == OMP || tt.h == Cursor {
				return
			}
			req.Home = ""
			if _, err := injTestRuntime(t).prepare(t.Context(), &req, false); !errors.Is(err, ErrUnsupported) {
				t.Errorf("with no home: %v, want ErrUnsupported", err)
			}
		})
	}
}
