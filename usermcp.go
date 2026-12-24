package agentwire

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// MCPApp names a desktop app that has a user MCP file but is not a harness
// the library drives.
type MCPApp string

// MCPAppClaudeDesktop is the Claude Desktop app.
const MCPAppClaudeDesktop MCPApp = "claude-desktop"

// MCPShape names the value form of one MCP server entry in a user file.
type MCPShape string

const (
	MCPShapeClaude        MCPShape = "claude"
	MCPShapeClaudeDesktop MCPShape = "claude-desktop"
	MCPShapeCodex         MCPShape = "codex"
	MCPShapeOpenCode      MCPShape = "opencode"
)

// UserMCP is the user MCP file of one harness or desktop app.
type UserMCP struct {
	App    string   `json:"app"`
	Home   string   `json:"home,omitempty"`
	User   string   `json:"user,omitempty"`
	Format string   `json:"format"`
	Key    string   `json:"key"`
	Shape  MCPShape `json:"shape"`
}

// UserMCPFile gives the file where h keeps the MCP servers of the user.
// OMP keeps one in <config>/mcp.json. The mcp.json of pi is not covered. A
// harness with no file gives false.
func UserMCPFile(h Harness) (UserMCP, bool) {
	switch h {
	case Claude:
		return UserMCP{App: string(Claude), User: ".claude.json", Format: "json", Key: "mcpServers", Shape: MCPShapeClaude}, true
	case Codex:
		return UserMCP{App: string(Codex), Home: "config.toml", Format: "toml", Key: "mcp_servers", Shape: MCPShapeCodex}, true
	case OpenCode, OpenCode2:
		return UserMCP{App: string(h), Home: "opencode.json", Format: "json", Key: "mcp", Shape: MCPShapeOpenCode}, true
	case Grok:
		return UserMCP{App: string(Grok), Home: "config.toml", Format: "toml", Key: "mcp_servers", Shape: MCPShapeCodex}, true
	case Cursor:
		return UserMCP{App: string(Cursor), Home: "mcp.json", Format: "json", Key: "mcpServers", Shape: MCPShapeClaude}, true
	case OMP:
		return UserMCP{App: string(OMP), Home: "mcp.json", Format: "json", Key: "mcpServers", Shape: MCPShapeClaude}, true
	}
	return UserMCP{}, false
}

// AppMCPFile gives the user MCP file of a desktop app for goos. An empty
// goos means runtime.GOOS.
func AppMCPFile(a MCPApp, goos string) (UserMCP, bool) {
	_ = defaultGOOS(goos)
	if a == MCPAppClaudeDesktop {
		return UserMCP{App: string(a), Home: "claude_desktop_config.json", Format: "json", Key: "mcpServers", Shape: MCPShapeClaudeDesktop}, true
	}
	return UserMCP{}, false
}

// AppConfigDir gives the config folder of a desktop app for the user.
func AppConfigDir(a MCPApp, userHome, goos string, getenv func(string) string) string {
	if a != MCPAppClaudeDesktop {
		return ""
	}
	env := func(key string) string {
		if getenv == nil {
			return ""
		}
		return getenv(key)
	}
	switch defaultGOOS(goos) {
	case "darwin":
		return filepath.Join(userHome, "Library", "Application Support", "Claude")
	case "windows":
		base := env("APPDATA")
		if base == "" {
			base = filepath.Join(userHome, "AppData", "Roaming")
		}
		return filepath.Join(base, "Claude")
	default:
		base := env("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(userHome, ".config")
		}
		return filepath.Join(base, "Claude")
	}
}

