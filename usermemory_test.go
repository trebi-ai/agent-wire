package agentwire

import (
	"path/filepath"
	"testing"
)

func TestUserMemoryFile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		h    Harness
		home string
	}{
		{Claude, "CLAUDE.md"},
		{Codex, "AGENTS.md"},
		{Grok, "AGENTS.md"},
		{OpenCode, "AGENTS.md"},
		{OpenCode2, "AGENTS.md"},
		{Pi, "AGENTS.md"},
		{OMP, "AGENTS.md"},
	}
	for _, tc := range cases {
		f, ok := UserMemoryFile(tc.h)
		if !ok || f.Home != tc.home || f.Format != "markdown" {
			t.Errorf("%s: %+v, %v; want home %s", tc.h, f, ok, tc.home)
		}
	}
	for _, h := range []Harness{Cursor, Copilot, Gemini, Fake} {
		if _, ok := UserMemoryFile(h); ok {
			t.Errorf("%s: has a file", h)
		}
	}
}

func TestUserMemoryPath(t *testing.T) {
	t.Parallel()
	const home = "/u"
	if got, ok := UserMemoryPath(Claude, home, nil); !ok || got != filepath.Join(home, ".claude", "CLAUDE.md") {
		t.Errorf("claude = %q, %v", got, ok)
	}
	env := map[string]string{
		"CLAUDE_CONFIG_DIR":   "/cc",
		"CODEX_HOME":          "/cx",
		"GROK_HOME":           "/gk",
		"PI_CODING_AGENT_DIR": "/pi",
		"XDG_CONFIG_HOME":     "/xdg",
	}
	getenv := func(k string) string { return env[k] }
	cases := []struct {
		h    Harness
		want string
	}{
		{Claude, "/cc/CLAUDE.md"},
		{Codex, "/cx/AGENTS.md"},
		{Grok, "/gk/AGENTS.md"},
		{OpenCode, "/xdg/opencode/AGENTS.md"},
		{OpenCode2, "/xdg/opencode/AGENTS.md"},
		{Pi, "/pi/AGENTS.md"},
		{OMP, "/pi/AGENTS.md"},
	}
	for _, tc := range cases {
		if got, ok := UserMemoryPath(tc.h, home, getenv); !ok || got != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.h, got, ok, tc.want)
		}
	}
	if got, ok := UserMemoryPath(Cursor, home, nil); ok || got != "" {
		t.Errorf("cursor = %q, %v", got, ok)
	}
	if _, ok := UserMemoryPath(Fake, home, nil); ok {
		t.Error("fake has a path")
	}
}

func TestUserMemoryMatchesHomeFiles(t *testing.T) {
	t.Parallel()
	const home = "/u"
	n := 0
	for _, h := range []Harness{Claude, Codex, Grok, OpenCode, Cursor, Pi} {
		for _, f := range HomeFiles(h) {
			if f.Key != "user_memory" {
				continue
			}
			n++
			want := filepath.Join(home, f.User)
			if got, ok := UserMemoryPath(h, home, nil); !ok || got != want {
				t.Errorf("%s: path %q, %v; home file %q", h, got, ok, want)
			}
			if f.Format != "markdown" {
				t.Errorf("%s: format %q", h, f.Format)
			}
		}
	}
	if n != 5 {
		t.Errorf("%d harnesses with a user_memory home file, want 5", n)
	}
}
