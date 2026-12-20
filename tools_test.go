package agentwire

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// TestToolClassify checks the vendor tool-name mapping.
func TestToolClassify(t *testing.T) {
	tests := []struct {
		name string
		want ToolKind
	}{
		{"Read", ToolRead},
		{"read_file", ToolRead},
		{"Bash", ToolExec},
		{"commandExecution", ToolExec},
		{"Edit", ToolEdit},
		{"fileChange", ToolEdit},
		{"MultiEdit", ToolEdit},
		{"str_replace", ToolEdit},
		{"Grep", ToolSearch},
		{"Glob", ToolSearch},
		{"webSearch", ToolSearch},
		{"mcp__sling__echo", ToolMCP},
		{"mcpToolCall", ToolMCP},
		{"notebook_edit", ToolEdit},
		{"", ToolOther},
		{"FrobnicateEverything", ToolOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyTool(tt.name); got != tt.want {
				t.Fatalf("ClassifyTool(%q) = %q, want %q", tt.name, got, tt.want)
			}
			if got := classifyToolName(tt.name); got != tt.want {
				t.Fatalf("classifyToolName(%q) = %q, want %q", tt.name, got, tt.want)
			}
		})
	}
}

// TestToolPaths checks the edit-input path extraction.
func TestToolPaths(t *testing.T) {
	tests := []struct {
		name  string
		kind  ToolKind
		input string
		want  []string
	}{
		{"all keys", ToolEdit, `{"file_path":"/a","path":"/b","notebook_path":"/c"}`, []string{"/a", "/b", "/c"}},
		{"dedup", ToolEdit, `{"file_path":"/x","path":"/x"}`, []string{"/x"}},
		{"no paths in input", ToolEdit, `{"content":"x"}`, nil},
		{"read kind is ignored", ToolRead, `{"file_path":"/a"}`, nil},
		{"exec kind is ignored", ToolExec, `{"path":"/a"}`, nil},
		{"malformed json", ToolEdit, `{"file_path":`, nil},
		{"empty input", ToolEdit, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolPaths(tt.kind, tt.input)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("toolPaths(%q, %q) = %v, want %v", tt.kind, tt.input, got, tt.want)
			}
		})
	}
}

// TestToolPermissionKind checks the input-key fallback for an unknown name.
func TestToolPermissionKind(t *testing.T) {
	tests := []struct {
		name  string
		tool  string
		input string
		want  ToolKind
	}{
		{"known name wins", "Read", `{"command":"ls"}`, ToolRead},
		{"unknown name with a path", "someVendorTool", `{"path":"/a"}`, ToolEdit},
		{"unknown name with file_path", "someVendorTool", `{"file_path":"/a"}`, ToolEdit},
		{"unknown name with old_string", "someVendorTool", `{"old_string":"a"}`, ToolEdit},
		{"unknown name with a command", "someVendorTool", `{"command":"ls"}`, ToolExec},
		{"unknown name with a cmd", "someVendorTool", `{"cmd":"ls"}`, ToolExec},
		{"unknown name with unrelated keys", "someVendorTool", `{"text":"hi"}`, ToolOther},
		{"unknown name with malformed input", "someVendorTool", `{`, ToolOther},
		{"unknown name with empty input", "someVendorTool", "", ToolOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyPermissionKind(tt.tool, tt.input); got != tt.want {
				t.Fatalf("classifyPermissionKind(%q, %q) = %q, want %q", tt.tool, tt.input, got, tt.want)
			}
		})
	}
}