// UserMCPPath gives the absolute path of the user MCP file f. Claude uses
// <CLAUDE_CONFIG_DIR>/.claude.json when getenv gives CLAUDE_CONFIG_DIR, else
// <userHome>/.claude.json. A Home file is below UserConfigDir or
// AppConfigDir. A User file is below userHome.
func UserMCPPath(f UserMCP, userHome, goos string, getenv func(string) string) string {
	if f.Format == "" && f.Key == "" && f.Home == "" && f.User == "" {
		return ""
	}
	env := func(key string) string {
		if getenv == nil {
			return ""
		}
		return getenv(key)
	}
	if f.App == string(Claude) {
		if d := env("CLAUDE_CONFIG_DIR"); d != "" {
			return filepath.Join(d, ".claude.json")
		}
	}
	if f.Home != "" {
		var dir string
		if f.App == string(MCPAppClaudeDesktop) {
			dir = AppConfigDir(MCPAppClaudeDesktop, userHome, goos, getenv)
		} else {
			dir = UserConfigDir(Harness(f.App), userHome, getenv)
		}
		if dir == "" {
			return ""
		}
		return filepath.Join(dir, f.Home)
	}
	if f.User != "" {
		return filepath.Join(userHome, f.User)
	}
	return ""
}

// UserMCPServers reads the servers of the file content, in file order. An
// entry that is not an object gives a server with only a name. A JSON file with
// comments is an error, because SetUserMCP cannot change it. Use PlainJSON to
// read one.
func UserMCPServers(f UserMCP, data []byte) ([]MCPServer, error) {
	if f.Format == "" || f.Key == "" {
		return nil, fmt.Errorf("%w: empty MCP file facts", ErrUnsupported)
	}
	switch f.Format {
	case "json":
		return userMCPServersJSON(f, data)
	case "toml":
		return userMCPServersTOML(f, data)
	}
	return nil, fmt.Errorf("%w: MCP file format %q", ErrUnsupported, f.Format)
}

func userMCPServersJSON(f UserMCP, data []byte) ([]MCPServer, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("agentwire: json MCP file: invalid JSON")
	}
	members, _, _, err := scanJSONObject(data)
	if err != nil {
		return nil, fmt.Errorf("agentwire: json MCP file: %w", err)
	}
	var raw []byte
	found := false
	for _, m := range members {
		if m.Key == f.Key {
			raw = data[m.ValStart:m.ValEnd]
			found = true
			break
		}
	}
	if !found {
		return nil, nil
	}
	if len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' {
		return nil, fmt.Errorf("agentwire: json MCP file: %s is not an object", f.Key)
	}
	servers, _, _, err := scanJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("agentwire: json MCP file: %w", err)
	}
	out := make([]MCPServer, 0, len(servers))
	for _, m := range servers {
		var value any
		if err := json.Unmarshal(raw[m.ValStart:m.ValEnd], &value); err != nil {
			return nil, fmt.Errorf("agentwire: json MCP file: server %s: %w", m.Key, err)
		}
		entry, _ := value.(map[string]any)
		out = append(out, mcpServerFromEntry(f.Shape, m.Key, entry))
	}
	return out, nil
}

func mcpServerFromEntry(shape MCPShape, name string, entry map[string]any) MCPServer {
	s := MCPServer{Name: name, Disabled: entry["enabled"] == false || entry["disabled"] == true}
	if shape == MCPShapeOpenCode {
		if str(entry["type"]) == "remote" || str(entry["url"]) != "" {
			s.URL = str(entry["url"])
			s.Headers = stringMapAny(entry["headers"])
			return s
		}
		cmd := stringSliceAny(entry["command"])
		if len(cmd) > 0 {
			s.Command = cmd[0]
			s.Args = cmd[1:]
		}
		s.Env = firstStringMap(entry["environment"], entry["env"])
		return s
	}
	if str(entry["url"]) != "" || str(entry["type"]) == "http" {
		s.URL = str(entry["url"])
		s.Headers = stringMapAny(entry["headers"])
		return s
	}
	s.Command = str(entry["command"])
	s.Args = stringSliceAny(entry["args"])
	s.Env = stringMapAny(entry["env"])
	return s
}

