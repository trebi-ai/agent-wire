package agentwire

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

// MCPServer is one Model Context Protocol server injected into a session.
// Command selects a stdio server; URL selects an HTTP server.
type MCPServer struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string
	URL     string
	Headers map[string]string
	// Disabled is true for a server that the user turned off in a file that
	// UserMCPServers reads. A session start does not read it.
	Disabled bool `json:",omitempty"`
}

// mcpNames gives the name of each server that has one.
func mcpNames(servers []MCPServer) []string {
	var out []string
	for _, s := range servers {
		if s.Name != "" {
			out = append(out, s.Name)
		}
	}
	return out
}

// MCPCapability reports how a harness accepts per-session MCP servers.
type MCPCapability string

const (
	// MCPNone means the harness cannot take an injected server.
	MCPNone MCPCapability = "none"
	// MCPFlags means the library renders the servers into the launch.
	MCPFlags MCPCapability = "flags"
	// MCPSession means the servers travel in the session-open request.
	MCPSession MCPCapability = "session"
)

// applyMCPServers renders the injected servers for this harness. The user's
// own servers always keep loading: injection is additive unless the caller
// asks for isolation through Raw["strict_mcp"].
func (rt *Runtime) applyMCPServers(req *StartRequest, l *launch) error {
	if len(req.MCPServers) == 0 {
		return nil
	}
	switch req.Harness {
	case Claude:
		dir, err := rt.sessionDir(req, "mcp")
		if err != nil {
			return err
		}
		path := filepath.Join(dir, "mcp.json")
		if err := writeJSONFile(path, map[string]any{"mcpServers": claudeMCPServers(req.MCPServers)}); err != nil {
			return err
		}
		l.tmp = append(l.tmp, dir)
		l.args = append(l.args, "--mcp-config", path)
		// Only adds the flag itself, also with no server.
		if strict, ok := req.RawBool("strict_mcp"); ok && strict && !req.Permissions.Only {
			l.args = append(l.args, "--strict-mcp-config")
		}
	case Codex:
		env, err := CodexMCPEnv(req.MCPServers)
		if err != nil {
			return err
		}
		for k, v := range env {
			if prev, ok := l.env[k]; ok && prev != v {
				return fmt.Errorf("agentwire: codex MCP env %s conflicts with the session env", k)
			}
			l.env[k] = v
		}
		l.args = append(l.args, CodexMCPArgs(req.MCPServers)...)
	case OpenCode, OpenCode2:
		l.openCode.Servers = req.MCPServers
	case Pi:
		dir, err := rt.sessionDir(req, "mcp")
		if err != nil {
			return err
		}
		l.tmp = append(l.tmp, dir)
		path := filepath.Join(dir, "servers.js")
		if err := writePiExtension(path, req.MCPServers); err != nil {
			return err
		}
		l.args = append(l.args, "--extension", path)
	case Copilot, Cursor, Gemini, OMP, Grok:
		// The ACP driver puts the servers in session/new, session/load or
		// session/resume.
	}
	return nil
}

// ClaudeMCPConfig renders the Claude/pi JSON shape for injected servers:
// the value of the top-level "mcpServers" key.
func ClaudeMCPConfig(servers []MCPServer) map[string]any {
	return claudeMCPServers(servers)
}

// claudeMCPServers renders the Claude/pi JSON shape.
func claudeMCPServers(servers []MCPServer) map[string]any {
	out := make(map[string]any, len(servers))
	for _, s := range servers {
		if s.Name == "" {
			continue
		}
		switch {
		case s.URL != "":
			entry := map[string]any{"type": "http", "url": s.URL}
			if len(s.Headers) > 0 {
				entry["headers"] = s.Headers
			}
			out[s.Name] = entry
		case s.Command != "":
			entry := map[string]any{"command": s.Command}
			if len(s.Args) > 0 {
				entry["args"] = s.Args
			}
			if len(s.Env) > 0 {
				entry["env"] = s.Env
			}
			out[s.Name] = entry
		}
	}
	return out
}

// writePiExtension writes a pi extension that registers the servers. The file
// has mode 0600, because a server env can hold secrets.
func writePiExtension(path string, servers []MCPServer) error {
	entries := claudeMCPServers(servers)
	for _, e := range entries {
		for _, key := range []string{"env", "headers"} {
			if values, ok := e.(map[string]any)[key].(map[string]string); ok {
				e.(map[string]any)[key] = piLiterals(values)
			}
		}
	}
	b, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	text := "const servers = " + string(b) + `;
export default function (pi) {
  for (const [name, config] of Object.entries(servers)) pi.registerMcpServer(name, config);
}
`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return fmt.Errorf("agentwire: write %s: %w", path, err)
	}
	return nil
}

