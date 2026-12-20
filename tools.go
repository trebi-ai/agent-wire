package agentwire

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ClassifyTool maps a vendor tool name to a coarse kind, so a consumer can
// render or auto-approve without a per-vendor name table.
func ClassifyTool(name string) ToolKind {
	return classifyToolName(name)
}

func classifyToolName(name string) ToolKind {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return ToolOther
	}
	if strings.HasPrefix(n, "mcp__") || strings.HasPrefix(n, "mcp_") {
		return ToolMCP
	}
	for _, token := range splitToolTokens(n) {
		switch token {
		case "mcp", "mcptoolcall":
			return ToolMCP
		case "read", "view", "cat", "open", "fetch", "readfile", "readtextfile", "notebookread":
			return ToolRead
		case "edit", "write", "multiedit", "patch", "applypatch", "apply", "create", "replace",
			"notebookedit", "filechange", "change", "writefile", "writetextfile", "save":
			return ToolEdit
		case "bash", "shell", "exec", "execute", "command", "terminal", "cmd", "run", "commandexecution":
			return ToolExec
		case "grep", "glob", "search", "find", "list", "ls", "websearch", "web":
			return ToolSearch
		}
	}
	return ToolOther
}

// splitToolTokens splits a tool name on every non-alphanumeric character.
func splitToolTokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

// toolPaths extracts the files a tool call touches, where the vendor input
// names them. Only edit-shaped inputs are inspected: a read path is not a
// change a consumer wants to preview.
func toolPaths(kind ToolKind, input string) []string {
	if kind != ToolEdit || strings.TrimSpace(input) == "" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(input), &m) != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, key := range []string{"file_path", "filePath", "path", "notebook_path", "target_file", "file"} {
		s, _ := m[key].(string)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// classifyPermissionKind derives the tool kind of a permission request from
// the tool name and, when the name is generic, from the input.
func classifyPermissionKind(name, input string) ToolKind {
	kind := classifyToolName(name)
	if kind != ToolOther {
		return kind
	}
	if strings.TrimSpace(input) == "" {
		return ToolOther
	}
	var m map[string]any
	if json.Unmarshal([]byte(input), &m) != nil {
		return ToolOther
	}
	for key := range m {
		switch strings.ToLower(key) {
		case "file_path", "filepath", "path", "notebook_path", "new_string", "old_string":
			return ToolEdit
		case "command", "cmd":
			return ToolExec
		}
	}
	return ToolOther
}

// SplitMCPTool splits an MCP tool name into the server and the tool. It reads
// the Claude form mcp__<server>__<tool> with no help. With the names of the
// session servers, it also reads <server>_<tool> and mcp_<server>_<tool>,
// where each character of the server name that is not a letter, a digit, "_"
// or "-" can be "_". The longest server name wins. ok is false when no rule
// fits.
func SplitMCPTool(name string, servers []string) (server, tool string, ok bool) {
	if rest, is := strings.CutPrefix(name, "mcp__"); is {
		server, tool, ok = strings.Cut(rest, "__")
		return server, tool, ok && tool != ""
	}
	for _, s := range servers {
		for _, cand := range []string{s, mcpNameTool(s)} {
			for _, p := range []string{cand, "mcp_" + cand} {
				rest, is := strings.CutPrefix(name, p+"_")
				if is && rest != "" && len(s) > len(server) {
					server, tool, ok = s, rest, true
				}
			}
		}
	}
	return server, tool, ok
}

// mcpNameTool changes each character of a server name that a tool name cannot
// hold.
func mcpNameTool(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, s)
}

// toolFacts fills each empty fact of t from its name, kind and input: the
// server and the tool of an MCP call, the command and the work folder of a
// shell call, the skill of a skill tool, and the file of a read. A fact that
// the driver set stays.
func toolFacts(t *ToolEvent, servers []string) *ToolEvent {
	if s, tool, ok := SplitMCPTool(t.Name, servers); ok {
		t.Kind = ToolMCP
		if t.Server == "" {
			t.Server = s
		}
		if t.ServerTool == "" {
			t.ServerTool = tool
		}
	}
	if t.Server != "" && t.ServerTool == "" {
		t.ServerTool = strings.TrimPrefix(t.Name, "mcp:")
	}
	m, isJSON := toolInput(t.Input)
	switch t.Kind {
	case ToolExec:
		if t.Command == "" {
			if isJSON {
				t.Command = codexCommandInput(firstKey(m, "command", "cmd"))
			} else {
				t.Command = t.Input
			}
		}
		if t.Dir == "" && isJSON {
			t.Dir, _ = firstKey(m, "workdir", "cwd").(string)
		}
	case ToolRead:
		if t.File == "" && isJSON {
			t.File, _ = firstKey(m, "file_path", "filePath", "path", "target_file", "file", "notebook_path").(string)
		}
	}
	if t.Skill == "" && strings.EqualFold(t.Name, "skill") && isJSON {
		t.Skill, _ = firstKey(m, "skill", "name").(string)
	}
	return t
}

// toolInput parses a JSON object input. is is false for any other input.
func toolInput(input string) (m map[string]any, is bool) {
	if strings.TrimSpace(input) == "" || json.Unmarshal([]byte(input), &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

// firstKey gives the value of the first key that holds a non-empty value.
func firstKey(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v := m[k]; v != nil && v != "" {
			return v
		}
	}
	return nil
}

// codexCommandInput gives the shell text of a command value: a string, or an
// argv [<shell>, -c|-lc, <text>] that gives <text>. Another argv gives its
// words joined by spaces.
func codexCommandInput(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				parts = append(parts, s)
			}
		}
		if len(parts) == 3 && (parts[1] == "-c" || parts[1] == "-lc") {
			return parts[2]
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// loadAttachment resolves one attachment to its bytes and media type.
func loadAttachment(a Attachment) ([]byte, string, error) {
	data := a.Data
	if len(data) == 0 && a.Path != "" {
		b, err := os.ReadFile(a.Path)
		if err != nil {
			return nil, "", fmt.Errorf("agentwire: attachment %s: %w", a.Path, err)
		}
		data = b
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("agentwire: attachment with no data")
	}
	media := a.MIME
	if media == "" {
		media = mimeByExtension(a.Path)
	}
	if media == "" {
		media = "application/octet-stream"
	}
	return data, media, nil
}

// mimeByExtension maps the image and text types a prompt can carry.
func mimeByExtension(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".txt", ".md", ".log":
		return "text/plain"
	case ".json":
		return "application/json"
	}
	return ""
}

// imageAttachment reports whether an attachment is an image.
func imageAttachment(mime string) bool { return strings.HasPrefix(mime, "image/") }

// sortedAttachments returns the images first, so a vendor that only accepts an
// image before text gets a valid prompt.
func sortedAttachments(items []Attachment) []Attachment {
	if len(items) < 2 {
		return items
	}
	out := make([]Attachment, 0, len(items))
	for _, a := range items {
		mime := a.MIME
		if mime == "" {
			mime = mimeByExtension(a.Path)
		}
		if imageAttachment(mime) {
			out = append(out, a)
		}
	}
	for _, a := range items {
		mime := a.MIME
		if mime == "" {
			mime = mimeByExtension(a.Path)
		}
		if !imageAttachment(mime) {
			out = append(out, a)
		}
	}
	return out
}