func userMCPServersTOML(f UserMCP, data []byte) ([]MCPServer, error) {
	var file map[string]any
	md, err := toml.Decode(string(data), &file)
	if err != nil {
		return nil, fmt.Errorf("agentwire: toml MCP file: %w", err)
	}
	entries, _ := file[f.Key].(map[string]any)
	var out []MCPServer
	seen := map[string]bool{}
	for _, key := range md.Keys() {
		if len(key) < 2 || key[0] != f.Key || seen[key[1]] {
			continue
		}
		seen[key[1]] = true
		entry, _ := entries[key[1]].(map[string]any)
		out = append(out, codexServerFromEntry(key[1], entry))
	}
	return out, nil
}

// codexServerFromEntry gives a header that Codex reads from an environment
// variable as "${NAME}".
func codexServerFromEntry(name string, entry map[string]any) MCPServer {
	s := MCPServer{
		Name: name, Command: str(entry["command"]), Args: stringSliceAny(entry["args"]), Env: stringMapAny(entry["env"]),
		URL: str(entry["url"]), Headers: stringMapAny(entry["http_headers"]), Disabled: entry["enabled"] == false,
	}
	fromEnv := stringMapAny(entry["env_http_headers"])
	token := str(entry["bearer_token_env_var"])
	if s.Headers == nil && (len(fromEnv) > 0 || token != "") {
		s.Headers = map[string]string{}
	}
	for header, env := range fromEnv {
		s.Headers[header] = "${" + env + "}"
	}
	if token != "" {
		s.Headers["Authorization"] = "Bearer ${" + token + "}"
	}
	return s
}

func stringMapAny(v any) map[string]string {
	m, _ := v.(map[string]any)
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, val := range m {
		if s, ok := val.(string); ok {
			out[k] = s
		}
	}
	return out
}