// piLiterals escapes values that pi would expand: $NAME is an env var, and a
// first ! runs a command.
func piLiterals(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for k, v := range values {
		v = strings.ReplaceAll(v, "$", "$$")
		if strings.HasPrefix(v, "!") {
			v = "$" + v
		}
		out[k] = v
	}
	return out
}

// CodexMCPArgs renders the `-c mcp_servers.<name>...` overrides for injected
// servers. It never renders a secret value: a stdio server lists its env keys
// in env_vars, and a url server maps each header to an env var in
// env_http_headers. The process must carry CodexMCPEnv.
func CodexMCPArgs(servers []MCPServer) []string {
	var args []string
	for _, s := range servers {
		if s.Name == "" {
			continue
		}
		prefix := "mcp_servers." + s.Name + "."
		switch {
		case s.URL != "":
			args = append(args, "-c", prefix+`url=`+tomlString(s.URL))
			if len(s.Headers) > 0 {
				vars := make(map[string]string, len(s.Headers))
				for h := range s.Headers {
					vars[h] = codexHeaderEnvVar(s.Name, h)
				}
				args = append(args, "-c", prefix+"env_http_headers="+tomlStringTable(vars))
			}
		case s.Command != "":
			args = append(args, "-c", prefix+`command=`+tomlString(s.Command))
			if len(s.Args) > 0 {
				args = append(args, "-c", prefix+"args="+tomlStringList(s.Args))
			}
			if len(s.Env) > 0 {
				args = append(args, "-c", prefix+"env_vars="+tomlStringList(sortedKeys(s.Env)))
			}
		}
	}
	return args
}

// CodexMCPEnv returns the env that the codex process must carry for the
// servers of CodexMCPArgs. Codex has one process env, so two servers that set
// one key to different values return an error.
func CodexMCPEnv(servers []MCPServer) (map[string]string, error) {
	env := map[string]string{}
	set := func(k, v string) error {
		if prev, ok := env[k]; ok && prev != v {
			return fmt.Errorf("agentwire: codex MCP env %s has two different values", k)
		}
		env[k] = v
		return nil
	}
	for _, s := range servers {
		if s.Name == "" {
			continue
		}
		switch {
		case s.URL != "":
			for h, v := range s.Headers {
				if err := set(codexHeaderEnvVar(s.Name, h), v); err != nil {
					return nil, err
				}
			}
		case s.Command != "":
			for k, v := range s.Env {
				if err := set(k, v); err != nil {
					return nil, err
				}
			}
		}
	}
	return env, nil
}

// codexHeaderEnvVar names the env var that carries one header value, for
// example AGENTWIRE_MCP_GITHUB_AUTHORIZATION.
func codexHeaderEnvVar(server, header string) string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			switch {
			case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
				return r
			case r >= 'a' && r <= 'z':
				return r - 'a' + 'A'
			}
			return '_'
		}, s)
	}
	return "AGENTWIRE_MCP_" + clean(server) + "_" + clean(header)
}

// OpenCodeContent is what a session adds to the OpenCode config.
type OpenCodeContent struct {
	Servers []MCPServer
	// SkillPaths are folders that hold skills. On the same skill name, the
	// last folder wins.
	SkillPaths []string
	// Off are servers of the user that stay off. OpenCode needs the full
	// entry, but the env and the headers stay out.
	Off []MCPServer
	// OffSkills are the names of skills that the model does not get.
	OffSkills []string
}

// applyOpenCodeContent adds the collected content to the content of the env. It
// is part of the server fingerprint, so a session never lands on a server
// that has another set.
func (l *launch) applyOpenCodeContent() error {
	if reflect.ValueOf(l.openCode).IsZero() {
		return nil
	}
	content, err := OpenCodeConfigContent(l.openCode)
	if err != nil {
		return err
	}
	cfg, err := jsonObject([]byte(l.env["OPENCODE_CONFIG_CONTENT"]))
	if err != nil {
		return fmt.Errorf("agentwire: OPENCODE_CONFIG_CONTENT in the session env: %w", err)
	}
	own, err := jsonObject([]byte(content))
	if err != nil {
		return err
	}
	mergeJSON(cfg, own)
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	l.env["OPENCODE_CONFIG_CONTENT"] = string(b)
	return nil
}