// injTestAttachmentFile writes bytes to a temp file with the given name.
func injTestAttachmentFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// TestAttachmentLoad checks the byte and media-type resolution.
func TestAttachmentLoad(t *testing.T) {
	png := injTestAttachmentFile(t, "pic.png", []byte("png-bytes"))
	jpg := injTestAttachmentFile(t, "pic.jpg", []byte("jpg-bytes"))
	jsonPath := injTestAttachmentFile(t, "data.json", []byte(`{"a":1}`))
	bin := injTestAttachmentFile(t, "blob", []byte("raw"))

	tests := []struct {
		name       string
		attachment Attachment
		wantData   string
		wantMIME   string
	}{
		{"data", Attachment{Data: []byte("inline")}, "inline", "application/octet-stream"},
		{"path png", Attachment{Path: png}, "png-bytes", "image/png"},
		{"path jpg", Attachment{Path: jpg}, "jpg-bytes", "image/jpeg"},
		{"path json", Attachment{Path: jsonPath}, `{"a":1}`, "application/json"},
		{"unknown extension", Attachment{Path: bin}, "raw", "application/octet-stream"},
		{"explicit mime wins", Attachment{Path: png, MIME: "text/csv"}, "png-bytes", "text/csv"},
		{"data wins over path", Attachment{Path: png, Data: []byte("data-wins")}, "data-wins", "image/png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, mime, err := loadAttachment(tt.attachment)
			if err != nil {
				t.Fatalf("loadAttachment: %v", err)
			}
			if string(data) != tt.wantData {
				t.Fatalf("data = %q, want %q", data, tt.wantData)
			}
			if mime != tt.wantMIME {
				t.Fatalf("mime = %q, want %q", mime, tt.wantMIME)
			}
		})
	}

	if _, _, err := loadAttachment(Attachment{}); err == nil {
		t.Fatal("empty attachment returned no error")
	}
}

// TestAttachmentSort checks that images come first and each group keeps its
// order.
func TestAttachmentSort(t *testing.T) {
	items := []Attachment{
		{Path: "a.json"},
		{Path: "b.png"},
		{Path: "c.txt"},
		{Path: "d.jpg"},
		{Path: "e.bin", MIME: "image/png"},
	}
	got := sortedAttachments(items)
	want := []string{"b.png", "d.jpg", "e.bin", "a.json", "c.txt"}
	if paths := injTestAttachmentPaths(got); !slices.Equal(paths, want) {
		t.Fatalf("sorted order = %v, want %v", paths, want)
	}

	single := []Attachment{{Path: "only.png"}}
	if got := sortedAttachments(single); len(got) != 1 || got[0].Path != "only.png" {
		t.Fatalf("single attachment = %v", got)
	}
}

// injTestAttachmentPaths lists the paths of attachments in order.
func injTestAttachmentPaths(items []Attachment) []string {
	out := make([]string, 0, len(items))
	for _, a := range items {
		out = append(out, a.Path)
	}
	return out
}

func TestSplitMCPTool(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		servers []string
		server  string
		tool    string
	}{
		{"mcp__acme-artifacts__publish_files", nil, "acme-artifacts", "publish_files"},
		{"mcp__srv__a__b", nil, "srv", "a__b"},
		{"acme_job", []string{"acme"}, "acme", "job"},
		{"dev-browser-mcp_browser_snapshot", []string{"dev-browser-mcp"}, "dev-browser-mcp", "browser_snapshot"},
		{"a_b_c", []string{"a", "a_b"}, "a_b", "c"},
		{"mcp_srv_t", []string{"srv"}, "srv", "t"},
		{"my_srv_t", []string{"my.srv"}, "my.srv", "t"},
		{"Bash", nil, "", ""},
		{"acme_job", nil, "", ""},
		{"mcp__srv", nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, tool, ok := SplitMCPTool(tt.name, tt.servers)
			if tt.server == "" {
				if ok {
					t.Fatalf("SplitMCPTool(%q, %v) = %q, %q, true; want no split", tt.name, tt.servers, server, tool)
				}
				return
			}
			if !ok || server != tt.server || tool != tt.tool {
				t.Fatalf("SplitMCPTool(%q, %v) = %q, %q, %v; want %q, %q", tt.name, tt.servers, server, tool, ok, tt.server, tt.tool)
			}
		})
	}
}

