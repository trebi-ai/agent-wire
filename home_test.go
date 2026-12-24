package agentwire

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHomeFiles(t *testing.T) {
	t.Parallel()
	for _, h := range []Harness{Claude, Codex, Grok, OpenCode, OpenCode2, Cursor, Pi} {
		files := HomeFiles(h)
		if len(files) == 0 {
			t.Fatalf("%s: no home files", h)
		}
		seen := map[string]bool{}
		for _, f := range files {
			if f.Key == "" || f.Home == "" || f.User == "" {
				t.Errorf("%s: incomplete entry %+v", h, f)
			}
			if seen[f.Key] {
				t.Errorf("%s: key %s twice", h, f.Key)
			}
			seen[f.Key] = true
			if f.Kind == HomeKeys && f.Format == "" {
				t.Errorf("%s/%s: a keys entry needs a format", h, f.Key)
			}
		}
	}
	files := HomeFiles(Claude)
	files[3].Keys = append(files[3].Keys, "x")
	if slices.Contains(HomeFiles(Claude)[3].Keys, "x") {
		t.Error("HomeFiles shares its slices")
	}
	if HomeFiles(Fake) != nil {
		t.Error("fake has a home layout")
	}
}

func TestHomeKeysForCodexProvider(t *testing.T) {
	t.Parallel()
	prefs := homeEntry(t, Codex, "config_prefs")
	want := []string{"permission_mode", "auto_compact_threshold_percent", "model", "models.default"}
	if !slices.Equal(prefs.Keys, want) {
		t.Fatalf("config_prefs keys: %v", prefs.Keys)
	}
	for _, tc := range []struct{ name, user string }{
		{"no provider", "model = \"gpt-5.5\"\n\n[models]\ndefault = \"gpt-5.5\"\n"},
		{"no file", ""},
		{"openai", "model_provider = \"openai\"\nmodel = \"gpt-5.5\"\n"},
		{"openai and a comment", "model_provider = \"openai\" # the vendor\nmodel = \"gpt-5.5\"\n"},
	} {
		if got := HomeKeysFor(Codex, prefs, []byte(tc.user)); !slices.Equal(got, want) {
			t.Errorf("%s: keys %v, want %v", tc.name, got, want)
		}
	}
	wantService := []string{"permission_mode", "auto_compact_threshold_percent"}
	for _, tc := range []struct{ name, user string }{
		{"ZAI", "model_provider = \"ZAI\"\nmodel = \"glm-5.4\"\n\n[models]\ndefault = \"glm-5.4\"\n\n[model_providers.ZAI]\nname = \"ZAI\"\n"},
		{"literal string", "model_provider = 'ZAI'\nmodel = \"glm-5.4\"\n"},
		{"ZAI and a comment", "model_provider = \"ZAI\" # my service\nmodel = \"glm-5.4\"\n"},
		{"no model key", "model_provider = \"ZAI\"\n"},
	} {
		if got := HomeKeysFor(Codex, prefs, []byte(tc.user)); !slices.Equal(got, wantService) {
			t.Errorf("%s: keys %v, want %v", tc.name, got, wantService)
		}
	}
	got := HomeKeysFor(Codex, prefs, []byte("model_provider = \"ZAI\"\n"))
	got[0] = "changed"
	if !slices.Equal(prefs.Keys, want) {
		t.Fatalf("HomeKeysFor changed f.Keys: %v", prefs.Keys)
	}
	// Grok has the same keys, and its config names no service.
	grok := homeEntry(t, Grok, "config_prefs")
	if !slices.Equal(prefs.Keys, grok.Keys) {
		t.Fatalf("grok keys: %v", grok.Keys)
	}
	if got := HomeKeysFor(Grok, grok, []byte("model_provider = \"ZAI\"\nmodel = \"glm-5.4\"\n")); !slices.Equal(got, grok.Keys) {
		t.Errorf("grok: keys %v", got)
	}
	if got := HomeKeysFor(Codex, HomeFile{Key: "x"}, []byte("model_provider = \"ZAI\"\n")); got != nil {
		t.Errorf("an entry with no keys: %v", got)
	}
}

