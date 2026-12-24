package agentwire

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUserMCPFile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		h      Harness
		ok     bool
		format string
		key    string
		shape  MCPShape
	}{
		{Claude, true, "json", "mcpServers", MCPShapeClaude},
		{Codex, true, "toml", "mcp_servers", MCPShapeCodex},
		{OpenCode, true, "json", "mcp", MCPShapeOpenCode},
		{OpenCode2, true, "json", "mcp", MCPShapeOpenCode},
		{Grok, true, "toml", "mcp_servers", MCPShapeCodex},
		{Cursor, true, "json", "mcpServers", MCPShapeClaude},
		{OMP, true, "json", "mcpServers", MCPShapeClaude},
		{Pi, false, "", "", ""},
		{Fake, false, "", "", ""},
	}
	for _, tc := range cases {
		f, ok := UserMCPFile(tc.h)
		if ok != tc.ok {
			t.Errorf("%s: ok = %v, want %v", tc.h, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if f.Format != tc.format || f.Key != tc.key || f.Shape != tc.shape {
			t.Errorf("%s: %+v, want format %s key %s shape %s", tc.h, f, tc.format, tc.key, tc.shape)
		}
	}
}

func TestAppMCPFile(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"darwin", "windows", "linux", ""} {
		f, ok := AppMCPFile(MCPAppClaudeDesktop, goos)
		if !ok || f.Home != "claude_desktop_config.json" || f.Format != "json" || f.Key != "mcpServers" {
			t.Errorf("%s: %+v %v", goos, f, ok)
		}
	}
	if _, ok := AppMCPFile("unknown", "darwin"); ok {
		t.Error("unknown app gave a file")
	}
}

func TestUserMCPPath(t *testing.T) {
	t.Parallel()
	const home = "/u"
	claude, _ := UserMCPFile(Claude)
	if got := UserMCPPath(claude, home, "darwin", nil); got != filepath.Join(home, ".claude.json") {
		t.Errorf("claude = %q", got)
	}
	env := func(k string) string {
		if k == "CLAUDE_CONFIG_DIR" {
			return "/cc"
		}
		return ""
	}
	if got := UserMCPPath(claude, home, "darwin", env); got != filepath.Join("/cc", ".claude.json") {
		t.Errorf("claude env = %q", got)
	}
	desktop, _ := AppMCPFile(MCPAppClaudeDesktop, "darwin")
	want := filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	if got := UserMCPPath(desktop, home, "darwin", nil); got != want {
		t.Errorf("desktop = %q, want %q", got, want)
	}
	codex, _ := UserMCPFile(Codex)
	codexEnv := func(k string) string {
		if k == "CODEX_HOME" {
			return "/x"
		}
		return ""
	}
	if got := UserMCPPath(codex, home, "darwin", codexEnv); got != filepath.Join("/x", "config.toml") {
		t.Errorf("codex = %q", got)
	}
	omp, _ := UserMCPFile(OMP)
	if got := UserMCPPath(omp, home, "darwin", nil); got != filepath.Join(home, ".omp", "agent", "mcp.json") {
		t.Errorf("omp = %q", got)
	}
	if got := UserMCPPath(UserMCP{}, home, "darwin", nil); got != "" {
		t.Errorf("empty = %q", got)
	}
}

func TestAppConfigDir(t *testing.T) {
	t.Parallel()
	if got := AppConfigDir(MCPAppClaudeDesktop, "/u", "darwin", nil); got != filepath.Join("/u", "Library", "Application Support", "Claude") {
		t.Errorf("darwin = %q", got)
	}
	if got := AppConfigDir(MCPAppClaudeDesktop, "/u", "windows", nil); got != filepath.Join("/u", "AppData", "Roaming", "Claude") {
		t.Errorf("windows = %q", got)
	}
	if got := AppConfigDir(MCPAppClaudeDesktop, "/u", "linux", nil); got != filepath.Join("/u", ".config", "Claude") {
		t.Errorf("linux = %q", got)
	}
	env := func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return "/c"
		}
		return ""
	}
	if got := AppConfigDir(MCPAppClaudeDesktop, "/u", "linux", env); got != filepath.Join("/c", "Claude") {
		t.Errorf("linux env = %q", got)
	}
}

