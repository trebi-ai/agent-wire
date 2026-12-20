package agentwire

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sqlite "modernc.org/sqlite"
)

func tdTestOpenCodeHomeAt(t *testing.T, home, fixture string) string {
	t.Helper()
	path := openCodeDBPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile(trTestPath("opencode", fixture, "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := os.ReadFile(trTestPath("opencode", fixture, "rows.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatalf("schema: %v", err)
	}
	if _, err := db.Exec(string(rows)); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return home
}

func tdTestOpenCodeHome(t *testing.T, fixture string) string {
	t.Helper()
	return tdTestOpenCodeHomeAt(t, t.TempDir(), fixture)
}

func tdTestOpenCodeTools(r TranscriptRead) map[string]TranscriptEvent {
	out := map[string]TranscriptEvent{}
	for _, ev := range r.Events {
		if ev.Type == EventTool && ev.Tool != nil {
			out[ev.Tool.ID] = ev
		}
	}
	return out
}

func tdTestOpenCodeUsages(r TranscriptRead) []TranscriptEvent {
	var out []TranscriptEvent
	for _, ev := range r.Events {
		if ev.Type == EventUsage {
			out = append(out, ev)
		}
	}
	return out
}

func tdTestOpenCodeResults(r TranscriptRead) []TranscriptEvent {
	var out []TranscriptEvent
	for _, ev := range r.Events {
		if ev.Type == EventResult {
			out = append(out, ev)
		}
	}
	return out
}

func tdTestOpenCodeUpdateMessage(t *testing.T, dbPath, id string, update func(map[string]any)) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var raw string
	if err := db.QueryRow(`SELECT data FROM session_message WHERE id = ?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}
	update(data)
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE session_message SET data = ? WHERE id = ?`, string(b), id); err != nil {
		t.Fatal(err)
	}
}