func stringSliceAny(v any) []string {
	list, _ := v.([]any)
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func firstStringMap(vals ...any) map[string]string {
	for _, v := range vals {
		if m := stringMapAny(v); len(m) > 0 {
			return m
		}
	}
	return nil
}

type claudeUserMCPEntry struct {
	Type    string            `json:"type"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

type claudeDesktopMCPEntry struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type openCodeUserMCPEntry struct {
	Type        string            `json:"type"`
	Command     []string          `json:"command,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
}

func encodeUserMCPServer(shape MCPShape, s MCPServer) ([]byte, bool, error) {
	var v any
	switch shape {
	case MCPShapeClaude:
		switch {
		case s.URL != "":
			v = claudeUserMCPEntry{Type: "http", URL: s.URL, Headers: s.Headers}
		case s.Command != "":
			v = claudeUserMCPEntry{Type: "stdio", Command: s.Command, Args: s.Args, Env: s.Env}
		default:
			return nil, false, nil
		}
	case MCPShapeClaudeDesktop:
		if s.URL != "" {
			return nil, false, fmt.Errorf("%w: URL MCP server in the claude-desktop shape", ErrUnsupported)
		}
		if s.Command == "" {
			return nil, false, nil
		}
		v = claudeDesktopMCPEntry{Command: s.Command, Args: s.Args, Env: s.Env}
	case MCPShapeOpenCode:
		switch {
		case s.URL != "":
			v = openCodeUserMCPEntry{Type: "remote", URL: s.URL, Headers: s.Headers}
		case s.Command != "":
			v = openCodeUserMCPEntry{
				Type:        "local",
				Command:     append([]string{s.Command}, s.Args...),
				Environment: s.Env,
			}
		default:
			return nil, false, nil
		}
	case MCPShapeCodex:
		return nil, false, fmt.Errorf("%w: codex MCP file uses tables", ErrUnsupported)
	default:
		return nil, false, fmt.Errorf("%w: MCP shape %q", ErrUnsupported, shape)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, false, err
	}
	return b, true, nil
}

// SetUserMCP writes servers into a JSON user MCP file and gives the new
// content. It edits only the members of f.Key: a server of the same name
// gets the new value at its old place, and a new server goes last. All other
// bytes of the file stay as they are.
func SetUserMCP(f UserMCP, data []byte, servers []MCPServer) ([]byte, error) {
	if err := checkUserMCP(f); err != nil {
		return nil, err
	}
	if f.Format != "json" {
		return nil, fmt.Errorf("%w: %s MCP file (use MCPTables)", ErrUnsupported, f.Format)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("agentwire: json MCP file: invalid JSON")
	}
	set := map[string][]byte{}
	var order []string
	for _, s := range servers {
		if s.Name == "" {
			continue
		}
		b, ok, err := encodeUserMCPServer(f.Shape, s)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if _, exists := set[s.Name]; !exists {
			order = append(order, s.Name)
		}
		set[s.Name] = b
	}
	inner := []byte("{}")
	members, _, _, err := scanJSONObject(data)
	if err != nil {
		return nil, fmt.Errorf("agentwire: json MCP file: %w", err)
	}
	for _, m := range members {
		if m.Key != f.Key {
			continue
		}
		raw := data[m.ValStart:m.ValEnd]
		if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '{' {
			inner = raw
		}
		break
	}
	if len(bytes.TrimSpace(inner)) == 0 || bytes.TrimSpace(inner)[0] != '{' {
		inner = []byte("{}")
	}
	edited, err := editJSONObject(inner, set, order, nil)
	if err != nil {
		return nil, fmt.Errorf("agentwire: json MCP file: %w", err)
	}
	out, err := editJSONObject(data, map[string][]byte{f.Key: edited}, []string{f.Key}, nil)
	if err != nil {
		return nil, fmt.Errorf("agentwire: json MCP file: %w", err)
	}
	return out, nil
}

// DropUserMCP removes the named servers from a JSON user MCP file with the
// same byte rules as SetUserMCP.
func DropUserMCP(f UserMCP, data []byte, names []string) ([]byte, error) {
	if err := checkUserMCP(f); err != nil {
		return nil, err
	}
	if f.Format != "json" {
		return nil, fmt.Errorf("%w: %s MCP file", ErrUnsupported, f.Format)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return data, nil
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("agentwire: json MCP file: invalid JSON")
	}
	drop := map[string]bool{}
	for _, name := range names {
		drop[name] = true
	}
	members, _, _, err := scanJSONObject(data)
	if err != nil {
		return nil, fmt.Errorf("agentwire: json MCP file: %w", err)
	}
	for _, m := range members {
		if m.Key != f.Key {
			continue
		}
		raw := data[m.ValStart:m.ValEnd]
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return nil, fmt.Errorf("agentwire: json MCP file: %s is not an object", f.Key)
		}
		edited, err := editJSONObject(raw, nil, nil, drop)
		if err != nil {
			return nil, fmt.Errorf("agentwire: json MCP file: %w", err)
		}
		out, err := editJSONObject(data, map[string][]byte{f.Key: edited}, nil, nil)
		if err != nil {
			return nil, fmt.Errorf("agentwire: json MCP file: %w", err)
		}
		return out, nil
	}
	return data, nil
}

func checkUserMCP(f UserMCP) error {
	if f.Format == "" || f.Key == "" || f.Shape == "" {
		return fmt.Errorf("%w: incomplete MCP file facts", ErrUnsupported)
	}
	return nil
}

