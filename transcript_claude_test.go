package agentwire

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	tlTestSessionID = "11111111-aaaa-4bbb-8ccc-000000000001"
)

func tlTestPath(parts ...string) string {
	return trTestPath(append([]string{"claude", "transcript-2.1.346"}, parts...)...)
}

func tlTestRead(t *testing.T, path string, o TranscriptOptions) TranscriptRead {
	t.Helper()
	return trTestRead(t, Transcript{Harness: Claude, Path: path}, o)
}

func tlTestReadNamed(t *testing.T, name string, o TranscriptOptions) TranscriptRead {
	t.Helper()
	return tlTestRead(t, tlTestPath(name), o)
}

func tlTestUsage(t *testing.T, r TranscriptRead) []TranscriptEvent {
	t.Helper()
	var out []TranscriptEvent
	for _, ev := range r.Events {
		if ev.Type == EventUsage {
			out = append(out, ev)
		}
	}
	return out
}

func tlTestToolEvents(r TranscriptRead) []TranscriptEvent {
	var out []TranscriptEvent
	for _, ev := range r.Events {
		if ev.Type == EventTool {
			out = append(out, ev)
		}
	}
	return out
}

func TestReadClaudeUsage(t *testing.T) {
	r := tlTestReadNamed(t, "main.jsonl", TranscriptOptions{Final: true})
	usages := tlTestUsage(t, r)
	if len(usages) != 4 {
		t.Fatalf("got %d usage events: %+v", len(usages), usages)
	}
	want := []Usage{
		{Input: 10, Output: 50, CacheRead: 100, CacheCreation: 250, CacheCreation5m: 200, CacheCreation1h: 50,
			Reasoning: 20, Model: "claude-opus-4-7", MessageID: "msg_1"},
		{Input: 10, Output: 80, CacheRead: 100, Model: "claude-opus-4-7", MessageID: "msg_2"},
		{Input: 10, Output: 7, CacheRead: 100, CacheCreation: 300, Model: "claude-opus-4-7", MessageID: "msg_3"},
		{Input: 10, Output: 9, CacheRead: 100, CacheCreation: 10, CacheCreation5m: 10, Model: "claude-opus-4-7", MessageID: "msg_4"},
	}
	for i, ev := range usages {
		if ev.Usage == nil || *ev.Usage != want[i] {
			t.Fatalf("usage %d = %+v, want %+v", i, ev.Usage, want[i])
		}
		if ev.ID != want[i].MessageID {
			t.Fatalf("usage %d ID = %q, want %q", i, ev.ID, want[i].MessageID)
		}
	}
	if !usages[0].At.Equal(trTestAt(t, "2026-12-10T10:00:02.000Z")) ||
		!usages[1].At.Equal(trTestAt(t, "2026-12-10T10:00:06.000Z")) ||
		!usages[2].At.Equal(trTestAt(t, "2026-12-10T10:00:07.000Z")) ||
		!usages[3].At.Equal(trTestAt(t, "2026-12-10T10:00:10.000Z")) {
		t.Fatalf("usage times: %v %v %v %v", usages[0].At, usages[1].At, usages[2].At, usages[3].At)
	}
	if r.Info.ID != tlTestSessionID || r.Info.Cwd != "/work/app" || r.Info.Branch != "main" || r.Info.Model != "claude-opus-4-7" {
		t.Fatalf("info = %+v", r.Info)
	}
}