func tdTestOpenCodeUpdatePart(t *testing.T, dbPath, callID string, update func(map[string]any)) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var raw string
	if err := db.QueryRow(`SELECT data FROM session_part WHERE call_id = ?`, callID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}
	update(data)
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE session_part SET data = ? WHERE call_id = ?`, string(b), callID); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeV2Read(t *testing.T) {
	home := tdTestOpenCodeHome(t, "db-v2-2.0.0")
	tr, err := FindTranscript(OpenCode2, home, "ses_main")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Harness != OpenCode2 || tr.ID != "ses_main" || tr.Path != openCodeDBPath(home) || tr.Size != 0 ||
		!tr.ModTime.Equal(time.UnixMilli(1797501609000).UTC()) {
		t.Fatalf("transcript: %+v", tr)
	}
	child, err := FindTranscript(OpenCode2, home, "ses_child")
	if err != nil || child.Parent != "ses_main" || child.Harness != OpenCode2 {
		t.Fatalf("child: %+v %v", child, err)
	}
	r := trTestRead(t, tr, TranscriptOptions{Final: true, Text: true})
	info := r.Info
	if info.ID != "ses_main" || info.Cwd != "/work/app" || info.Version != "2.0.0" ||
		info.AgentType != "build" || info.Parent != "" || info.Root != "" || info.Task != "" ||
		info.Model != "model-b" || !info.Started.Equal(time.UnixMilli(1797501600000).UTC()) {
		t.Fatalf("info: %+v", info)
	}
	if len(r.Events) == 0 || r.Events[0].Type != EventInit || r.Events[0].SessionID != "ses_main" {
		t.Fatalf("init: %+v", r.Events)
	}

	usages := tdTestOpenCodeUsages(r)
	if len(usages) != 3 {
		t.Fatalf("got %d usages: %+v", len(usages), usages)
	}
	wantUsage := []Usage{
		{Input: 100, Output: 24, CacheRead: 10, CacheCreation: 5, Reasoning: 4, CostUSD: 0.01, Model: "model-a", MessageID: "msg_asst1"},
		{Input: 50, Output: 11, CacheRead: 2, Reasoning: 1, CostUSD: 0.005, Model: "model-a", MessageID: "msg_asst2"},
		{Input: 7, Output: 3, CostUSD: 0.001, Model: "model-b", MessageID: "msg_open"},
	}
	for i, u := range usages {
		if u.Usage == nil || *u.Usage != wantUsage[i] {
			t.Fatalf("usage %d = %+v, want %+v", i, u.Usage, wantUsage[i])
		}
		if u.ID != wantUsage[i].MessageID {
			t.Fatalf("usage %d id = %q", i, u.ID)
		}
	}
	if !usages[0].Start.Equal(time.UnixMilli(1797501602000).UTC()) ||
		!usages[0].At.Equal(time.UnixMilli(1797501603000).UTC()) {
		t.Fatalf("usage interval: %s %s", usages[0].Start, usages[0].At)
	}

	tools := tdTestOpenCodeTools(r)
	if len(tools) != 5 {
		t.Fatalf("got %d tools: %v", len(tools), tools)
	}
	shell := tools["call_shell"]
	if shell.Tool == nil || shell.Tool.Name != "shell" || shell.Tool.Kind != ToolExec ||
		shell.Tool.Input != `{"command":"ls","description":"\u003ctext\u003e"}` ||
		shell.Tool.Status != "completed" || shell.Tool.ExitCode == nil || *shell.Tool.ExitCode != 0 {
		t.Fatalf("shell: %+v", shell.Tool)
	}
	if !shell.Start.Equal(time.UnixMilli(1797501602200).UTC()) ||
		!shell.At.Equal(time.UnixMilli(1797501602500).UTC()) {
		t.Fatalf("shell interval: %s %s", shell.Start, shell.At)
	}
	sub := tools["call_sub"]
	if sub.Tool == nil || sub.Tool.Name != "subagent" || sub.Tool.Status != "completed" ||
		!sub.SubAgent || !reflect.DeepEqual(sub.SubSessions, []string{"ses_child"}) {
		t.Fatalf("subagent: %+v %v", sub.Tool, sub.SubSessions)
	}
	mcp := tools["call_mcp"]
	if mcp.Tool == nil || mcp.Tool.Name != "dev-browser-mcp_browser_snapshot" || mcp.Tool.Kind != ToolMCP ||
		mcp.Tool.Input != `{"k":"v"}` || mcp.Tool.Status != "completed" {
		t.Fatalf("mcp: %+v", mcp.Tool)
	}
	failed := tools["call_err"]
	if failed.Tool == nil || failed.Tool.Name != "read" || failed.Tool.Status != "failed" {
		t.Fatalf("error tool: %+v", failed.Tool)
	}
	running := tools["call_running"]
	if running.Tool == nil || running.Tool.Name != "shell" || running.Tool.Status != "cancelled" {
		t.Fatalf("running tool: %+v", running.Tool)
	}

	var users, assistants int
	for _, ev := range r.Events {
		switch ev.Type {
		case EventUser:
			if ev.Text != "<text>" {
				t.Fatalf("user text: %+v", ev)
			}
			users++
		case EventAssistant:
			if ev.Text != "<text>" {
				t.Fatalf("assistant text: %+v", ev)
			}
			assistants++
		}
	}
	if users != 2 || assistants != 3 {
		t.Fatalf("users=%d assistants=%d", users, assistants)
	}
	results := tdTestOpenCodeResults(r)
	if len(results) != 2 {
		t.Fatalf("results: %+v", results)
	}
	if results[0].Turn != 1 || results[0].Result.Subtype != "success" ||
		!results[0].At.Equal(time.UnixMilli(1797501604000).UTC()) {
		t.Fatalf("turn 1: %+v", results[0])
	}
	wantTurn1 := Usage{Input: 150, Output: 35, CacheRead: 12, CacheCreation: 5, Reasoning: 5, CostUSD: 0.015}
	if results[0].Result.Usage != wantTurn1 {
		t.Fatalf("turn 1 usage = %+v, want %+v", results[0].Result.Usage, wantTurn1)
	}
	if results[1].Turn != 2 || results[1].Result.Subtype != "success" ||
		results[1].Result.Usage != (Usage{Input: 7, Output: 3, CostUSD: 0.001}) {
		t.Fatalf("turn 2: %+v", results[1])
	}

	// The child session reports the main session as root and keeps a clipped task title.
	childRead := trTestRead(t, child, TranscriptOptions{Final: true})
	if childRead.Info.Parent != "ses_main" || childRead.Info.Root != "ses_main" ||
		childRead.Info.AgentType != "explore" || len([]rune(childRead.Info.Task)) != 200 {
		t.Fatalf("child info: %+v", childRead.Info)
	}
}

func TestOpenCodeV1Read(t *testing.T) {
	home := tdTestOpenCodeHome(t, "db-v1-1.18.21")
	tr, err := FindTranscript(OpenCode, home, "ses_v1_main")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Harness != OpenCode || tr.ID != "ses_v1_main" || tr.Path != openCodeDBPath(home) || tr.Size != 0 ||
		!tr.ModTime.Equal(time.UnixMilli(1797501609000).UTC()) {
		t.Fatalf("transcript: %+v", tr)
	}
	child, err := FindTranscript(OpenCode, home, "ses_v1_child")
	if err != nil || child.Parent != "ses_v1_main" || child.Harness != OpenCode {
		t.Fatalf("child: %+v %v", child, err)
	}
	r := trTestRead(t, tr, TranscriptOptions{Final: true, Text: true})
	if r.Info.ID != "ses_v1_main" || r.Info.Cwd != "/work/app" || r.Info.Version != "1.18.21" ||
		r.Info.AgentType != "build" || r.Info.Model != "model-b" || r.Info.Task != "" {
		t.Fatalf("info: %+v", r.Info)
	}
	usages := tdTestOpenCodeUsages(r)
	if len(usages) != 3 {
		t.Fatalf("got %d usages: %+v", len(usages), usages)
	}
	wantUsage := []Usage{
		{Input: 100, Output: 24, CacheRead: 10, CacheCreation: 5, Reasoning: 4, CostUSD: 0.01, Model: "model-a", MessageID: "msg_v1_asst1"},
		{Input: 50, Output: 11, CacheRead: 2, Reasoning: 1, CostUSD: 0.005, Model: "model-a", MessageID: "msg_v1_asst2"},
		{Input: 7, Output: 3, CostUSD: 0.001, Model: "model-b", MessageID: "msg_v1_open"},
	}
	for i, u := range usages {
		if u.Usage == nil || *u.Usage != wantUsage[i] {
			t.Fatalf("usage %d = %+v, want %+v", i, u.Usage, wantUsage[i])
		}
	}
	tools := tdTestOpenCodeTools(r)
	if len(tools) != 5 {
		t.Fatalf("got %d tools: %v", len(tools), tools)
	}
	bash := tools["call_v1_bash"]
	if bash.Tool == nil || bash.Tool.Name != "bash" || bash.Tool.Kind != ToolExec ||
		bash.Tool.Input != `{"command":"ls","description":"\u003ctext\u003e"}` ||
		bash.Tool.Status != "completed" {
		t.Fatalf("bash: %+v", bash.Tool)
	}
	if !bash.Start.Equal(time.UnixMilli(1797501602200).UTC()) ||
		!bash.At.Equal(time.UnixMilli(1797501602500).UTC()) {
		t.Fatalf("bash interval: %s %s", bash.Start, bash.At)
	}
	task := tools["call_v1_task"]
	if task.Tool == nil || task.Tool.Name != "task" || !task.SubAgent || task.Tool.Status != "completed" ||
		len(task.SubSessions) != 0 {
		t.Fatalf("task: %+v %v", task.Tool, task.SubSessions)
	}
	mcp := tools["call_v1_mcp"]
	if mcp.Tool == nil || mcp.Tool.Name != "dev-browser-mcp_browser_snapshot" || mcp.Tool.Kind != ToolMCP ||
		mcp.Tool.Status != "completed" {
		t.Fatalf("mcp: %+v", mcp.Tool)
	}
	failed := tools["call_v1_err"]
	if failed.Tool == nil || failed.Tool.Name != "read" || failed.Tool.Status != "failed" {
		t.Fatalf("error tool: %+v", failed.Tool)
	}
	running := tools["call_v1_run"]
	if running.Tool == nil || running.Tool.Name != "bash" || running.Tool.Status != "cancelled" {
		t.Fatalf("running tool: %+v", running.Tool)
	}
	results := tdTestOpenCodeResults(r)
	if len(results) != 2 || results[0].Turn != 1 || results[1].Turn != 2 {
		t.Fatalf("results: %+v", results)
	}
	wantTurn1 := Usage{Input: 150, Output: 35, CacheRead: 12, CacheCreation: 5, Reasoning: 5, CostUSD: 0.015}
	if results[0].Result.Usage != wantTurn1 {
		t.Fatalf("turn 1 usage = %+v, want %+v", results[0].Result.Usage, wantTurn1)
	}
	if results[1].Result.Usage != (Usage{Input: 7, Output: 3, CostUSD: 0.001}) {
		t.Fatalf("turn 2 usage = %+v", results[1].Result.Usage)
	}
	var users, assistants int
	for _, ev := range r.Events {
		if ev.Type == EventUser && ev.Text == "<text>" {
			users++
		}
		if ev.Type == EventAssistant && ev.Text == "<text>" {
			assistants++
		}
	}
	if users != 2 || assistants != 3 {
		t.Fatalf("users=%d assistants=%d", users, assistants)
	}
	childRead := trTestRead(t, child, TranscriptOptions{Final: true})
	if childRead.Info.Parent != "ses_v1_main" || childRead.Info.Root != "ses_v1_main" ||
		len([]rune(childRead.Info.Task)) != 200 {
		t.Fatalf("child info: %+v", childRead.Info)
	}
}

func TestOpenCodeToolStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture string
		harness Harness
		sid     string
		callID  string
	}{
		{"v2", "db-v2-2.0.0", OpenCode2, "ses_main", "call_running"},
		{"v1", "db-v1-1.18.21", OpenCode, "ses_v1_main", "call_v1_run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := tdTestOpenCodeHome(t, tc.fixture)
			tr, err := FindTranscript(tc.harness, home, tc.sid)
			if err != nil {
				t.Fatal(err)
			}
			r := trTestRead(t, tr, TranscriptOptions{Text: false})
			tools := tdTestOpenCodeTools(r)
			if _, ok := tools[tc.callID]; ok {
				t.Fatalf("running tool in first read: %+v", tools[tc.callID])
			}
			if len(tools) != 4 {
				t.Fatalf("got %d closed tools: %v", len(tools), tools)
			}
			r = trTestRead(t, tr, TranscriptOptions{Final: true})
			tools = tdTestOpenCodeTools(r)
			running := tools[tc.callID]
			if running.Tool == nil || running.Tool.Status != "cancelled" {
				t.Fatalf("final running tool: %+v", running.Tool)
			}
		})
	}
}

func TestOpenCodeShellFacts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture string
		harness Harness
		sid     string
		calls   [][2]string
	}{
		{"v2", "db-v2-2.0.0", OpenCode2, "ses_main", [][2]string{{"call_shell", "ls"}, {"call_running", "sleep 1"}}},
		{"v1", "db-v1-1.18.21", OpenCode, "ses_v1_main", [][2]string{{"call_v1_bash", "ls"}, {"call_v1_run", "sleep 1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := tdTestOpenCodeHome(t, tc.fixture)
			tr, err := FindTranscript(tc.harness, home, tc.sid)
			if err != nil {
				t.Fatal(err)
			}
			tools := tdTestOpenCodeTools(trTestRead(t, tr, TranscriptOptions{Final: true}))
			for _, c := range tc.calls {
				tool := tools[c[0]].Tool
				if tool == nil || tool.Kind != ToolExec || tool.Command != c[1] || tool.Dir != "" {
					t.Fatalf("%s: %+v", c[0], tool)
				}
			}
		})
	}
}

func TestOpenCodeHoldsOpenAssistant(t *testing.T) {
	home := tdTestOpenCodeHome(t, "db-v2-2.0.0")
	dbPath := openCodeDBPath(home)
	tr, err := FindTranscript(OpenCode2, home, "ses_main")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ReadTranscript(context.Background(), tr, TranscriptCursor{}, TranscriptOptions{Text: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Cursor.Row != 4 {
		t.Fatalf("cursor row = %d, want 4", r.Cursor.Row)
	}
	for _, u := range tdTestOpenCodeUsages(r) {
		if u.Usage != nil && u.Usage.MessageID == "msg_open" {
			t.Fatalf("open assistant in first read: %+v", u)
		}
	}
	if got := len(tdTestOpenCodeResults(r)); got != 1 {
		t.Fatalf("first read results = %d", got)
	}

	tdTestOpenCodeUpdateMessage(t, dbPath, "msg_open", func(data map[string]any) {
		tm, _ := data["time"].(map[string]any)
		tm["completed"] = int64(1797501606000)
	})
	r2, err := ReadTranscript(context.Background(), tr, r.Cursor, TranscriptOptions{Text: true})
	if err != nil {
		t.Fatal(err)
	}
	if r2.Cursor.Row != 5 {
		t.Fatalf("second cursor row = %d, want 5", r2.Cursor.Row)
	}
	var opens []TranscriptEvent
	for _, ev := range r2.Events {
		if ev.Type == EventUsage && ev.Usage != nil && ev.Usage.MessageID == "msg_open" {
			opens = append(opens, ev)
		}
		if ev.Type == EventUsage && ev.Usage != nil && ev.Usage.MessageID == "msg_asst1" {
			t.Fatalf("earlier usage repeated: %+v", ev)
		}
	}
	if len(opens) != 1 || opens[0].Usage.Input != 7 || opens[0].Usage.Output != 3 ||
		!opens[0].At.Equal(time.UnixMilli(1797501606000).UTC()) {
		t.Fatalf("open usage: %+v", opens)
	}
	results := tdTestOpenCodeResults(r2)
	if len(results) != 1 || results[0].Turn != 2 || results[0].Result.Subtype != "success" ||
		results[0].Result.Usage != (Usage{Input: 7, Output: 3, CostUSD: 0.001}) {
		t.Fatalf("second read results: %+v", results)
	}
	var texts int
	for _, ev := range r2.Events {
		if ev.Type == EventAssistant && ev.Text == "<text>" {
			texts++
		}
	}
	if texts != 1 {
		t.Fatalf("open assistant text count = %d", texts)
	}

	// A running tool part is held until its row changes, then comes in a later read.
	tdTestOpenCodeUpdatePart(t, dbPath, "call_running", func(data map[string]any) {
		state, _ := data["state"].(map[string]any)
		state["status"] = "completed"
		tm, _ := data["time"].(map[string]any)
		tm["completed"] = int64(1797501607000)
	})
	r3, err := ReadTranscript(context.Background(), tr, r2.Cursor, TranscriptOptions{Text: true})
	if err != nil {
		t.Fatal(err)
	}
	tools := tdTestOpenCodeTools(r3)
	if len(tools) != 1 {
		t.Fatalf("pending resolution tools: %+v", tools)
	}
	done := tools["call_running"]
	if done.Tool == nil || done.Tool.Status != "completed" ||
		!done.At.Equal(time.UnixMilli(1797501607000).UTC()) {
		t.Fatalf("resolved tool: %+v", done.Tool)
	}
	if r3.Cursor.Row != 5 {
		t.Fatalf("third cursor row = %d", r3.Cursor.Row)
	}
}

func TestOpenCodeFinalReadsOpenRow(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture string
		harness Harness
		sid     string
		msgID   string
	}{
		{"v2", "db-v2-2.0.0", OpenCode2, "ses_main", "msg_open"},
		{"v1", "db-v1-1.18.21", OpenCode, "ses_v1_main", "msg_v1_open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := tdTestOpenCodeHome(t, tc.fixture)
			tr, err := FindTranscript(tc.harness, home, tc.sid)
			if err != nil {
				t.Fatal(err)
			}
			r := trTestRead(t, tr, TranscriptOptions{Final: true})
			found := false
			for _, u := range tdTestOpenCodeUsages(r) {
				if u.Usage != nil && u.Usage.MessageID == tc.msgID {
					found = true
					if u.Usage.Input != 7 || u.Usage.Output != 3 || u.Usage.CostUSD != 0.001 ||
						u.At.IsZero() {
						t.Fatalf("open usage: %+v", u.Usage)
					}
				}
			}
			if !found {
				t.Fatalf("open row usage not found: %+v", r.Events)
			}
			results := tdTestOpenCodeResults(r)
			if len(results) != 2 || results[1].Turn != 2 ||
				results[1].Result.Usage != (Usage{Input: 7, Output: 3, CostUSD: 0.001}) {
				t.Fatalf("results: %+v", results)
			}
		})
	}
}

func TestOpenCodeSchemaUnknown(t *testing.T) {
	home := tdTestOpenCodeHome(t, "db-v2-2.0.0")
	path := openCodeDBPath(home)
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP INDEX IF EXISTS session_message_session_seq_idx`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE session_message DROP COLUMN seq`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	ctx := context.Background()
	rdb, err := openOpenCodeDB(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openCodeSchema(ctx, rdb); !errors.Is(err, ErrTranscriptFormat) {
		t.Fatalf("openCodeSchema error = %v", err)
	}
	rdb.Close()

	_, err = FindTranscript(OpenCode2, home, "ses_main")
	if !errors.Is(err, ErrTranscriptFormat) {
		t.Fatalf("Find error = %v", err)
	}
	for _, part := range []string{"session_message", "seq", "20261211112203_session_asset"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("error %q does not name %q", err, part)
		}
	}

	// A database with no known tables gives the schema-not-known error.
	home2 := t.TempDir()
	path2 := openCodeDBPath(home2)
	if err := os.MkdirAll(filepath.Dir(path2), 0o755); err != nil {
		t.Fatal(err)
	}
	db2, err := sql.Open("sqlite", "file:"+path2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db2.Exec(`CREATE TABLE migration (id text PRIMARY KEY, time_completed integer NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db2.Exec(`INSERT INTO migration VALUES ('20261211112203_session_asset', 1797532386387)`); err != nil {
		t.Fatal(err)
	}
	db2.Close()
	_, err = FindTranscript(OpenCode, home2, "ses_missing")
	if !errors.Is(err, ErrTranscriptFormat) || !strings.Contains(err.Error(), "opencode schema not known") ||
		!strings.Contains(err.Error(), "20261211112203_session_asset") {
		t.Fatalf("no-schema error = %v", err)
	}
}

