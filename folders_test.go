package agentwire

import (
	"path/filepath"
	"testing"
)

func TestSkillFolders(t *testing.T) {
	t.Parallel()
	for _, h := range Harnesses() {
		folders := SkillFolders(h)
		switch h {
		case Copilot, Gemini, Fake, Native:
			if folders != nil {
				t.Errorf("%s: folders = %+v, want nil", h, folders)
			}
			continue
		}
		if len(folders) == 0 {
			t.Errorf("%s: no skill folders", h)
			continue
		}
		if folders[0].Home == "" {
			t.Errorf("%s: own folder is not first: %+v", h, folders[0])
		}
		for _, f := range folders {
			n := 0
			if f.Home != "" {
				n++
			}
			if f.User != "" {
				n++
			}
			if f.Project != "" {
				n++
			}
			if n != 1 {
				t.Errorf("%s: folder %+v sets %d of Home, User, Project", h, f, n)
			}
		}
	}
	codex := SkillFolders(Codex)
	found := false
	for _, f := range codex {
		if f.User == ".agents/skills" {
			found = true
		}
	}
	if !found {
		t.Errorf("Codex folders = %+v, want User .agents/skills", codex)
	}
	omp := SkillFolders(OMP)
	for _, want := range []string{".claude/skills", ".agents/skills"} {
		found = false
		for _, f := range omp {
			if f.User == want && f.Shared {
				found = true
			}
		}
		if !found {
			t.Errorf("OMP folders = %+v, want shared User %s", omp, want)
		}
	}
	claude := SkillFolders(Claude)
	claude[0].Home = "changed"
	claude[1].Project = "changed"
	if again := SkillFolders(Claude); again[0].Home != "skills" || again[1].Project != ".claude/skills" {
		t.Errorf("SkillFolders shares its slice: %+v", again)
	}
}

func TestSkillFoldersShared(t *testing.T) {
	t.Parallel()
	const userHome = "/home/u"
	const repo = "/repo"
	seen := map[string]map[Harness]bool{}
	type entry struct {
		h Harness
		f SkillFolder
	}
	var all []entry
	for _, h := range Harnesses() {
		for _, f := range SkillFolders(h) {
			var path string
			switch {
			case f.Home != "":
				path = filepath.Join(UserConfigDir(h, userHome, nil), f.Home)
			case f.User != "":
				path = filepath.Join(userHome, f.User)
			case f.Project != "":
				path = filepath.Join(repo, f.Project)
			}
			if seen[path] == nil {
				seen[path] = map[Harness]bool{}
			}
			seen[path][h] = true
			all = append(all, entry{h: h, f: f})
		}
	}
	for _, e := range all {
		var path string
		switch {
		case e.f.Home != "":
			path = filepath.Join(UserConfigDir(e.h, userHome, nil), e.f.Home)
		case e.f.User != "":
			path = filepath.Join(userHome, e.f.User)
		case e.f.Project != "":
			path = filepath.Join(repo, e.f.Project)
		}
		n := len(seen[path])
		if e.f.Shared && n < 2 {
			t.Errorf("%s lists %s as shared, but %d harnesses read it", e.h, path, n)
		}
		if !e.f.Shared && n >= 2 {
			t.Errorf("%s lists %s as not shared, but %d harnesses read it", e.h, path, n)
		}
	}
}

func TestSkillDedup(t *testing.T) {
	t.Parallel()
	for _, h := range Harnesses() {
		if got, want := SkillDedup(h), h == OMP; got != want {
			t.Errorf("%s: SkillDedup = %v, want %v", h, got, want)
		}
	}
}

func TestUserConfigDir(t *testing.T) {
	const home = "/users/me"
	noEnv := func(string) string { return "" }
	cases := []struct {
		h    Harness
		env  map[string]string
		want string
	}{
		{Claude, nil, filepath.Join(home, ".claude")},
		{Codex, nil, filepath.Join(home, ".codex")},
		{Grok, nil, filepath.Join(home, ".grok")},
		{Pi, nil, filepath.Join(home, ".pi", "agent")},
		{OMP, nil, filepath.Join(home, ".omp", "agent")},
		{OpenCode, nil, filepath.Join(home, ".config", "opencode")},
		{OpenCode2, nil, filepath.Join(home, ".config", "opencode")},
		{Cursor, nil, filepath.Join(home, ".cursor")},
		{Fake, nil, ""},
		{Claude, map[string]string{"CLAUDE_CONFIG_DIR": "/x"}, "/x"},
		{Codex, map[string]string{"CODEX_HOME": "/x"}, "/x"},
		{Grok, map[string]string{"GROK_HOME": "/x"}, "/x"},
		{Pi, map[string]string{"PI_CODING_AGENT_DIR": "/x"}, "/x"},
		{OMP, map[string]string{"PI_CODING_AGENT_DIR": "/x"}, "/x"},
		{OpenCode, map[string]string{"XDG_CONFIG_HOME": "/c"}, "/c/opencode"},
		{Cursor, map[string]string{"CURSOR_CONFIG_DIR": "/x"}, "/x"},
	}
	for _, tc := range cases {
		getenv := noEnv
		if tc.env != nil {
			getenv = func(k string) string { return tc.env[k] }
		}
		if got := UserConfigDir(tc.h, home, getenv); got != tc.want {
			t.Errorf("%s %v = %q, want %q", tc.h, tc.env, got, tc.want)
		}
	}
	t.Setenv("CODEX_HOME", "/real")
	if got := UserConfigDir(Codex, home, nil); got != filepath.Join(home, ".codex") {
		t.Errorf("nil getenv read env: %q", got)
	}
}