func TestReadClaudeMessageID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	data := strings.Join([]string{
		`{"type":"assistant","sessionId":"s-1","timestamp":"2026-12-10T10:00:00Z","requestId":"req_1","message":{"id":"msg_a","model":"m","usage":{"input_tokens":1,"output_tokens":2}}}`,
		`{"type":"assistant","sessionId":"s-1","timestamp":"2026-12-10T10:00:01Z","requestId":"req_9","message":{"model":"m","usage":{"input_tokens":3,"output_tokens":4}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	usages := tlTestUsage(t, tlTestRead(t, path, TranscriptOptions{Final: true}))
	if len(usages) != 2 {
		t.Fatalf("got %d usage events: %+v", len(usages), usages)
	}
	if usages[0].ID != "msg_a" || usages[0].Usage.MessageID != "msg_a" {
		t.Fatalf("message.id event: %+v", usages[0])
	}
	if usages[1].ID != "req_9" || usages[1].Usage.MessageID != "req_9" {
		t.Fatalf("requestId event: %+v", usages[1])
	}
}

func TestReadClaudeHoldsLastMessage(t *testing.T) {
	fx := Transcript{Harness: Claude, Path: tlTestPath("main.jsonl")}
	first, err := ReadTranscript(context.Background(), fx, TranscriptCursor{}, TranscriptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	firstIDs := tlTestUsage(t, first)
	if len(firstIDs) != 3 || firstIDs[0].ID != "msg_1" || firstIDs[1].ID != "msg_2" || firstIDs[2].ID != "msg_3" {
		t.Fatalf("held read usage: %+v", firstIDs)
	}
	second, err := ReadTranscript(context.Background(), fx, first.Cursor, TranscriptOptions{Final: true})
	if err != nil {
		t.Fatal(err)
	}
	rest := tlTestUsage(t, second)
	if len(rest) != 1 || rest[0].ID != "msg_4" || rest[0].Usage.Output != 9 {
		t.Fatalf("final read usage: %+v", rest)
	}
	whole := tlTestUsage(t, tlTestReadNamed(t, "main.jsonl", TranscriptOptions{Final: true}))
	if got := append(append([]TranscriptEvent{}, firstIDs...), rest...); !reflect.DeepEqual(got, whole) {
		t.Fatalf("combined usage = %+v, want %+v", got, whole)
	}
}

func TestReadClaudeCacheSplit(t *testing.T) {
	usages := tlTestUsage(t, tlTestReadNamed(t, "main.jsonl", TranscriptOptions{Final: true}))
	if u := usages[0].Usage; u.CacheCreation != 250 || u.CacheCreation5m != 200 || u.CacheCreation1h != 50 || u.Reasoning != 20 {
		t.Fatalf("split cache: %+v", u)
	}
	if u := usages[1].Usage; u.CacheCreation != 0 || u.CacheCreation5m != 0 || u.CacheCreation1h != 0 {
		t.Fatalf("zero cache: %+v", u)
	}
	if u := usages[2].Usage; u.CacheCreation != 300 || u.CacheCreation5m != 0 || u.CacheCreation1h != 0 {
		t.Fatalf("no cache_creation object: %+v", u)
	}
}

func TestReadClaudeRefusedTool(t *testing.T) {
	r := tlTestReadNamed(t, "refused.jsonl", TranscriptOptions{Final: true})
	var got *TranscriptEvent
	for _, ev := range tlTestToolEvents(r) {
		if ev.Tool != nil && ev.Tool.ID == "toolu_p" {
			ev := ev
			got = &ev
		}
	}
	if got == nil || got.Tool == nil {
		t.Fatalf("no refused tool: %+v", r.Events)
	}
	if !got.Refused || got.Tool.Status != "failed" || got.Tool.Name != "Bash" || got.Tool.Kind != ToolExec {
		t.Fatalf("refused tool = %+v %+v", got, got.Tool)
	}
	if !got.Start.Equal(trTestAt(t, "2026-12-10T18:00:03.003Z")) || !got.At.Equal(trTestAt(t, "2026-12-10T18:00:09.009Z")) {
		t.Fatalf("refused interval: %s %s", got.Start, got.At)
	}
	// The interrupt mark is not a prompt.
	for _, ev := range tlTestUsage(t, r) {
		if ev.Turn != 1 {
			t.Fatalf("usage turn = %d, want 1", ev.Turn)
		}
	}
}

func TestReadClaudeBackgroundTask(t *testing.T) {
	r := tlTestReadNamed(t, "background_agent.jsonl", TranscriptOptions{Final: true})
	tools := tlTestToolEvents(r)
	var wait *TranscriptEvent
	for _, ev := range tools {
		if strings.HasPrefix(ev.ID, "wait:") {
			ev := ev
			wait = &ev
		}
	}
	if wait == nil || wait.Tool == nil {
		t.Fatalf("no wait event: %+v", tools)
	}
	if !wait.SubAgent || wait.Tool.ID != "toolu_bg" || wait.Tool.Name != "Agent" || wait.Tool.Status != "completed" {
		t.Fatalf("wait = %+v %+v", wait, wait.Tool)
	}
	if !wait.Start.Equal(trTestAt(t, "2026-12-10T19:00:04.004Z")) || !wait.At.Equal(trTestAt(t, "2026-12-10T19:00:32.032Z")) {
		t.Fatalf("wait interval: %s %s", wait.Start, wait.At)
	}
	if wait.ID != "wait:n1" {
		t.Fatalf("wait ID = %q", wait.ID)
	}
	// The second notification comes after a prompt and gives no wait.
	waits := 0
	for _, ev := range tools {
		if strings.HasPrefix(ev.ID, "wait:") {
			waits++
		}
	}
	if waits != 1 {
		t.Fatalf("got %d waits: %+v", waits, tools)
	}

	// A background Bash task also waits, and the next answer starts at the notification.
	bg := tlTestReadNamed(t, "background.jsonl", TranscriptOptions{Final: true})
	var bashWait *TranscriptEvent
	for _, ev := range tlTestToolEvents(bg) {
		if strings.HasPrefix(ev.ID, "wait:") {
			ev := ev
			bashWait = &ev
		}
	}
	if bashWait == nil || bashWait.SubAgent || bashWait.Tool.Name != "Bash" || !bashWait.Start.Equal(trTestAt(t, "2026-12-10T19:00:04.004Z")) {
		t.Fatalf("bash wait = %+v", bashWait)
	}
	var msg3 *TranscriptEvent
	for _, ev := range tlTestUsage(t, bg) {
		if ev.ID == "msg_3" {
			ev := ev
			msg3 = &ev
		}
	}
	if msg3 == nil || !msg3.Start.Equal(trTestAt(t, "2026-12-10T19:00:32.032Z")) || !msg3.At.Equal(trTestAt(t, "2026-12-10T19:00:35.035Z")) {
		t.Fatalf("msg_3 = %+v", msg3)
	}
}

func TestReadClaudeSubagentMeta(t *testing.T) {
	r := tlTestRead(t, tlTestPath("s-1", "subagents", "agent-a1.jsonl"), TranscriptOptions{Final: true, Text: true})
	info := r.Info
	if info.ID != "a1" || info.Parent != "s-1" || info.Root != "s-1" || info.Agent != "a1" ||
		info.AgentType != "general-purpose" || info.Task != "Implement ABC-123 hook approver" ||
		info.Cwd != "/x" || info.Branch != "main" || info.Model != "claude-sonnet-5-5" {
		t.Fatalf("info = %+v", info)
	}
	usages := tlTestUsage(t, r)
	if len(usages) != 2 || usages[0].ID != "msg_s1" || usages[1].ID != "msg_s2" || usages[0].Turn != 1 {
		t.Fatalf("usage = %+v", usages)
	}
	tools := tlTestToolEvents(r)
	if len(tools) != 1 || tools[0].Tool.ID != "toolu_e1" || tools[0].Tool.Kind != ToolEdit ||
		!reflect.DeepEqual(tools[0].Tool.Paths, []string{"/w/.wt/abc-123/cli/a.go"}) {
		t.Fatalf("tools = %+v", tools)
	}
	var prompt, answer string
	for _, ev := range r.Events {
		if ev.Type == EventUser && prompt == "" {
			prompt = ev.Text
		}
		if ev.Type == EventAssistant && answer == "" {
			answer = ev.Text
		}
	}
	if prompt != "Implement ABC-123 in the cli. See ABC-123 for the spec." || answer != "Done." {
		t.Fatalf("text = %q %q", prompt, answer)
	}
}

func TestReadClaudeLiveNames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	data := strings.Join([]string{
		`{"type":"assistant","sessionId":"s-1","timestamp":"2026-12-10T10:00:00Z","message":{"id":"msg_m","model":"m","content":[{"type":"tool_use","id":"toolu_m","name":"mcp__srv__echo","input":{"k":"v"}}],"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"user","sessionId":"s-1","timestamp":"2026-12-10T10:00:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_m","content":"ok"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	tools := tlTestToolEvents(tlTestRead(t, path, TranscriptOptions{Final: true}))
	if len(tools) != 1 || tools[0].Tool == nil {
		t.Fatalf("tools = %+v", tools)
	}
	tool := tools[0].Tool
	if tool.ID != "toolu_m" || tool.Name != "mcp__srv__echo" || tool.Kind != ToolMCP || tool.Server != "srv" ||
		tool.ServerTool != "echo" || tool.Input != `{"k":"v"}` || tool.Status != "completed" {
		t.Fatalf("tool = %+v", tool)
	}
}

func TestFindListClaude(t *testing.T) {
	home := t.TempDir()
	mainID := tlTestSessionID
	mainPath := trTestCopy(t, tlTestPath("main.jsonl"), filepath.Join(home, "projects", "proj", mainID+".jsonl"))
	subPath := trTestCopy(t, tlTestPath("s-1", "subagents", "agent-a1.jsonl"),
		filepath.Join(home, "projects", "proj", "s-1", "subagents", "agent-a1.jsonl"))
	metaPath := trTestCopy(t, tlTestPath("s-1", "subagents", "agent-a1.meta.json"),
		filepath.Join(home, "projects", "proj", "s-1", "subagents", "agent-a1.meta.json"))
	_ = metaPath
	got, err := FindTranscript(Claude, home, mainID)
	if err != nil || got.ID != mainID || got.Path != mainPath || got.Parent != "" {
		t.Fatalf("find main: %+v %v", got, err)
	}
	got, err = FindTranscript(Claude, home, "a1")
	if err != nil || got.ID != "a1" || got.Path != subPath || got.Parent != "s-1" {
		t.Fatalf("find sub: %+v %v", got, err)
	}
	if _, err := FindTranscript(Claude, home, "missing"); err != ErrNoTranscript {
		t.Fatalf("missing: %v", err)
	}
	future := trTestAt(t, "2030-01-01T00:00:00Z")
	if list, err := ListTranscripts(Claude, home, future); err != nil || len(list) != 0 {
		t.Fatalf("future list: %+v %v", list, err)
	}
	list, err := ListTranscripts(Claude, home, trTestAt(t, "2020-01-01T00:00:00Z"))
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v %v", list, err)
	}
	if list[0].Path != mainPath || list[0].ID != mainID || list[0].Parent != "" {
		t.Fatalf("list main = %+v", list[0])
	}
	if list[1].Path != subPath || list[1].ID != "a1" || list[1].Parent != "s-1" {
		t.Fatalf("list sub = %+v", list[1])
	}
	at, err := TranscriptAt(Claude, subPath)
	if err != nil || at.ID != "a1" || at.Parent != "s-1" {
		t.Fatalf("at sub = %+v %v", at, err)
	}
}

// TestReadClaudeInfoJSON checks that the info carries no unsupported fields.
func TestReadClaudeInfoJSON(t *testing.T) {
	r := tlTestReadNamed(t, "main.jsonl", TranscriptOptions{Final: true})
	b, err := json.Marshal(r.Info)
	if err != nil {
		t.Fatal(err)
	}
	var round TranscriptInfo
	if err := json.Unmarshal(b, &round); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(round, r.Info) {
		t.Fatalf("round trip: %+v vs %+v", round, r.Info)
	}
}

func TestReadClaudeCommandDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	data := strings.Join([]string{
		`{"type":"user","sessionId":"s-1","cwd":"/work/app","entrypoint":"claude-cli","timestamp":"2026-12-10T10:00:00Z","message":{"role":"user","content":"run the tests"}}`,
		`{"type":"assistant","sessionId":"s-1","cwd":"/work/app","timestamp":"2026-12-10T10:00:01Z","message":{"id":"msg_1","model":"m","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		`{"type":"user","sessionId":"s-1","cwd":"/work/app","timestamp":"2026-12-10T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	r := tlTestRead(t, path, TranscriptOptions{Final: true})
	if r.Info.Origin != "claude-cli" {
		t.Fatalf("origin = %q", r.Info.Origin)
	}
	var got *TranscriptEvent
	for _, ev := range tlTestToolEvents(r) {
		if ev.Tool != nil && ev.Tool.ID == "toolu_1" {
			ev := ev
			got = &ev
		}
	}
	if got == nil {
		t.Fatalf("no tool event: %+v", r.Events)
	}
	if got.Tool == nil || got.Tool.Command != "go test ./..." || got.Tool.Dir != "/work/app" {
		t.Fatalf("command and dir: %+v", got.Tool)
	}
	// The deprecated fields are copies of the tool facts.
	if got.Command != got.Tool.Command || got.Dir != got.Tool.Dir {
		t.Fatalf("deprecated command and dir: %q, %q", got.Command, got.Dir)
	}
}

func TestReadClaudeToolFacts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	data := strings.Join([]string{
		`{"type":"user","sessionId":"s-1","cwd":"/work/acme","timestamp":"2026-12-10T10:00:00Z","message":{"role":"user","content":"read the guide"}}`,
		`{"type":"assistant","sessionId":"s-1","cwd":"/work/acme","timestamp":"2026-12-10T10:00:01Z","message":{"id":"msg_1","model":"m","content":[{"type":"tool_use","id":"toolu_r","name":"Read","input":{"file_path":"/work/acme/guide.md"}},{"type":"tool_use","id":"toolu_s","name":"Skill","input":{"skill":"acme-check","args":"run"}}]}}`,
		`{"type":"user","sessionId":"s-1","cwd":"/work/acme","timestamp":"2026-12-10T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_r","content":"ok"},{"type":"tool_result","tool_use_id":"toolu_s","content":"ok"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	tools := map[string]*ToolEvent{}
	for _, ev := range tlTestToolEvents(tlTestRead(t, path, TranscriptOptions{Final: true})) {
		tools[ev.Tool.ID] = ev.Tool
	}
	read := tools["toolu_r"]
	if read == nil || read.Kind != ToolRead || read.File != "/work/acme/guide.md" || read.Command != "" || len(read.Paths) != 0 {
		t.Fatalf("read: %+v", read)
	}
	skill := tools["toolu_s"]
	if skill == nil || skill.Kind != ToolOther || skill.Skill != "acme-check" {
		t.Fatalf("skill: %+v", skill)
	}
}

func BenchmarkReadClaudeOnly(b *testing.B) {
	var sb strings.Builder
	pad := strings.Repeat("x", 180)
	for range 49000 {
		sb.WriteString(`{"type":"assistant","sessionId":"s-1","cwd":"/work/app","timestamp":"2026-12-10T10:00:01Z","message":{"id":"msg_t","model":"m","content":[{"type":"text","text":"` + pad + `"}]}}` + "\n")
	}
	for range 500 {
		sb.WriteString(`{"type":"assistant","sessionId":"s-1","cwd":"/work/app","timestamp":"2026-12-10T10:00:01Z","message":{"id":"msg_1","model":"m","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}}` + "\n")
		sb.WriteString(`{"type":"user","sessionId":"s-1","cwd":"/work/app","timestamp":"2026-12-10T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}}` + "\n")
	}
	path := filepath.Join(b.TempDir(), "bench.jsonl")
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	tr := Transcript{Harness: Claude, Path: path}
	o := TranscriptOptions{Final: true, Only: []ToolKind{ToolExec}}
	b.ResetTimer()
	for range b.N {
		r, err := ReadTranscript(context.Background(), tr, TranscriptCursor{}, o)
		if err != nil {
			b.Fatal(err)
		}
		if len(r.Events) != 500 {
			b.Fatalf("events = %d", len(r.Events))
		}
	}
}