func TestOpenCodeReadOnly(t *testing.T) {
	home := tdTestOpenCodeHome(t, "db-v2-2.0.0")
	path := openCodeDBPath(home)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fiBefore, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := FindTranscript(OpenCode2, home, "ses_main")
	if err != nil {
		t.Fatal(err)
	}
	trTestRead(t, tr, TranscriptOptions{Final: true, Text: true})
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("database bytes changed")
	}
	fiAfter, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !fiBefore.ModTime().Equal(fiAfter.ModTime()) {
		t.Fatalf("modification time changed: %s -> %s", fiBefore.ModTime(), fiAfter.ModTime())
	}
	if _, err := os.Stat(path + "-journal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal file exists: %v", err)
	}
}

func TestOpenCodeWAL(t *testing.T) {
	home := tdTestOpenCodeHome(t, "db-v2-2.0.0")
	path := openCodeDBPath(home)
	w, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SetMaxOpenConns(1)
	var mode string
	if err := w.QueryRow(`PRAGMA journal_mode=WAL`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal mode = %q", mode)
	}
	if _, err := w.Exec(`INSERT INTO session_v2 (id, parent_id, directory, title, version, agent, model, time_created, time_updated)
		VALUES ('ses_wal', NULL, '/work/app', 'WAL', '2.0.0', 'build', '{"id":"model-a"}', 1797501610000, 1797501611000)`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Exec(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data)
		VALUES ('msg_wal_1', 'ses_wal', 'user', 1, 1797501610000, 1797501610000, '{"time":{"created":1797501610000},"text":"<text>"}')`); err != nil {
		t.Fatal(err)
	}
	tx, err := w.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data)
		VALUES ('msg_wal_2', 'ses_wal', 'user', 2, 1797501612000, 1797501612000, '{"time":{"created":1797501612000},"text":"<text>"}')`); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	tr, err := FindTranscript(OpenCode2, home, "ses_wal")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ReadTranscript(context.Background(), tr, TranscriptCursor{}, TranscriptOptions{Text: true})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("read waited %s behind a writer transaction", elapsed)
	}
	var users []string
	for _, ev := range r.Events {
		if ev.Type == EventUser {
			users = append(users, ev.ID)
		}
	}
	if !reflect.DeepEqual(users, []string{"msg_wal_1"}) {
		t.Fatalf("users = %v", users)
	}
	if r.Cursor.Row != 1 {
		t.Fatalf("cursor row = %d, want 1", r.Cursor.Row)
	}
}