// MCPTables renders the [mcp_servers.<name>] tables of a TOML user MCP file.
func MCPTables(f UserMCP, servers []MCPServer) (string, error) {
	if f.Format != "toml" {
		return "", fmt.Errorf("%w: %s MCP file", ErrUnsupported, f.Format)
	}
	key := f.Key
	if key == "" {
		key = "mcp_servers"
	}
	var b strings.Builder
	for _, s := range servers {
		if s.Name == "" {
			continue
		}
		var block strings.Builder
		block.WriteString("[" + key + "." + s.Name + "]\n")
		switch {
		case s.URL != "":
			block.WriteString("url = " + tomlString(s.URL) + "\n")
			if len(s.Headers) > 0 {
				block.WriteString("http_headers = " + tomlStringTable(s.Headers) + "\n")
			}
		case s.Command != "":
			block.WriteString("command = " + tomlString(s.Command) + "\n")
			if len(s.Args) > 0 {
				block.WriteString("args = " + tomlStringList(s.Args) + "\n")
			}
			if len(s.Env) > 0 {
				block.WriteString("env = " + tomlStringTable(s.Env) + "\n")
			}
		default:
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(block.String())
	}
	return b.String(), nil
}

// parseTOMLString reads a TOML basic or literal string.
func parseTOMLString(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.HasPrefix(raw, `"`) {
		var s string
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			return "", err
		}
		return s, nil
	}
	if strings.HasPrefix(raw, "'") {
		if len(raw) < 2 || !strings.HasSuffix(raw, "'") {
			return "", fmt.Errorf("bad TOML string")
		}
		return raw[1 : len(raw)-1], nil
	}
	return raw, nil
}

type jsonMember struct {
	Key      string
	KeyStart int
	KeyEnd   int
	ValStart int
	ValEnd   int
}

func isJSONWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) && isJSONWS(b[i]) {
		i++
	}
	return i
}

func scanJSONString(b []byte, i int) (string, int, error) {
	if i >= len(b) || b[i] != '"' {
		return "", i, fmt.Errorf("expected JSON string")
	}
	start := i
	i++
	for i < len(b) {
		switch b[i] {
		case '\\':
			i += 2
			continue
		case '"':
			var s string
			if err := json.Unmarshal(b[start:i+1], &s); err != nil {
				return "", i, err
			}
			return s, i + 1, nil
		}
		i++
	}
	return "", i, fmt.Errorf("unterminated JSON string")
}

func scanJSONValue(b []byte, i int) (int, error) {
	if i >= len(b) {
		return i, fmt.Errorf("missing JSON value")
	}
	if b[i] == '"' {
		_, end, err := scanJSONString(b, i)
		return end, err
	}
	if b[i] == '{' || b[i] == '[' {
		depth := 0
		for i < len(b) {
			switch b[i] {
			case '"':
				_, end, err := scanJSONString(b, i)
				if err != nil {
					return i, err
				}
				i = end
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, nil
				}
			}
			i++
		}
		return i, fmt.Errorf("unterminated JSON value")
	}
	start := i
	for i < len(b) && !isJSONWS(b[i]) && b[i] != ',' && b[i] != '}' && b[i] != ']' {
		i++
	}
	if i == start {
		return i, fmt.Errorf("invalid JSON value")
	}
	return i, nil
}

func scanJSONObject(data []byte) ([]jsonMember, int, int, error) {
	i := skipJSONWS(data, 0)
	if i >= len(data) || data[i] != '{' {
		return nil, 0, 0, fmt.Errorf("not a JSON object")
	}
	open := i
	i++
	var members []jsonMember
	for {
		i = skipJSONWS(data, i)
		if i < len(data) && data[i] == '}' {
			return members, open, i, nil
		}
		if len(members) > 0 {
			if i >= len(data) || data[i] != ',' {
				return nil, open, 0, fmt.Errorf("expected comma in JSON object")
			}
			i = skipJSONWS(data, i+1)
		}
		keyStart := i
		key, keyEnd, err := scanJSONString(data, i)
		if err != nil {
			return nil, open, 0, err
		}
		i = skipJSONWS(data, keyEnd)
		if i >= len(data) || data[i] != ':' {
			return nil, open, 0, fmt.Errorf("expected colon after JSON key %q", key)
		}
		i = skipJSONWS(data, i+1)
		valStart := i
		valEnd, err := scanJSONValue(data, i)
		if err != nil {
			return nil, open, 0, err
		}
		members = append(members, jsonMember{Key: key, KeyStart: keyStart, KeyEnd: keyEnd, ValStart: valStart, ValEnd: valEnd})
		i = valEnd
	}
}