func TestToolFacts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   ToolEvent
		srv  []string
		want ToolEvent
	}{
		{"claude bash", ToolEvent{Name: "Bash", Kind: ToolExec, Input: `{"command":"ls"}`}, nil, ToolEvent{Kind: ToolExec, Command: "ls"}},
		{"codex argv shell", ToolEvent{Name: "command", Kind: ToolExec, Input: `{"command":["/bin/zsh","-lc","jq ."]}`}, nil, ToolEvent{Kind: ToolExec, Command: "jq ."}},
		{"codex argv", ToolEvent{Name: "command", Kind: ToolExec, Input: `{"command":["git","status"]}`}, nil, ToolEvent{Kind: ToolExec, Command: "git status"}},
		{"cmd key", ToolEvent{Name: "shell", Kind: ToolExec, Input: `{"cmd":"ls"}`}, nil, ToolEvent{Kind: ToolExec, Command: "ls"}},
		{"plain text input", ToolEvent{Name: "Bash", Kind: ToolExec, Input: `ls -la`}, nil, ToolEvent{Kind: ToolExec, Command: "ls -la"}},
		{"workdir key", ToolEvent{Name: "Bash", Kind: ToolExec, Input: `{"command":"ls","workdir":"/w"}`}, nil, ToolEvent{Kind: ToolExec, Command: "ls", Dir: "/w"}},
		{"cwd key", ToolEvent{Name: "exec", Kind: ToolExec, Input: `{"command":"ls","cwd":"/c"}`}, nil, ToolEvent{Kind: ToolExec, Command: "ls", Dir: "/c"}},
		{"claude skill", ToolEvent{Name: "Skill", Kind: ToolOther, Input: `{"skill":"acme","args":"new"}`}, nil, ToolEvent{Kind: ToolOther, Skill: "acme"}},
		{"opencode skill", ToolEvent{Name: "skill", Kind: ToolOther, Input: `{"name":"acme"}`}, nil, ToolEvent{Kind: ToolOther, Skill: "acme"}},
		{"read file_path", ToolEvent{Name: "Read", Kind: ToolRead, Input: `{"file_path":"/a/SKILL.md"}`}, nil, ToolEvent{Kind: ToolRead, File: "/a/SKILL.md"}},
		{"read filePath", ToolEvent{Name: "read", Kind: ToolRead, Input: `{"filePath":"/a/SKILL.md"}`}, nil, ToolEvent{Kind: ToolRead, File: "/a/SKILL.md"}},
		{"read target_file", ToolEvent{Name: "read_file", Kind: ToolRead, Input: `{"target_file":"/a/SKILL.md"}`}, nil, ToolEvent{Kind: ToolRead, File: "/a/SKILL.md"}},
		{"edit gives no file", ToolEvent{Name: "Edit", Kind: ToolEdit, Input: `{"file_path":"/a/x.go"}`}, nil, ToolEvent{Kind: ToolEdit}},
		{"mcp name", ToolEvent{Name: "mcp__srv__echo", Kind: ToolMCP, Input: `{"a":1}`}, nil, ToolEvent{Kind: ToolMCP, Server: "srv", ServerTool: "echo"}},
		{"mcp name sets kind", ToolEvent{Name: "acme_job", Kind: ToolOther}, []string{"acme"}, ToolEvent{Kind: ToolMCP, Server: "acme", ServerTool: "job"}},
		{"codex mcp prefix", ToolEvent{Name: "mcp:echo", Kind: ToolMCP, Server: "srv"}, nil, ToolEvent{Kind: ToolMCP, Server: "srv", ServerTool: "echo"}},
		{"driver facts stay", ToolEvent{Name: "command", Kind: ToolExec, Command: "keep", Dir: "/keep", Input: `{"command":"ls","cwd":"/c"}`}, nil, ToolEvent{Kind: ToolExec, Command: "keep", Dir: "/keep"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := *toolFacts(&tt.in, tt.srv)
			got.ID, got.Name, got.Input, got.Output, got.Status, got.Paths, got.ExitCode = "", "", "", "", "", nil, nil
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("toolFacts = %+v, want %+v", got, tt.want)
			}
		})
	}
}