func TestOpenCodeListAndFind(t *testing.T) {
	home := tdTestOpenCodeHome(t, "db-v2-2.0.0")
	path := openCodeDBPath(home)
	if got, err := FindTranscript(OpenCode2, home, "nope"); !errors.Is(err, ErrNoTranscript) {
		t.Fatalf("unknown id: %+v %v", got, err)
	}
	if _, err := FindTranscript(OpenCode2, home, "a*b"); !errors.Is(err, ErrNoTranscript) {
		t.Fatalf("bad id: %v", err)
	}
	tr, err := FindTranscript(OpenCode2, home, "ses_main")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Size != 0 || !tr.ModTime.Equal(time.UnixMilli(1797501609000).UTC()) || tr.Harness != OpenCode2 {
		t.Fatalf("main transcript: %+v", tr)
	}
	child, err := FindTranscript(OpenCode2, home, "ses_child")
	if err != nil || child.Parent != "ses_main" || child.Size != 0 ||
		!child.ModTime.Equal(time.UnixMilli(1797501601000).UTC()) {
		t.Fatalf("child transcript: %+v %v", child, err)
	}
	for _, h := range []Harness{OpenCode, OpenCode2} {
		list, err := ListTranscripts(h, home, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 2 || list[0].ID != "ses_child" || list[1].ID != "ses_main" {
			t.Fatalf("%s list: %+v", h, list)
		}
		for _, item := range list {
			if item.Path != path || item.Size != 0 || item.Harness != OpenCode2 {
				t.Fatalf("%s list item: %+v", h, item)
			}
		}
		list, err = ListTranscripts(h, home, time.UnixMilli(1797501601001).UTC())
		if err != nil || len(list) != 1 || list[0].ID != "ses_main" {
			t.Fatalf("%s since list: %+v %v", h, list, err)
		}
	}
	emptyHome := t.TempDir()
	if list, err := ListTranscripts(OpenCode2, emptyHome, time.Time{}); err != nil || len(list) != 0 {
		t.Fatalf("missing db list: %+v %v", list, err)
	}
	if _, err := FindTranscript(OpenCode2, emptyHome, "ses_main"); !errors.Is(err, ErrNoTranscript) {
		t.Fatalf("missing db find: %v", err)
	}

	v1home := tdTestOpenCodeHome(t, "db-v1-1.18.21")
	v1tr, err := FindTranscript(OpenCode, v1home, "ses_v1_main")
	if err != nil || v1tr.Harness != OpenCode {
		t.Fatalf("v1 find: %+v %v", v1tr, err)
	}
	v1child, err := FindTranscript(OpenCode, v1home, "ses_v1_child")
	if err != nil || v1child.Parent != "ses_v1_main" || v1child.Harness != OpenCode {
		t.Fatalf("v1 child: %+v %v", v1child, err)
	}
	v1list, err := ListTranscripts(OpenCode2, v1home, time.Time{})
	if err != nil || len(v1list) != 2 {
		t.Fatalf("v1 list: %+v %v", v1list, err)
	}
	for _, item := range v1list {
		if item.Harness != OpenCode {
			t.Fatalf("v1 list harness: %+v", item)
		}
	}

	// An empty home uses ~/.local/share, not XDG_DATA_HOME.
	userHome := t.TempDir()
	dataHome := filepath.Join(userHome, ".local", "share")
	tdTestOpenCodeHomeAt(t, dataHome, "db-v2-2.0.0")
	xdgHome := tdTestOpenCodeHome(t, "db-v2-2.0.0")
	t.Setenv("HOME", userHome)
	t.Setenv("XDG_DATA_HOME", xdgHome)
	got, err := FindTranscript(OpenCode2, "", "ses_main")
	wantPath := filepath.Join(dataHome, "opencode", "opencode.db")
	if err != nil || got.Path != wantPath {
		t.Fatalf("home default: %+v %v (want path %s)", got, err, wantPath)
	}
}

var tdTestLogSeq atomic.Int64

type tdTestLogDriver struct {
	be  *sqlite.Driver
	log func(string)
}

func (d *tdTestLogDriver) Open(name string) (driver.Conn, error) {
	c, err := d.be.Open(name)
	if err != nil {
		return nil, err
	}
	return &tdTestLogConn{Conn: c, log: d.log}, nil
}

type tdTestLogConn struct {
	driver.Conn
	log func(string)
}

func (c *tdTestLogConn) Prepare(query string) (driver.Stmt, error) {
	c.log(query)
	return c.Conn.Prepare(query)
}

func (c *tdTestLogConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.log(query)
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func (c *tdTestLogConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.log(query)
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func TestOpenCodeNoSecretTables(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	name := fmt.Sprintf("agentwire_opencode_log_%d", tdTestLogSeq.Add(1))
	sql.Register(name, &tdTestLogDriver{
		be: &sqlite.Driver{},
		log: func(q string) {
			mu.Lock()
			queries = append(queries, q)
			mu.Unlock()
		},
	})
	old := openCodeSQLDriver
	openCodeSQLDriver = name
	defer func() { openCodeSQLDriver = old }()

	home := tdTestOpenCodeHome(t, "db-v2-2.0.0")
	tr, err := FindTranscript(OpenCode2, home, "ses_main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ListTranscripts(OpenCode2, home, time.Time{}); err != nil {
		t.Fatal(err)
	}
	trTestRead(t, tr, TranscriptOptions{Final: true, Text: true})

	mu.Lock()
	got := append([]string(nil), queries...)
	mu.Unlock()
	if len(got) == 0 {
		t.Fatal("no queries logged")
	}
	secret := []string{"account", "account_state", "credential", "env_secret", "control_account"}
	for _, q := range got {
		lower := strings.ToLower(q)
		for _, s := range secret {
			if strings.Contains(lower, s) {
				t.Fatalf("query names secret table %q: %s", s, q)
			}
		}
	}
}