func TestUserMCPServersJSON(t *testing.T) {
	t.Parallel()
	f, _ := UserMCPFile(Claude)
	in := `{
  "mcpServers": {
    "one": {"type": "stdio", "command": "/bin/one", "args": ["a", "b"], "env": {"K": "V"}},
    "two": {"type": "http", "url": "https://two.example/mcp", "headers": {"Authorization": "Bearer x"}},
    "three": {"command": "/bin/three"}
  },
  "other": true
}
`
	got, err := UserMCPServers(f, []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Name != "one" || got[1].Name != "two" || got[2].Name != "three" {
		t.Fatalf("servers = %+v", got)
	}
	if got[0].Command != "/bin/one" || !reflect.DeepEqual(got[0].Args, []string{"a", "b"}) || got[0].Env["K"] != "V" {
		t.Fatalf("one = %+v", got[0])
	}
	if got[1].URL != "https://two.example/mcp" || got[1].Headers["Authorization"] != "Bearer x" {
		t.Fatalf("two = %+v", got[1])
	}
	oc, _ := UserMCPFile(OpenCode)
	ocIn := `{"mcp":{"local":{"type":"local","command":["/bin/srv","serve"],"environment":{"A":"1"}},"remote":{"type":"remote","url":"https://x"}}}`
	got, err = UserMCPServers(oc, []byte(ocIn))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Command != "/bin/srv" || !reflect.DeepEqual(got[0].Args, []string{"serve"}) || got[0].Env["A"] != "1" {
		t.Fatalf("opencode = %+v", got)
	}
	if got[1].URL != "https://x" {
		t.Fatalf("opencode remote = %+v", got[1])
	}
	if _, err := UserMCPServers(f, []byte(`{"mcpServers": {`)); err == nil || !strings.Contains(err.Error(), "json") {
		t.Fatalf("bad json error = %v", err)
	}
	if _, err := UserMCPServers(UserMCP{}, []byte(`{}`)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("empty facts error = %v", err)
	}
}

func TestUserMCPServersForms(t *testing.T) {
	t.Parallel()
	codex, _ := UserMCPFile(Codex)
	opencode, _ := UserMCPFile(OpenCode)
	claude, _ := UserMCPFile(Claude)
	for _, tc := range []struct {
		name string
		file UserMCP
		in   string
		want []MCPServer
	}{
		{"codex tables in file order", codex, `model = "a"

[mcp_servers.b]
command = "/bin/b"
args = ["serve", "mcp"]

[mcp_servers.a]
url = "https://a.example/mcp"
http_headers = {Authorization = "Bearer a"}

[mcp_servers.a.env]
A = "1"
`, []MCPServer{
			{Name: "b", Command: "/bin/b", Args: []string{"serve", "mcp"}},
			{Name: "a", URL: "https://a.example/mcp", Headers: map[string]string{"Authorization": "Bearer a"}, Env: map[string]string{"A": "1"}},
		}},
		{"codex comments, long lists and quoted names", codex, `[mcp_servers."x.y"] # mine
command = "npx" # the runner
args = [
  "-y",
  "pkg#1", # the package
]
`, []MCPServer{{Name: "x.y", Command: "npx", Args: []string{"-y", "pkg#1"}}}},
		{"codex headers from the environment", codex, `[mcp_servers.a]
url = "https://a"
bearer_token_env_var = "TOKEN"
env_http_headers = { X-Org = "ORG" }
`, []MCPServer{{Name: "a", URL: "https://a", Headers: map[string]string{"Authorization": "Bearer ${TOKEN}", "X-Org": "${ORG}"}}}},
		{"codex disabled, and one bad entry", codex, `mcp_servers.bad = 1
[mcp_servers.off]
command = "a"
enabled = false
`, []MCPServer{{Name: "bad"}, {Name: "off", Command: "a", Disabled: true}}},
		{"opencode disabled", opencode, `{"mcp": {"a": {"type": "local", "command": ["a", "b"], "enabled": false}}}`,
			[]MCPServer{{Name: "a", Command: "a", Args: []string{"b"}, Disabled: true}}},
		{"claude disabled, and one bad entry", claude, `{"mcpServers": {"bad": "x", "off": {"command": "a", "disabled": true}}}`,
			[]MCPServer{{Name: "bad"}, {Name: "off", Command: "a", Disabled: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := UserMCPServers(tc.file, []byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("servers = %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestPlainJSON(t *testing.T) {
	t.Parallel()
	f, _ := UserMCPFile(OpenCode)
	in := []byte(`{
  // servers
  "mcp": {"a": {"type": "remote", "url": "https://a/*b",},}, /* end */
}`)
	if _, err := UserMCPServers(f, in); err == nil {
		t.Fatal("a file with comments gives no error")
	}
	got, err := UserMCPServers(f, PlainJSON(in))
	if err != nil || len(got) != 1 || got[0].URL != "https://a/*b" {
		t.Fatalf("servers = %+v, %v", got, err)
	}
}

func TestSetUserMCPKeepsBytes(t *testing.T) {
	t.Parallel()
	f, _ := UserMCPFile(Claude)
	var b strings.Builder
	b.WriteString("{\n")
	keys := []string{"zeta", "alpha", "mcpServers", "mid", "u", "q", "nested", "x1", "x2", "x3", "x4", "x5", "x6", "x7", "x8", "x9", "x10", "x11", "x12", "x13", "x14"}
	for i, k := range keys {
		b.WriteString("  ")
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteString(": ")
		switch k {
		case "mcpServers":
			b.WriteString(`{
    "keep": {"command": "/bin/keep"},
    "tool": {"command": "/bin/old"}
  }`)
		case "nested":
			b.WriteString(`{"z": 1, "a": {"ü": "é"}}`)
		default:
			b.WriteString(`"v`)
			b.WriteString(k)
			b.WriteString(`"`)
		}
		if i < len(keys)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	orig := []byte(b.String())
	servers := []MCPServer{
		{Name: "tool", Command: "/bin/tool", Args: []string{"mcp", "serve"}},
		{Name: "new", URL: "https://new.example/mcp", Headers: map[string]string{"X": "y"}},
	}
	out, err := SetUserMCP(f, orig, servers)
	if err != nil {
		t.Fatal(err)
	}
	members, _, _, err := scanJSONObject(orig)
	if err != nil {
		t.Fatal(err)
	}
	var origValStart, origValEnd int
	for _, m := range members {
		if m.Key == "mcpServers" {
			origValStart, origValEnd = m.ValStart, m.ValEnd
		}
	}
	newMembers, _, _, err := scanJSONObject(out)
	if err != nil {
		t.Fatal(err)
	}
	var newValStart, newValEnd int
	for _, m := range newMembers {
		if m.Key == "mcpServers" {
			newValStart, newValEnd = m.ValStart, m.ValEnd
		}
	}
	if !bytes.Equal(orig[:origValStart], out[:newValStart]) || !bytes.Equal(orig[origValEnd:], out[newValEnd:]) {
		t.Fatalf("bytes outside mcpServers changed:\n%s", out)
	}
	inner, _, _, err := scanJSONObject(out[newValStart:newValEnd])
	if err != nil {
		t.Fatal(err)
	}
	if len(inner) != 3 || inner[0].Key != "keep" || inner[1].Key != "tool" || inner[2].Key != "new" {
		t.Fatalf("server order = %+v", inner)
	}
	var entry map[string]any
	if err := json.Unmarshal(out[newValStart+inner[1].ValStart:newValStart+inner[1].ValEnd], &entry); err != nil {
		t.Fatal(err)
	}
	if entry["type"] != "stdio" || entry["command"] != "/bin/tool" {
		t.Fatalf("tool = %v", entry)
	}
	again, err := SetUserMCP(f, out, servers)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, again) {
		t.Fatalf("second call changed bytes:\n%s\n---\n%s", out, again)
	}
}

func TestDropUserMCP(t *testing.T) {
	t.Parallel()
	f, _ := UserMCPFile(Claude)
	in := []byte(`{
  "other": {"z": 1, "a": 2},
  "mcpServers": {
    "a": {"command": "/bin/a"},
    "b": {"command": "/bin/b"},
    "c": {"url": "https://c"}
  },
  "last": true
}
`)
	out, err := DropUserMCP(f, in, []string{"b"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := UserMCPServers(f, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "a" || got[1].Name != "c" {
		t.Fatalf("servers after drop = %+v", got)
	}
	if !bytes.Contains(out, []byte(`"other": {"z": 1, "a": 2}`)) || !bytes.Contains(out, []byte(`"last": true`)) {
		t.Fatalf("other bytes changed:\n%s", out)
	}
	unchanged, err := DropUserMCP(f, in, []string{"missing"})
	if err != nil || !bytes.Equal(unchanged, in) {
		t.Fatalf("drop missing changed bytes: %v\n%s", err, unchanged)
	}
	tomlF, _ := UserMCPFile(Grok)
	if _, err := DropUserMCP(tomlF, in, []string{"a"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("toml error = %v", err)
	}
	jsonc := []byte("{\n  // comment\n  \"mcpServers\": {}\n}\n")
	if _, err := DropUserMCP(f, jsonc, []string{"a"}); err == nil || !strings.Contains(err.Error(), "json") {
		t.Fatalf("jsonc error = %v", err)
	}
}

func TestSetUserMCPDesktopURL(t *testing.T) {
	t.Parallel()
	f, _ := AppMCPFile(MCPAppClaudeDesktop, "darwin")
	if _, err := SetUserMCP(f, []byte(`{}`), []MCPServer{{Name: "web", URL: "https://x"}}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("desktop url error = %v", err)
	}
	out, err := SetUserMCP(f, []byte(`{}`), []MCPServer{{Name: "local", Command: "/bin/x", Args: []string{"a"}}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := UserMCPServers(f, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Command != "/bin/x" || !reflect.DeepEqual(got[0].Args, []string{"a"}) {
		t.Fatalf("desktop servers = %+v", got)
	}
}

func TestMCPTables(t *testing.T) {
	t.Parallel()
	f, _ := UserMCPFile(Codex)
	servers := []MCPServer{
		{Name: "tool", Command: "/bin/tool", Args: []string{"mcp", "serve"}, Env: map[string]string{"TOKEN": "x"}},
		{Name: "web", URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer x"}},
	}
	want := "[mcp_servers.tool]\ncommand = \"/bin/tool\"\nargs = [\"mcp\", \"serve\"]\nenv = {\"TOKEN\" = \"x\"}\n\n" +
		"[mcp_servers.web]\nurl = \"https://example.com/mcp\"\nhttp_headers = {\"Authorization\" = \"Bearer x\"}\n"
	got, err := MCPTables(f, servers)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("tables = %q, want %q", got, want)
	}
	base := "[cli]\nauto_update = false\n"
	out, err := SetHomeMCP(Grok, []byte(base), servers)
	if err != nil {
		t.Fatal(err)
	}
	if wantOut := base + "\n" + want; string(out) != wantOut {
		t.Fatalf("grok output = %q, want %q", out, wantOut)
	}
	old := "[cli]\nauto_update = false\n\n[mcp_servers.tool]\nurl = \"http://old\"\n\n[mcp_servers.tool.env]\nA = \"1\"\n"
	out, err = SetHomeMCP(Grok, []byte(old), servers[:1])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "http://old") || strings.Contains(string(out), "A = \"1\"") {
		t.Fatalf("grok did not remove the old table: %q", out)
	}
	if !strings.Contains(string(out), "[mcp_servers.tool]\ncommand = \"/bin/tool\"") {
		t.Fatalf("grok output = %q", out)
	}
}