func homeEntry(t *testing.T, h Harness, key string) HomeFile {
	t.Helper()
	for _, f := range HomeFiles(h) {
		if f.Key == key {
			return f
		}
	}
	t.Fatalf("%s has no home file %s", h, key)
	return HomeFile{}
}

func TestSharesUserHome(t *testing.T) {
	t.Parallel()
	for _, h := range Harnesses() {
		if got, want := SharesUserHome(h), h == OMP; got != want {
			t.Errorf("SharesUserHome(%s) = %v, want %v", h, got, want)
		}
	}
	if LoginDir(OpenCode) != "data" || LoginDir(Claude) != "" {
		t.Fatal("wrong login dirs")
	}
}

func TestMergeKeysJSON(t *testing.T) {
	t.Parallel()
	own := []byte(`{"model":"a","keep":1,"hooks":{"x":1}}`)
	user := []byte(`{"model":"b","hooks":{"y":2},"statusLine":"s","extra":true}`)
	out, err := MergeKeys("json", own, user, nil, []string{"hooks", "statusLine"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if m["model"] != "b" || m["keep"] != float64(1) || m["extra"] != true || m["statusLine"] != nil {
		t.Fatalf("merge: %v", m)
	}
	if h := m["hooks"].(map[string]any); h["x"] != float64(1) {
		t.Fatalf("hooks changed: %v", m["hooks"])
	}
	out, err = MergeKeys("json", out, user, []string{"statusLine"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"statusLine": "s"`) {
		t.Fatalf("listed key: %s", out)
	}
	if _, err := MergeKeys("json", []byte("{"), user, nil, nil); err == nil {
		t.Fatal("bad own file: no error")
	}
}

func TestMergeKeysTOML(t *testing.T) {
	t.Parallel()
	own := "# own\nmodel = \"a\"\n\n[cli]\nauto_update = false\n"
	user := "model = \"b\"\nnotify = [\"x\"]\n\n[models]\ndefault = \"m\"\n"
	out, err := MergeKeys("toml", []byte(own), []byte(user), []string{"model", "models.default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := tomlValues(string(out))
	if got["model"] != `"b"` || got["models.default"] != `"m"` || got["cli.auto_update"] != "false" || got["notify"] != "" {
		t.Fatalf("merge: %q", out)
	}
	out, err = DropKeys("toml", out, []string{"models.default", "model"})
	if err != nil {
		t.Fatal(err)
	}
	if got := tomlValues(string(out)); got["model"] != "" || got["models.default"] != "" {
		t.Fatalf("drop: %q", out)
	}
}

func TestSetKeys(t *testing.T) {
	t.Parallel()
	out, err := SetKeys(".claude.json", []byte(`{"lastOnboardingVersion":"2"}`), HomeDefaults(Claude))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if m["hasCompletedOnboarding"] != true || m["lastOnboardingVersion"] != "2" {
		t.Fatalf("defaults: %v", m)
	}
	// A vendor can append a second [cli] table; the set folds it.
	in := "[cli]\ntheme = \"x\"\n\n[harness]\na = 1\n\n[cli]\nauto_update = true\n"
	out, err = SetKeys("config.toml", []byte(in), []HomeKey{
		{File: "config.toml", Key: "cli.auto_update", Value: false},
		{File: "config.toml", Key: "compat.claude.hooks", Value: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), "[cli]") != 1 {
		t.Fatalf("no fold: %q", out)
	}
	got := tomlValues(string(out))
	if got["cli.auto_update"] != "false" || got["cli.theme"] != `"x"` || got["harness.a"] != "1" || got["compat.claude.hooks"] != "false" {
		t.Fatalf("set: %q", out)
	}
	if _, err := SetKeys("x.yaml", nil, nil); err == nil {
		t.Fatal("yaml: no error")
	}
}

func TestSetHomeMCP(t *testing.T) {
	t.Parallel()
	servers := []MCPServer{{Name: "tool", Command: "/bin/tool", Args: []string{"mcp", "serve"}}}
	out, err := SetHomeMCP(Claude, []byte(`{"mcpServers":{"other":{"command":"o"}},"x":1}`), servers)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
		X          int                       `json:"x"`
	}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if m.X != 1 || m.MCPServers["other"] == nil || m.MCPServers["tool"]["type"] != "stdio" || m.MCPServers["tool"]["command"] != "/bin/tool" {
		t.Fatalf("claude: %s", out)
	}
	toml := "[mcp_servers.tool]\nurl = \"http://old\"\n\n[mcp_servers.tool.env]\nA = \"1\"\n\n[cli]\nauto_update = false\n"
	out, err = SetHomeMCP(Grok, []byte(toml), servers)
	if err != nil {
		t.Fatal(err)
	}
	got := tomlValues(string(out))
	if got["mcp_servers.tool.command"] != `"/bin/tool"` || got["mcp_servers.tool.url"] != "" || got["mcp_servers.tool.env.A"] != "" || got["cli.auto_update"] != "false" {
		t.Fatalf("grok: %q", out)
	}
	if HomeMCPFile(Grok) != "config.toml" {
		t.Fatal("grok MCP file")
	}
	if _, err := SetHomeMCP(Pi, nil, servers); err == nil {
		t.Fatal("pi: no error")
	}
}

func TestSetHomeTrust(t *testing.T) {
	t.Parallel()
	in := `{"projects":{"/a":{"allowedTools":["x"]},"/b":{"hasTrustDialogAccepted":false}},"y":2}`
	out, err := SetHomeTrust(Claude, []byte(in), []string{"/a", "/b", "/c", ""})
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Projects map[string]struct {
			Trusted bool     `json:"hasTrustDialogAccepted"`
			Tools   []string `json:"allowedTools"`
		} `json:"projects"`
		Y int `json:"y"`
	}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if m.Y != 2 || len(m.Projects) != 3 || len(m.Projects["/a"].Tools) != 1 {
		t.Fatalf("other keys: %s", out)
	}
	for _, d := range []string{"/a", "/b", "/c"} {
		if !m.Projects[d].Trusted {
			t.Fatalf("%s not trusted: %s", d, out)
		}
	}
	if out, err := SetHomeTrust(Claude, nil, []string{"/d"}); err != nil || !strings.Contains(string(out), `"/d"`) {
		t.Fatalf("empty file: %s %v", out, err)
	}
	if HomeTrustFile(Claude) != ".claude.json" || HomeTrustFile(Codex) != "" {
		t.Fatal("trust file")
	}
	if _, err := SetHomeTrust(Codex, nil, []string{"/a"}); err == nil {
		t.Fatal("codex: no error")
	}
}

func TestSessionFiles(t *testing.T) {
	home := t.TempDir()
	id := "56fc5395-9134-4a60-9bfb-6d2048569e1c"
	mk := func(p string, dir bool) {
		p = filepath.Join(home, p)
		if dir {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			return
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mk("projects/-Users-me-repo/"+id+".jsonl", false)
	mk("projects/-Users-me-repo/"+id+"/subagents", true)
	mk("session-env/"+id, true)
	mk("file-history/"+id, true)
	mk("projects/-Users-me-repo/other.jsonl", false)
	mk("session-env/other", true)

	got := SessionFiles(Claude, home, id)
	if len(got) != 4 {
		t.Fatalf("SessionFiles = %v, want 4 paths", got)
	}
	for _, p := range got {
		if !strings.Contains(p, id) {
			t.Errorf("path %s is not of the session", p)
		}
	}
	for _, bad := range []string{"", "*", "../x", "a/b", "..", "x?"} {
		if got := SessionFiles(Claude, home, bad); len(got) != 0 {
			t.Errorf("SessionFiles(%q) = %v, want none", bad, got)
		}
	}
	if got := SessionFiles(Codex, home, id); len(got) != 0 {
		t.Errorf("Codex = %v, want none", got)
	}
}
