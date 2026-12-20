package agentwire

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func tcTestMain(t *testing.T) TranscriptRead {
	t.Helper()
	return trTestRead(t, Transcript{Harness: Codex, Path: trTestPath("codex", "rollout-0.177.4", "main.jsonl")},
		TranscriptOptions{Final: true})
}

func tcTestOld(t *testing.T) TranscriptRead {
	t.Helper()
	return trTestRead(t, Transcript{Harness: Codex, Path: trTestPath("codex", "rollout-0.151.0", "old.jsonl")},
		TranscriptOptions{Final: true})
}

func tcTestSub(t *testing.T) TranscriptRead {
	t.Helper()
	return trTestRead(t, Transcript{Harness: Codex, Path: trTestPath("codex", "rollout-0.177.4", "sub.jsonl")},
		TranscriptOptions{Final: true})
}

func tcTestUsage(t *testing.T, r TranscriptRead) []TranscriptEvent {
	t.Helper()
	var out []TranscriptEvent
	for _, ev := range r.Events {
		if ev.Type == EventUsage && !ev.Aside {
			out = append(out, ev)
		}
	}
	return out
}

func tcTestTools(t *testing.T, r TranscriptRead) map[string]TranscriptEvent {
	t.Helper()
	out := map[string]TranscriptEvent{}
	for _, ev := range r.Events {
		if ev.Type == EventTool && ev.Tool != nil {
			out[ev.Tool.ID] = ev
		}
	}
	return out
}

func TestReadCodexUsageRecords(t *testing.T) {
	r := tcTestMain(t)
	usages := tcTestUsage(t, r)
	if len(usages) != 3 {
		t.Fatalf("got %d usage events: %+v", len(usages), usages)
	}
	want := []Usage{
		{Input: 800, Output: 100, CacheRead: 200, CacheCreation: 50, Reasoning: 20, Model: "model-a", MessageID: "resp-1"},
		{Input: 500, Output: 50, Reasoning: 10, Model: "model-a", MessageID: "resp-2"},
		{Input: 300, Output: 30, Reasoning: 5, Model: "model-a", MessageID: "resp-3"},
	}
	for i, u := range usages {
		if u.Usage == nil || *u.Usage != want[i] {
			t.Fatalf("usage %d = %+v, want %+v", i, u.Usage, want[i])
		}
		if u.ID != want[i].MessageID {
			t.Fatalf("usage %d id = %q", i, u.ID)
		}
	}
	if !usages[0].Start.Equal(trTestAt(t, "2026-12-17T10:00:02.050Z")) ||
		!usages[0].At.Equal(trTestAt(t, "2026-12-17T10:00:02.100Z")) {
		t.Fatalf("resp-1 interval: %s %s", usages[0].Start, usages[0].At)
	}
	if !usages[1].Start.Equal(trTestAt(t, "2026-12-17T10:00:05.200Z")) ||
		!usages[1].At.Equal(trTestAt(t, "2026-12-17T10:00:06.000Z")) {
		t.Fatalf("resp-2 interval: %s %s", usages[1].Start, usages[1].At)
	}
	if !usages[2].Start.Equal(trTestAt(t, "2026-12-17T10:00:09.000Z")) ||
		!usages[2].At.Equal(trTestAt(t, "2026-12-17T10:00:10.000Z")) {
		t.Fatalf("resp-3 interval: %s %s", usages[2].Start, usages[2].At)
	}
	// The sum of the events equals the last thread total, and the compacted copy adds nothing.
	var sum Usage
	for _, u := range usages {
		addTranscriptUsage(&sum, *u.Usage)
	}
	wantSum := Usage{Input: 1600, Output: 180, CacheRead: 200, CacheCreation: 50, Reasoning: 35}
	if sum != wantSum {
		t.Fatalf("sum = %+v, want %+v", sum, wantSum)
	}
	for _, ev := range r.Events {
		if ev.Usage != nil && ev.Usage.MessageID == "resp-compacted" {
			t.Fatalf("compacted record counted: %+v", ev)
		}
	}
}

func TestReadCodexTokenCountFallback(t *testing.T) {
	r := tcTestOld(t)
	usages := tcTestUsage(t, r)
	if len(usages) != 2 {
		t.Fatalf("got %d usage events: %+v", len(usages), usages)
	}
	want := []Usage{
		{Input: 100, Output: 20, Reasoning: 2, Model: "model-old", MessageID: trTestOldID + ":o6"},
		{Input: 50, Output: 10, Reasoning: 2, Model: "model-old", MessageID: trTestOldID + ":o8"},
	}
	for i, u := range usages {
		if u.Usage == nil || *u.Usage != want[i] {
			t.Fatalf("usage %d = %+v, want %+v", i, u.Usage, want[i])
		}
		if !u.Start.Equal(trTestAt(t, "2026-12-17T10:00:01.500Z")) {
			t.Fatalf("usage %d start = %s", i, u.Start)
		}
	}
}