// mergeJSON sets the members of src in dst. It merges an object that both
// hold. OpenCode reads a permission "x" as {"*": "x"}, so a string that meets
// an object takes that form.
func mergeJSON(dst, src map[string]any) {
	for k, v := range src {
		from, ok := v.(map[string]any)
		if text, isText := dst[k].(string); ok && isText {
			dst[k] = map[string]any{"*": text}
		}
		to, both := dst[k].(map[string]any)
		if ok && both {
			mergeJSON(to, from)
			continue
		}
		dst[k] = v
	}
}

// OpenCodeConfigContent renders the value of OPENCODE_CONFIG_CONTENT.
func OpenCodeConfigContent(o OpenCodeContent) (string, error) {
	mcp := map[string]any{}
	for _, s := range o.Off {
		s.Env, s.Headers = nil, nil
		if entry := s.openCodeEntry(); entry != nil {
			entry["enabled"] = false
			mcp[s.Name] = entry
		}
	}
	for _, s := range o.Servers {
		if entry := s.openCodeEntry(); entry != nil {
			mcp[s.Name] = entry
		}
	}
	cfg := map[string]any{}
	if len(mcp) > 0 {
		cfg["mcp"] = mcp
	}
	if len(o.SkillPaths) > 0 {
		cfg["skills"] = map[string]any{"paths": o.SkillPaths}
	}
	if len(o.OffSkills) > 0 {
		off := map[string]string{}
		for _, name := range o.OffSkills {
			off[name] = "deny"
		}
		cfg["permission"] = map[string]any{"skill": off}
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// openCodeEntry renders the OpenCode form, or nil for a server that is not
// complete.
func (s MCPServer) openCodeEntry() map[string]any {
	var entry map[string]any
	switch {
	case s.Name == "":
	case s.URL != "":
		entry = map[string]any{"type": "remote", "url": s.URL}
		if len(s.Headers) > 0 {
			entry["headers"] = s.Headers
		}
	case s.Command != "":
		entry = map[string]any{"type": "local", "command": append([]string{s.Command}, s.Args...)}
		if len(s.Env) > 0 {
			entry["environment"] = s.Env
		}
	}
	return entry
}

// acpMCPServers renders the ACP session mcpServers parameter. HTTP entries are
// only sent when the agent advertised mcpCapabilities.http.
func acpMCPServers(servers []MCPServer, httpOK bool) []map[string]any {
	out := make([]map[string]any, 0, len(servers))
	for _, s := range servers {
		if s.Name == "" {
			continue
		}
		if s.URL != "" {
			if !httpOK {
				continue
			}
			entry := map[string]any{"name": s.Name, "type": "http", "url": s.URL}
			if len(s.Headers) > 0 {
				headers := make([]map[string]any, 0, len(s.Headers))
				for _, k := range sortedKeys(s.Headers) {
					headers = append(headers, map[string]any{"name": k, "value": s.Headers[k]})
				}
				entry["headers"] = headers
			}
			out = append(out, entry)
			continue
		}
		if s.Command == "" {
			continue
		}
		entry := map[string]any{"name": s.Name, "command": s.Command}
		if len(s.Args) > 0 {
			entry["args"] = s.Args
		}
		if len(s.Env) > 0 {
			env := make([]map[string]any, 0, len(s.Env))
			for _, k := range sortedKeys(s.Env) {
				env = append(env, map[string]any{"name": k, "value": s.Env[k]})
			}
			entry["env"] = env
		}
		out = append(out, entry)
	}
	return out
}

// tomlString renders a TOML basic string. JSON string escaping is a superset
// of the escapes TOML basic strings accept, so a JSON encoder output is valid
// TOML.
func tomlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func tomlStringList(values []string) string {
	parts := make([]string, 0, len(values))
	for _, v := range values {
		parts = append(parts, tomlString(v))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func tomlStringTable(values map[string]string) string {
	parts := make([]string, 0, len(values))
	for _, k := range sortedKeys(values) {
		parts = append(parts, tomlString(k)+" = "+tomlString(values[k]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// writeJSONFile writes a mode-0600 JSON file, because an injected server
// environment can hold secrets.
func writeJSONFile(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("agentwire: create config dir: %w", err)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return fmt.Errorf("agentwire: write %s: %w", path, err)
	}
	return nil
}

// sessionDir creates one temp dir for a session's generated files. It is
// removed when the session ends.
func (rt *Runtime) sessionDir(req *StartRequest, purpose string) (string, error) {
	dir, err := os.MkdirTemp("", "agentwire-"+string(harnessOrDefault(req.Harness))+"-"+purpose+"-")
	if err != nil {
		return "", fmt.Errorf("agentwire: temp dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}