// editJSONObject replaces, drops, and appends members of one JSON object. It
// keeps the bytes of the other members and the surrounding file text.
func editJSONObject(raw []byte, set map[string][]byte, order []string, drop map[string]bool) ([]byte, error) {
	if !json.Valid(raw) {
		return nil, fmt.Errorf("invalid JSON")
	}
	members, open, close, err := scanJSONObject(raw)
	if err != nil {
		return nil, err
	}
	multiline := bytes.IndexByte(raw[open+1:close], '\n') >= 0
	indent := "  "
	if len(members) > 0 {
		if ls := bytes.LastIndexByte(raw[:members[0].KeyStart], '\n'); ls >= 0 {
			if ws := raw[ls+1 : members[0].KeyStart]; len(ws) > 0 {
				allWS := true
				for _, c := range ws {
					if !isJSONWS(c) {
						allWS = false
						break
					}
				}
				if allWS {
					indent = string(ws)
				}
			}
		}
	}
	tailStart := close
	for tailStart > open+1 && isJSONWS(raw[tailStart-1]) {
		tailStart--
	}
	tail := raw[tailStart:close]
	lead := []byte(nil)
	if len(members) > 0 {
		lead = raw[open+1 : members[0].KeyStart]
	}
	origIndex := make(map[string]int, len(members))
	for i, m := range members {
		origIndex[m.Key] = i
	}
	inOrder := map[string]bool{}
	for _, k := range order {
		inOrder[k] = true
	}
	newGap := ""
	if multiline {
		newGap = "\n" + indent
	}
	memberGap := func(m jsonMember) string {
		wsStart := m.KeyStart
		for wsStart > open+1 && isJSONWS(raw[wsStart-1]) {
			wsStart--
		}
		return string(raw[wsStart:m.KeyStart])
	}
	var out bytes.Buffer
	out.Write(raw[:open+1])
	written := 0
	lastOrig := -1
	for i, m := range members {
		if drop[m.Key] {
			continue
		}
		val, replaced := set[m.Key]
		if written == 0 {
			out.Write(lead)
		} else {
			if i == lastOrig+1 {
				out.Write(raw[members[lastOrig].ValEnd:m.KeyStart])
			} else {
				gap := memberGap(m)
				if multiline && !strings.Contains(gap, "\n") {
					gap = newGap
				}
				out.WriteString(",")
				out.WriteString(gap)
			}
		}
		out.Write(raw[m.KeyStart:m.ValStart])
		if replaced {
			out.Write(val)
		} else {
			out.Write(raw[m.ValStart:m.ValEnd])
		}
		written++
		lastOrig = i
	}
	for _, key := range order {
		if _, exists := origIndex[key]; exists || drop[key] {
			continue
		}
		val, ok := set[key]
		if !ok {
			continue
		}
		if written == 0 {
			if len(members) > 0 {
				out.WriteString(newGap)
			} else if multiline {
				out.WriteString(newGap)
			} else {
				out.Write(lead)
			}
		} else {
			out.WriteString(",")
			if multiline {
				out.WriteString(newGap)
			}
		}
		kb, _ := json.Marshal(key)
		out.Write(kb)
		if multiline {
			out.WriteString(": ")
		} else {
			out.WriteString(":")
		}
		out.Write(val)
		written++
	}
	if written == 0 {
		if len(members) == 0 {
			out.Write(raw[open+1 : close])
		} else if multiline && len(tail) > 0 {
			out.Write(tail)
		}
	} else if multiline {
		if len(tail) > 0 {
			out.Write(tail)
		} else {
			out.WriteString("\n")
		}
	} else {
		out.Write(tail)
	}
	out.Write(raw[close:])
	return out.Bytes(), nil
}