func TestReadCodexTurns(t *testing.T) {
	r := tcTestMain(t)
	var results []TranscriptEvent
	for _, ev := range r.Events {
		if ev.Type == EventResult {
			results = append(results, ev)
		}
	}
	if len(results) != 2 {
		t.Fatalf("got %d results: %+v", len(results), results)
	}
	if results[0].Turn != 1 || results[0].Result.Subtype != "success" || !results[0].At.Equal(trTestAt(t, "2026-12-17T10:00:08.000Z")) {
		t.Fatalf("turn 1: %+v", results[0])
	}
	if want := (Usage{Input: 1300, Output: 150, CacheRead: 200, CacheCreation: 50, Reasoning: 30}); results[0].Result.Usage != want {
		t.Fatalf("turn 1 usage = %+v, want %+v", results[0].Result.Usage, want)
	}
	if results[1].Turn != 2 || results[1].Result.Subtype != "interrupted" || !results[1].At.Equal(trTestAt(t, "2026-12-17T10:00:11.000Z")) {
		t.Fatalf("turn 2: %+v", results[1])
	}
	if want := (Usage{Input: 300, Output: 30, Reasoning: 5}); results[1].Result.Usage != want {
		t.Fatalf("turn 2 usage = %+v, want %+v", results[1].Result.Usage, want)
	}
}

func TestReadCodexToolNames(t *testing.T) {
	r := tcTestMain(t)
	tools := tcTestTools(t, r)
	if len(tools) != 7 {
		t.Fatalf("got %d tools: %v", len(tools), tools)
	}
	shell := tools["call-shell"]
	if shell.Tool == nil || shell.Tool.Name != "command" || shell.Tool.Kind != ToolExec || shell.Tool.Input != "ls -la" ||
		shell.Tool.Status != "completed" || shell.Tool.ExitCode == nil || *shell.Tool.ExitCode != 0 {
		t.Fatalf("shell: %+v", shell.Tool)
	}
	if !shell.Start.Equal(trTestAt(t, "2026-12-17T10:00:01.000Z")) || !shell.At.Equal(trTestAt(t, "2026-12-17T10:00:02.000Z")) {
		t.Fatalf("shell interval: %s %s", shell.Start, shell.At)
	}
	write := tools["call-write"]
	if write.Tool.Name != "write_stdin" || write.Tool.Kind != ToolExec || write.Tool.Input != `{"session_id":1}` ||
		write.Tool.Status != "completed" {
		t.Fatalf("write_stdin: %+v", write.Tool)
	}
	mcp := tools["call-mcp"]
	if mcp.Tool.Name != "mcp:tool" || mcp.Tool.Kind != ToolMCP || mcp.Tool.Server != "srv" ||
		mcp.Tool.ServerTool != "tool" || mcp.Tool.Input != `{"k":"v"}` || mcp.Tool.Status != "completed" {
		t.Fatalf("mcp: %+v", mcp.Tool)
	}
	// The item record and the call output of one MCP call give the same facts.
	for _, ev := range r.Events {
		if ev.Type == EventTool && ev.Tool != nil && ev.Tool.ID == "call-mcp" &&
			(ev.Tool.Server != "srv" || ev.Tool.ServerTool != "tool") {
			t.Fatalf("mcp event: %+v", ev.Tool)
		}
	}
	edit := tools["call-edit"]
	if edit.Tool.Name != "fileChange" || edit.Tool.Kind != ToolEdit || edit.Tool.Input != "" ||
		!reflect.DeepEqual(edit.Tool.Paths, []string{"/work/app/a.go", "/work/app/b.go"}) {
		t.Fatalf("fileChange: %+v", edit.Tool)
	}
	web := tools["ws-1"]
	if web.Tool.Name != "web_search" || web.Tool.Kind != ToolSearch || web.Tool.Input != "" {
		t.Fatalf("web search: %+v", web.Tool)
	}
	if !web.Start.Equal(trTestAt(t, "2026-12-17T10:00:04.500Z")) || !web.At.Equal(trTestAt(t, "2026-12-17T10:00:04.600Z")) {
		t.Fatalf("web search interval: %s %s", web.Start, web.At)
	}
	spawn := tools["call-spawn"]
	if spawn.Tool.Name != "multi_agent_v1__spawn_agent" || spawn.Tool.Input != `{"message":"<text>"}` ||
		!spawn.SubAgent || !reflect.DeepEqual(spawn.SubSessions, []string{trTestCodexSubID}) {
		t.Fatalf("spawn: %+v %+v", spawn.Tool, spawn.SubSessions)
	}
	open := tools["call-open"]
	if open.Tool.Name != "command" || open.Tool.Kind != ToolExec || open.Tool.Input != "sleep 1" ||
		open.Tool.Status != "cancelled" {
		t.Fatalf("open call: %+v", open.Tool)
	}
}

func TestCodexLiveAndStoredNames(t *testing.T) {
	r := tcTestMain(t)
	tools := tcTestTools(t, r)
	p := &codexProtocol{}
	live := p.parseItem("item/completed", map[string]any{"item": map[string]any{
		"type": "commandExecution", "id": "call-shell", "command": "ls -la", "exitCode": 0,
	}})
	if len(live) != 1 || live[0].Tool == nil {
		t.Fatalf("live shell: %+v", live)
	}
	stored := tools["call-shell"]
	if live[0].Tool.Name != stored.Tool.Name || live[0].Tool.Kind != stored.Tool.Kind || live[0].Tool.Input != stored.Tool.Input {
		t.Fatalf("live %+v vs stored %+v", live[0].Tool, stored.Tool)
	}
	live = p.parseItem("item/completed", map[string]any{"item": map[string]any{
		"type": "mcpToolCall", "id": "call-mcp", "server": "srv", "tool": "tool", "arguments": map[string]any{"k": "v"},
	}})
	if len(live) != 1 || live[0].Tool == nil || live[0].Tool.Server != "srv" {
		t.Fatalf("live mcp: %+v", live)
	}
	stored = tools["call-mcp"]
	if live[0].Tool.Name != stored.Tool.Name || live[0].Tool.Kind != stored.Tool.Kind ||
		live[0].Tool.Input != stored.Tool.Input || live[0].Tool.Server != stored.Tool.Server {
		t.Fatalf("live %+v vs stored %+v", live[0].Tool, stored.Tool)
	}
}

func TestReadCodexSubagentInfo(t *testing.T) {
	r := tcTestSub(t)
	info := r.Info
	if info.ID != trTestCodexSubID || info.Parent != trTestCodexMainID || info.Root != trTestCodexMainID ||
		info.Agent != "Scout" || info.AgentType != "planner" || info.Cwd != "/work/app" || info.Version != "0.177.4" ||
		!info.Started.Equal(trTestAt(t, "2026-12-17T10:00:05.050Z")) {
		t.Fatalf("info: %+v", info)
	}
	if len([]rune(info.Task)) != 200 || info.Task == "" {
		t.Fatalf("task len %d: %q", len([]rune(info.Task)), info.Task)
	}
	b, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var got TranscriptInfo
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, info) {
		t.Fatalf("round trip: %+v vs %+v", got, info)
	}
}

func TestReadCodexCommandDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-2026-12-17T10-00-00-"+trTestCodexMainID+".jsonl")
	data := strings.Join([]string{
		`{"timestamp":"2026-12-17T10:00:00.000Z","ordinal":0,"type":"session_meta","payload":{"id":"` + trTestCodexMainID + `","cwd":"/work/app","originator":"codex-tui","cli_version":"0.177.4"}}`,
		`{"timestamp":"2026-12-17T10:00:00.100Z","ordinal":1,"type":"turn_context","payload":{"cwd":"/work/app","model":"m"}}`,
		`{"timestamp":"2026-12-17T10:00:01.000Z","ordinal":2,"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"ls -la\",\"workdir\":\"/work/a\"}","call_id":"c1"}}`,
		`{"timestamp":"2026-12-17T10:00:02.000Z","ordinal":3,"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"ok"}}`,
		`{"timestamp":"2026-12-17T10:00:03.000Z","ordinal":4,"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{\"command\":[\"/bin/bash\",\"-lc\",\"echo hi\"],\"workdir\":\"/work/b\"}","call_id":"c2"}}`,
		`{"timestamp":"2026-12-17T10:00:04.000Z","ordinal":5,"type":"response_item","payload":{"type":"function_call_output","call_id":"c2","output":"ok"}}`,
		`{"timestamp":"2026-12-17T10:00:05.000Z","ordinal":6,"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"pwd\"}","call_id":"c3"}}`,
		`{"timestamp":"2026-12-17T10:00:06.000Z","ordinal":7,"type":"response_item","payload":{"type":"function_call_output","call_id":"c3","output":"ok"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	r := trTestRead(t, Transcript{Harness: Codex, Path: path}, TranscriptOptions{Final: true})
	if r.Info.Origin != "codex-tui" {
		t.Fatalf("origin = %q", r.Info.Origin)
	}
	tools := tcTestTools(t, r)
	check := func(id, cmd, dir string) {
		t.Helper()
		ev := tools[id]
		if ev.Tool == nil || ev.Tool.Command != cmd || ev.Tool.Dir != dir {
			t.Fatalf("%s: %+v", id, ev.Tool)
		}
		// The deprecated fields are copies of the tool facts.
		if ev.Command != cmd || ev.Dir != dir {
			t.Fatalf("%s: deprecated command and dir: %q, %q", id, ev.Command, ev.Dir)
		}
	}
	check("c1", "ls -la", "/work/a")
	check("c2", "echo hi", "/work/b")
	check("c3", "pwd", "/work/app")
}
