package agentwire

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/trebi-ai/agent-wire/internal/proc"
	"github.com/trebi-ai/agent-wire/internal/wire"
)

// coaTestRuntime builds a runtime with no ledger and no shared server.
func coaTestRuntime() *Runtime {
	return New(Options{ClientName: "agentwire-test", ClientVersion: "0.0.0"})
}

// coaTestFrame is one frame a scripted peer received. It keeps the raw bytes,
// so a test can check the exact JSON types on the wire.
type coaTestFrame struct {
	raw []byte
	m   map[string]any
}

// method is the frame method. A response has none.
func (f coaTestFrame) method() string {
	s, _ := f.m["method"].(string)
	return s
}

// params are the frame params.
func (f coaTestFrame) params() map[string]any {
	p, _ := f.m["params"].(map[string]any)
	return p
}

// has reports whether the frame carries the key.
func (f coaTestFrame) has(key string) bool {
	_, ok := f.m[key]
	return ok
}

// coaTestPeer is a scripted peer for one in-memory wire session. It records
// every frame the session writes and answers through a per-test handler.
//
// The handler runs on the reader goroutine. It may write frames, and it must
// not call the test's Fatal methods.
type coaTestPeer struct {
	t    *testing.T
	in   *io.PipeReader
	inW  *io.PipeWriter
	out  *io.PipeReader
	outW *io.PipeWriter

	seen chan coaTestFrame

	mu      sync.Mutex
	handler func(*coaTestPeer, coaTestFrame)
	// writeMu orders pushes. It is not mu, so a blocked push never stops loop.
	writeMu sync.Mutex
}

// coaTestNewPeer starts a scripted peer. The handler runs on the reader
// goroutine, so it must not call the test's Fatal methods.
func coaTestNewPeer(t *testing.T, handler func(*coaTestPeer, coaTestFrame)) *coaTestPeer {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	p := &coaTestPeer{
		t: t, in: inR, inW: inW, out: outR, outW: outW,
		seen: make(chan coaTestFrame, 256), handler: handler,
	}
	go p.loop()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = inR.Close()
		_ = outW.Close()
		_ = outR.Close()
	})
	return p
}

// loop reads the frames the session writes and hands each one to the handler.
func (p *coaTestPeer) loop() {
	sc := bufio.NewScanner(p.in)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		var m map[string]any
		_ = json.Unmarshal(line, &m)
		frame := coaTestFrame{raw: line, m: m}
		p.seen <- frame
		p.mu.Lock()
		h := p.handler
		p.mu.Unlock()
		if h != nil && m != nil {
			h(p, frame)
		}
	}
}

// push writes one frame to the session's stdout. A []byte or json.RawMessage is
// written verbatim, so a test can send a frame that is not valid JSON.
func (p *coaTestPeer) push(v any) {
	var b []byte
	switch t := v.(type) {
	case []byte:
		b = t
	case json.RawMessage:
		b = t
	default:
		var err error
		b, err = json.Marshal(v)
		if err != nil {
			p.t.Errorf("coaTestPeer: encode: %v", err)
			return
		}
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if _, err := p.outW.Write(append(b, '\n')); err != nil {
		p.t.Errorf("coaTestPeer: write: %v", err)
	}
}

// notify writes one notification.
func (p *coaTestPeer) notify(method string, params any) {
	p.push(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// request writes one server to client request.
func (p *coaTestPeer) request(id any, method string, params any) {
	p.push(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

// reply answers a request.
func (p *coaTestPeer) reply(id any, result any) {
	p.push(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// replyErr answers a request with a JSON-RPC error.
func (p *coaTestPeer) replyErr(id any, code int, message string) {
	p.push(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}

// wait returns the next frame that matches.
func (p *coaTestPeer) wait(match func(coaTestFrame) bool) coaTestFrame {
	p.t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case f := <-p.seen:
			if match(f) {
				return f
			}
		case <-deadline:
			p.t.Fatal("coaTestPeer: timeout waiting for a frame")
		}
	}
}

// waitMethod returns the next frame with the wanted method.
func (p *coaTestPeer) waitMethod(method string) coaTestFrame {
	p.t.Helper()
	return p.wait(func(f coaTestFrame) bool { return f.method() == method })
}

// waitReply returns the next frame that answers a request.
func (p *coaTestPeer) waitReply() coaTestFrame {
	p.t.Helper()
	return p.wait(func(f coaTestFrame) bool { return f.has("result") || f.has("error") })
}

// drain drops the frames received so far. The handshake frames are not part of
// the assertion that follows.
func (p *coaTestPeer) drain() {
	for {
		select {
		case <-p.seen:
		default:
			return
		}
	}
}

// coaTestEvents reads one session's event stream in order and buffers the
// events the test does not ask for yet.
type coaTestEvents struct {
	t   *testing.T
	ch  <-chan Event
	buf []Event
}

// coaTestWatch starts reading a session event stream.
func coaTestWatch(t *testing.T, ch <-chan Event) *coaTestEvents {
	t.Helper()
	return &coaTestEvents{t: t, ch: ch}
}

// next returns the first event of the wanted type and buffers the others.
func (e *coaTestEvents) next(want EventType) Event {
	e.t.Helper()
	return e.nextWhere(func(ev Event) bool { return ev.Type == want })
}

// nextWhere returns the first event that matches.
func (e *coaTestEvents) nextWhere(match func(Event) bool) Event {
	e.t.Helper()
	for i, ev := range e.buf {
		if match(ev) {
			e.buf = append(e.buf[:i], e.buf[i+1:]...)
			return ev
		}
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-e.ch:
			if !ok {
				e.t.Fatalf("coaTestEvents: stream closed with %d buffered events: %+v", len(e.buf), e.buf)
			}
			if match(ev) {
				return ev
			}
			e.buf = append(e.buf, ev)
		case <-deadline:
			e.t.Fatalf("coaTestEvents: timeout with %d buffered events: %+v", len(e.buf), e.buf)
		}
	}
}

// coaTestCodexHandshake answers the codex app-server handshake.
func coaTestCodexHandshake(p *coaTestPeer, m coaTestFrame) {
	switch m.method() {
	case "initialize":
		p.reply(m.m["id"], map[string]any{"userAgent": "codex-test"})
	case "thread/start":
		p.reply(m.m["id"], map[string]any{"threadId": "thr_1"})
	case "thread/resume":
		p.reply(m.m["id"], map[string]any{"threadId": m.params()["threadId"]})
	case "turn/start":
		p.reply(m.m["id"], map[string]any{"turnId": "turn_1"})
	}
}

// coaTestStartCodex opens an in-memory codex session against a scripted peer.
func coaTestStartCodex(t *testing.T, req StartRequest, handler func(*coaTestPeer, coaTestFrame)) (*coaTestPeer, *wire.Session, *codexProtocol) {
	t.Helper()
	if req.Harness == "" {
		req.Harness = Codex
	}
	if req.HandshakeTimeout <= 0 {
		req.HandshakeTimeout = 2 * time.Second
	}
	peer := coaTestNewPeer(t, handler)
	proto := newCodexProtocol(coaTestRuntime(), req, &launch{})
	s := wire.NewMemorySession(string(Codex), proto, peer.inW, peer.out, context.Background(), wire.Config{})
	return peer, s, proto
}

// TestCodexSkillRoots checks that the skill root goes out before the thread,
// and that the index goes into the instructions when the server refuses it.
func TestCodexSkillRoots(t *testing.T) {
	const method = "skills/extraRoots/set"
	for _, tt := range []struct {
		name   string
		resume string
		refuse bool
		want   string
	}{
		{name: "start", want: "base"},
		{name: "resume", resume: "thr_9", want: "base"},
		{name: "refused", refuse: true, want: "base\n\nthe index"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			peer := coaTestNewPeer(t, func(p *coaTestPeer, m coaTestFrame) {
				switch {
				case m.method() != method:
					coaTestCodexHandshake(p, m)
				case tt.refuse:
					p.replyErr(m.m["id"], -32601, "method not found")
				default:
					p.reply(m.m["id"], map[string]any{})
				}
			})
			req := StartRequest{Harness: Codex, SessionID: tt.resume, HandshakeTimeout: 2 * time.Second}
			proto := newCodexProtocol(coaTestRuntime(), req, &launch{instructions: "base", skillRoot: "/skills", skillIndex: "the index"})
			s := wire.NewMemorySession(string(Codex), proto, peer.inW, peer.out, context.Background(), wire.Config{})
			coaTestWatch(t, s.Events()).next(EventInit)

			thread := peer.wait(func(f coaTestFrame) bool {
				if f.method() == method && !reflect.DeepEqual(f.params()["extraRoots"], []any{"/skills"}) {
					t.Errorf("params %v", f.params())
				}
				return f.method() == method || strings.HasPrefix(f.method(), "thread/")
			})
			if thread.method() != method {
				t.Fatalf("%s comes before %s", thread.method(), method)
			}
			thread = peer.wait(func(f coaTestFrame) bool { return strings.HasPrefix(f.method(), "thread/") })
			if got := thread.params()["developerInstructions"]; got != tt.want {
				t.Errorf("instructions %q, want %q", got, tt.want)
			}
		})
	}
}

// TestCodexHandshakeAndTurn drives the handshake, the turn status stream, the
// agent text delta, and every terminal result of one codex turn.
func TestCodexHandshakeAndTurn(t *testing.T) {
	peer, s, _ := coaTestStartCodex(t, StartRequest{Model: "gpt-5"}, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())

	// The handshake event carries the thread id the server reported.
	init := events.next(EventInit)
	if init.SessionID != "thr_1" {
		t.Fatalf("init event: %+v", init)
	}
	if s.ID() != "thr_1" {
		t.Fatalf("session id: %q", s.ID())
	}
	start := peer.waitMethod("thread/start")
	if got := start.params()["cwd"]; got == nil {
		t.Fatalf("thread/start params: %+v", start.params())
	}
	if start.params()["approvalPolicy"] != "on-request" {
		t.Fatalf("thread/start approvalPolicy: %+v", start.params())
	}

	// A thread/started notification reports the same thread id.
	peer.notify("thread/started", map[string]any{"thread": map[string]any{"id": "thr_1"}})
	note := events.next(EventInit)
	if note.SessionID != "thr_1" {
		t.Fatalf("thread/started event: %+v", note)
	}

	peer.notify("turn/started", map[string]any{"turn": map[string]any{"id": "turn_1"}})
	status := events.next(EventStatus)
	if status.Status != StatusRunning {
		t.Fatalf("turn/started status: %+v", status)
	}

	peer.notify("item/agentMessage/delta", map[string]any{"delta": "po"})
	delta := events.next(EventAssistant)
	if delta.Text != "po" || !delta.Delta {
		t.Fatalf("delta event: %+v", delta)
	}

	peer.notify("turn/completed", map[string]any{"turn": map[string]any{"id": "turn_1", "status": "completed"}})
	res := events.next(EventResult)
	if res.Result == nil || res.Result.IsError || res.Result.Subtype != "success" {
		t.Fatalf("completed result: %+v", res.Result)
	}

	peer.notify("turn/completed", map[string]any{"turn": map[string]any{
		"id": "turn_2", "status": "failed",
		"error": map[string]any{"message": "model overloaded"},
	}})
	failed := events.next(EventResult)
	if failed.Result == nil || !failed.Result.IsError {
		t.Fatalf("failed result: %+v", failed.Result)
	}
	if failed.Result.EndReason == "" {
		t.Fatalf("failed result has no end reason: %+v", failed.Result)
	}
	if !strings.Contains(failed.Result.Text, "overloaded") {
		t.Fatalf("failed result text: %q", failed.Result.Text)
	}

	peer.notify("error", map[string]any{"message": "stream error 503"})
	errEv := events.next(EventError)
	if !strings.HasPrefix(errEv.Code, "codex.") {
		t.Fatalf("error code: %q", errEv.Code)
	}
}

// TestCodexItemEvents maps the codex item notifications to tool events, with
// the command and the work folder of a command item and the server tool of an
// MCP call.
func TestCodexItemEvents(t *testing.T) {
	peer, s, _ := coaTestStartCodex(t, StartRequest{WorkingDir: "/s"}, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())

	// With no cwd on the item, the session cwd is the work folder.
	peer.notify("item/started", map[string]any{"item": map[string]any{
		"id": "i1", "type": "commandExecution", "command": "ls -la", "aggregatedOutput": "total 0",
	}})
	started := events.next(EventTool)
	if started.Tool == nil || started.Tool.Kind != ToolExec || started.Tool.Status != "started" {
		t.Fatalf("command started: %+v", started.Tool)
	}
	if started.Tool.Input != "ls -la" {
		t.Fatalf("command input: %+v", started.Tool)
	}
	if started.Tool.Command != "ls -la" || started.Tool.Dir != "/s" {
		t.Fatalf("command facts: %+v", started.Tool)
	}

	peer.notify("item/completed", map[string]any{"item": map[string]any{
		"id": "i1", "type": "commandExecution", "command": "ls -la", "exitCode": 2,
	}})
	completed := events.next(EventTool)
	if completed.Tool == nil || completed.Tool.Status != "failed" {
		t.Fatalf("command completed: %+v", completed.Tool)
	}

	// The cwd of the item wins over the session cwd, and an argv command
	// gives the text of its shell.
	peer.notify("item/started", map[string]any{"item": map[string]any{
		"id": "i4", "type": "commandExecution", "cwd": "/w",
		"command": []any{"/bin/zsh", "-lc", "jq ."},
	}})
	argv := events.next(EventTool)
	if argv.Tool == nil || argv.Tool.Command != "jq ." || argv.Tool.Dir != "/w" || argv.Tool.Input != "jq ." {
		t.Fatalf("argv command: %+v", argv.Tool)
	}

	peer.notify("item/started", map[string]any{"item": map[string]any{
		"id": "i2", "type": "fileChange",
		"changes": []any{
			map[string]any{"path": "/tmp/coa-a.txt"},
			map[string]any{"path": "/tmp/coa-b.txt"},
		},
	}})
	edit := events.next(EventTool)
	if edit.Tool == nil || edit.Tool.Kind != ToolEdit {
		t.Fatalf("fileChange tool: %+v", edit.Tool)
	}
	if !slices.Equal(edit.Tool.Paths, []string{"/tmp/coa-a.txt", "/tmp/coa-b.txt"}) {
		t.Fatalf("fileChange paths: %v", edit.Tool.Paths)
	}

	peer.notify("item/started", map[string]any{"item": map[string]any{
		"id": "i3", "type": "mcpToolCall", "server": "srv", "tool": "echo", "arguments": map[string]any{"text": "hi"},
	}})
	mcp := events.next(EventTool)
	if mcp.Tool == nil || mcp.Tool.Kind != ToolMCP || mcp.Tool.Name != "mcp:echo" {
		t.Fatalf("mcp tool: %+v", mcp.Tool)
	}
	if mcp.Tool.Server != "srv" || mcp.Tool.ServerTool != "echo" {
		t.Fatalf("mcp facts: %+v", mcp.Tool)
	}
}

// TestCodexUsage maps the token usage notification. EventUsage carries the
// thread total, which is cumulative. Input does not include the cached input.
func TestCodexUsage(t *testing.T) {
	peer, s, _ := coaTestStartCodex(t, StartRequest{}, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())

	peer.notify("thread/tokenUsage/updated", map[string]any{"threadId": "thr_1", "turnId": "turn_1", "tokenUsage": map[string]any{
		"last":  map[string]any{"inputTokens": 2, "outputTokens": 1, "cachedInputTokens": 0, "cacheWriteInputTokens": 0},
		"total": map[string]any{"inputTokens": 11, "outputTokens": 4, "cachedInputTokens": 3, "cacheWriteInputTokens": 2, "reasoningOutputTokens": 1},
	}})
	usage := events.next(EventUsage)
	if usage.Usage == nil {
		t.Fatalf("usage event: %+v", usage)
	}
	want := Usage{Input: 8, Output: 4, CacheRead: 3, CacheCreation: 2, Reasoning: 1}
	if *usage.Usage != want {
		t.Fatalf("usage counters: %+v, want %+v", *usage.Usage, want)
	}
}

// TestCodexRecordedTokenUsage replays a recorded thread/tokenUsage/updated
// frame. Its totalTokens is inputTokens plus outputTokens, so inputTokens
// includes the cached input and outputTokens includes the reasoning.
func TestCodexRecordedTokenUsage(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("testdata/codex/token_usage.json")
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal(b, &frame); err != nil {
		t.Fatal(err)
	}
	tu, _ := frame.Params["tokenUsage"].(map[string]any)
	for _, key := range []string{"last", "total"} {
		raw, _ := tu[key].(map[string]any)
		in, cached, out := num(raw["inputTokens"]), num(raw["cachedInputTokens"]), num(raw["outputTokens"])
		if cached == 0 || cached > in || num(raw["totalTokens"]) != in+out || num(raw["reasoningOutputTokens"]) > out {
			t.Fatalf("%s: the frame does not show the double count: %v", key, raw)
		}
	}
	last, total := codexTokenUsage(frame.Params)
	if want := (Usage{Input: 108, Output: 3, CacheRead: 36928, Reasoning: 1}); *last != want {
		t.Fatalf("last = %+v, want %+v", *last, want)
	}
	if want := (Usage{Input: 37091, Output: 49, CacheRead: 36928, Reasoning: 43}); *total != want {
		t.Fatalf("total = %+v, want %+v", *total, want)
	}
}

// coaTestCodexUsage builds a thread/tokenUsage/updated payload with the
// app-server field names.
func coaTestCodexUsage(turnID string, lastIn, lastOut, totalIn, totalOut int) map[string]any {
	return map[string]any{"threadId": "thr_1", "turnId": turnID, "tokenUsage": map[string]any{
		"last":  map[string]any{"inputTokens": lastIn, "outputTokens": lastOut, "cachedInputTokens": 0, "reasoningOutputTokens": 0, "totalTokens": lastIn + lastOut},
		"total": map[string]any{"inputTokens": totalIn, "outputTokens": totalOut, "cachedInputTokens": 0, "reasoningOutputTokens": 0, "totalTokens": totalIn + totalOut},
	}}
}

// TestCodexTurnUsage proves the Result of a turn carries the usage of that
// turn only, not the thread total. turn/completed has no usage; the usage
// comes on thread/tokenUsage/updated before it.
func TestCodexTurnUsage(t *testing.T) {
	peer, s, _ := coaTestStartCodex(t, StartRequest{}, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())

	// Turn 1 makes one model call: the turn usage is "last".
	peer.notify("turn/started", map[string]any{"turn": map[string]any{"id": "turn_1"}})
	peer.notify("thread/tokenUsage/updated", coaTestCodexUsage("turn_1", 100, 10, 100, 10))
	peer.notify("turn/completed", map[string]any{"turn": map[string]any{"id": "turn_1", "status": "completed"}})
	res := events.next(EventResult)
	if got := res.Result.Usage; got.Input != 100 || got.Output != 10 {
		t.Fatalf("turn 1 usage: %+v", got)
	}

	// Turn 2 makes two model calls, and Codex repeats the last notification.
	// The turn usage is the sum of the two calls, not the thread total.
	peer.notify("turn/started", map[string]any{"turn": map[string]any{"id": "turn_2"}})
	peer.notify("thread/tokenUsage/updated", coaTestCodexUsage("turn_2", 120, 5, 220, 15))
	peer.notify("thread/tokenUsage/updated", coaTestCodexUsage("turn_2", 130, 7, 350, 22))
	peer.notify("thread/tokenUsage/updated", coaTestCodexUsage("turn_2", 130, 7, 350, 22))
	peer.notify("turn/completed", map[string]any{"turn": map[string]any{"id": "turn_2", "status": "completed"}})
	res = events.next(EventResult)
	if got := res.Result.Usage; got.Input != 250 || got.Output != 12 {
		t.Fatalf("turn 2 usage: %+v", got)
	}

	// A notification outside a turn changes no turn. A failed turn with no
	// usage reports 0.
	peer.notify("thread/tokenUsage/updated", coaTestCodexUsage("turn_old", 9, 9, 400, 40))
	peer.notify("turn/started", map[string]any{"turn": map[string]any{"id": "turn_3"}})
	peer.notify("turn/completed", map[string]any{"turn": map[string]any{
		"id": "turn_3", "status": "failed", "error": map[string]any{"message": "boom"},
	}})
	res = events.next(EventResult)
	if !res.Result.IsError || res.Result.Usage != (Usage{}) {
		t.Fatalf("turn 3 result: %+v", res.Result)
	}

	// Turn 4 reads the cache and reasons. The cached input comes off Input.
	peer.notify("turn/started", map[string]any{"turn": map[string]any{"id": "turn_4"}})
	peer.notify("thread/tokenUsage/updated", map[string]any{"threadId": "thr_1", "turnId": "turn_4", "tokenUsage": map[string]any{
		"last":  map[string]any{"inputTokens": 100, "cachedInputTokens": 80, "outputTokens": 10, "reasoningOutputTokens": 6},
		"total": map[string]any{"inputTokens": 500, "cachedInputTokens": 300, "outputTokens": 50, "reasoningOutputTokens": 6},
	}})
	peer.notify("turn/completed", map[string]any{"turn": map[string]any{"id": "turn_4", "status": "completed"}})
	res = events.next(EventResult)
	if want := (Usage{Input: 20, Output: 10, CacheRead: 80, Reasoning: 6}); res.Result.Usage != want {
		t.Fatalf("turn 4 usage: %+v, want %+v", res.Result.Usage, want)
	}
}

// TestCodexResumeRequest proves a session with a SessionID sends
// thread/resume, not thread/start, with the thread id and the thread settings.
func TestCodexResumeRequest(t *testing.T) {
	handler := func(p *coaTestPeer, m coaTestFrame) {
		if m.method() == "thread/resume" {
			// The app-server answers with a Thread object.
			p.reply(m.m["id"], map[string]any{"thread": map[string]any{"id": m.params()["threadId"]}})
			return
		}
		coaTestCodexHandshake(p, m)
	}
	req := StartRequest{
		SessionID:   "thr_old",
		WorkingDir:  "/tmp/coa-resume",
		Model:       "gpt-5-mini",
		Permissions: PermissionPolicy{Mode: PermissionAuto},
	}
	peer, s, _ := coaTestStartCodex(t, req, handler)
	events := coaTestWatch(t, s.Events())

	f := peer.wait(func(f coaTestFrame) bool {
		return f.method() == "thread/start" || f.method() == "thread/resume"
	})
	if f.method() != "thread/resume" {
		t.Fatalf("handshake sent %s, want thread/resume", f.method())
	}
	params := f.params()
	want := map[string]any{
		"threadId":       "thr_old",
		"cwd":            "/tmp/coa-resume",
		"model":          "gpt-5-mini",
		"approvalPolicy": codexApprovalPolicy(req.Permissions),
		"sandbox":        "workspace-write",
	}
	for k, v := range want {
		if params[k] != v {
			t.Errorf("thread/resume %s = %v, want %v (params %+v)", k, params[k], v, params)
		}
	}

	init := events.next(EventInit)
	if init.SessionID != "thr_old" || s.ID() != "thr_old" {
		t.Fatalf("resume init: %+v id=%q", init, s.ID())
	}
}

// TestCodexApprovalRoundtrip maps a server approval request to a permission
// event and answers it with the same id type the server used.
func TestCodexApprovalRoundtrip(t *testing.T) {
	peer, s, _ := coaTestStartCodex(t, StartRequest{}, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())
	peer.drain()

	peer.request(7, "item/commandExecution/requestApproval", map[string]any{"command": "touch /tmp/coa"})
	perm := events.next(EventPermission)
	if perm.Permission == nil {
		t.Fatalf("permission event: %+v", perm)
	}
	if perm.Permission.ID != "7" {
		t.Fatalf("permission id: %q", perm.Permission.ID)
	}
	if perm.Permission.Kind != ToolExec {
		t.Fatalf("permission kind: %q", perm.Permission.Kind)
	}
	if !strings.Contains(perm.Permission.Question, "touch /tmp/coa") {
		t.Fatalf("permission question: %q", perm.Permission.Question)
	}

	if err := s.AnswerPermission(context.Background(), perm.Permission.ID, Decision{Allow: true}); err != nil {
		t.Fatalf("answer permission: %v", err)
	}
	reply := peer.waitReply()
	var decoded struct {
		ID     json.Number    `json:"id"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(reply.raw, &decoded); err != nil {
		t.Fatalf("decision frame is not a numeric id reply: %s (%v)", reply.raw, err)
	}
	if decoded.ID.String() != "7" {
		t.Fatalf("decision id: %q", decoded.ID)
	}
	if decoded.Result["decision"] != "accept" {
		t.Fatalf("decision body: %s", reply.raw)
	}
}

// TestCodexAutoEditApproval proves the auto_edit policy answers a file change
// in the library: no permission event, and an accept reply on the wire.
func TestCodexAutoEditApproval(t *testing.T) {
	req := StartRequest{Permissions: PermissionPolicy{Mode: PermissionAutoEdit}}
	peer, s, _ := coaTestStartCodex(t, req, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())
	events.next(EventInit)
	peer.drain()

	peer.request(8, "item/fileChange/requestApproval", map[string]any{"changes": []any{map[string]any{"path": "/tmp/coa"}}})
	peer.notify("thread/tokenUsage/updated", map[string]any{"tokenUsage": map[string]any{
		"total": map[string]any{"inputTokens": 5},
	}})
	// The marker arrives first only when no permission event was emitted.
	events.next(EventUsage)
	if len(events.buf) != 0 {
		t.Fatalf("unexpected events before the marker: %+v", events.buf)
	}

	reply := peer.waitReply()
	var decoded struct {
		ID     json.Number    `json:"id"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(reply.raw, &decoded); err != nil {
		t.Fatalf("auto edit reply: %s (%v)", reply.raw, err)
	}
	if decoded.ID.String() != "8" || decoded.Result["decision"] != "accept" {
		t.Fatalf("auto edit reply: %s", reply.raw)
	}
}

// TestCodexUnsupportedRequest proves a server request the library cannot
// render a reply for is refused instead of left unanswered.
func TestCodexUnsupportedRequest(t *testing.T) {
	peer, s, _ := coaTestStartCodex(t, StartRequest{}, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())
	events.next(EventInit)
	peer.drain()

	peer.request(9, "session/not_an_approval", map[string]any{})
	peer.notify("thread/tokenUsage/updated", map[string]any{"tokenUsage": map[string]any{
		"total": map[string]any{"inputTokens": 5},
	}})
	events.next(EventUsage)
	if len(events.buf) != 0 {
		t.Fatalf("unexpected events before the marker: %+v", events.buf)
	}

	var decoded struct {
		ID    json.Number    `json:"id"`
		Error map[string]any `json:"error"`
	}
	reply := peer.waitReply()
	if err := json.Unmarshal(reply.raw, &decoded); err != nil {
		t.Fatalf("refusal frame: %s (%v)", reply.raw, err)
	}
	if decoded.ID.String() != "9" || decoded.Error == nil {
		t.Fatalf("refusal frame: %s", reply.raw)
	}
}

// coaTestHelperPeer answers the first frame with a JSON-RPC error and exits.
// TestCodexHandshakeFailure runs it by re-executing the test binary.
func coaTestHelperPeer() {
	sc := bufio.NewScanner(os.Stdin)
	if !sc.Scan() {
		os.Exit(0)
	}
	var m map[string]any
	_ = json.Unmarshal(sc.Bytes(), &m)
	fmt.Fprintf(os.Stdout, "{\"jsonrpc\":\"2.0\",\"id\":%v,\"error\":{\"code\":-32603,\"message\":\"initialize failed\"}}\n", m["id"])
	os.Exit(0)
}

// TestCodexHandshakeFailure proves a failed handshake is an error, never a
// live session.
func TestCodexHandshakeFailure(t *testing.T) {
	if os.Getenv("COA_TEST_HELPER_PEER") == "1" {
		coaTestHelperPeer()
		return
	}

	t.Run("wire start returns the error", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		p, err := proc.Start(ctx, proc.Opts{
			Path: os.Args[0],
			Args: []string{"-test.run=TestCodexHandshakeFailure"},
			Env:  append(os.Environ(), "COA_TEST_HELPER_PEER=1"),
		})
		if err != nil {
			t.Fatalf("helper start: %v", err)
		}
		req := StartRequest{Harness: Codex, HandshakeTimeout: 5 * time.Second}
		proto := newCodexProtocol(coaTestRuntime(), req, &launch{})
		s, err := wire.Start(ctx, string(Codex), p, proto, wire.Config{})
		if err == nil {
			t.Fatal("wire.Start accepted a failed handshake")
		}
		if s != nil {
			t.Fatal("wire.Start returned a session for a failed handshake")
		}
		if !strings.Contains(err.Error(), "initialize failed") {
			t.Fatalf("handshake error: %v", err)
		}
	})

	t.Run("memory session reports the error", func(t *testing.T) {
		handler := func(p *coaTestPeer, m coaTestFrame) {
			p.replyErr(m.m["id"], -32603, "initialize failed")
		}
		_, s, proto := coaTestStartCodex(t, StartRequest{}, handler)
		events := coaTestWatch(t, s.Events())
		ev := events.nextWhere(func(ev Event) bool { return ev.Code == "handshake_failed" })
		if ev.Type != EventError || ev.Error == "" {
			t.Fatalf("handshake event: %+v", ev)
		}
		if s.Err() == nil {
			t.Fatal("session recorded no error")
		}
		if _, err := proto.Handshake(context.Background(), nil); err == nil {
			t.Fatal("direct handshake returned no error")
		}
	})
}

// TestCodexEffortFallback proves effort is sent on turn/start and dropped for
// the rest of the session when the pin answers with an unknown-field error.
func TestCodexEffortFallback(t *testing.T) {
	var starts atomic.Int32
	handler := func(p *coaTestPeer, m coaTestFrame) {
		switch m.method() {
		case "initialize":
			p.reply(m.m["id"], map[string]any{"userAgent": "codex-test"})
		case "thread/start":
			p.reply(m.m["id"], map[string]any{"threadId": "thr_1"})
		case "turn/start":
			if starts.Add(1) == 1 {
				p.replyErr(m.m["id"], -32602, "unknown field `effort`")
				return
			}
			p.reply(m.m["id"], map[string]any{"turnId": "turn_1"})
		}
	}
	peer, s, _ := coaTestStartCodex(t, StartRequest{Effort: "high"}, handler)
	peer.drain()

	if err := s.Prompt(context.Background(), Prompt{Text: "say pong"}); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	first := peer.waitMethod("turn/start")
	if first.params()["effort"] != "high" {
		t.Fatalf("first turn/start params: %+v", first.params())
	}
	second := peer.waitMethod("turn/start")
	if _, ok := second.params()["effort"]; ok {
		t.Fatalf("retry carries effort: %+v", second.params())
	}
	if got := starts.Load(); got != 2 {
		t.Fatalf("turn/start count: %d", got)
	}
}

// coaTestCodexLimits is an account/rateLimits/read body with a weekly
// primary window, to check that windows are keyed by length.
func coaTestCodexLimits() map[string]any {
	return map[string]any{
		"rateLimits": map[string]any{
			"limitId":  "codex",
			"primary":  map[string]any{"usedPercent": 25, "windowDurationMins": 10080, "resetsAt": 1789884000},
			"planType": "plus",
		},
		"rateLimitsByLimitId": map[string]any{
			"codex": map[string]any{
				"limitId": "codex",
				"primary": map[string]any{"usedPercent": 25, "windowDurationMins": 10080, "resetsAt": 1789884000},
			},
			"gpt-5-pro": map[string]any{
				"primary":   map[string]any{"usedPercent": 60, "windowDurationMins": 300},
				"secondary": nil,
			},
		},
	}
}

// TestCodexLimitsRead reads the limits after the handshake.
func TestCodexLimitsRead(t *testing.T) {
	_, s, _ := coaTestStartCodex(t, StartRequest{}, func(p *coaTestPeer, m coaTestFrame) {
		if m.method() == "account/rateLimits/read" {
			p.reply(m.m["id"], coaTestCodexLimits())
			return
		}
		coaTestCodexHandshake(p, m)
	})
	events := coaTestWatch(t, s.Events())
	ev := events.next(EventLimits)
	l := ev.Limits
	if l == nil || l.Plan != "plus" || l.Rejected || len(l.Windows) != 2 {
		t.Fatalf("limits: %+v", l)
	}
	w := l.Windows[0]
	if w.Key != WindowWeekly || w.Scope != "" || w.Minutes != 10080 || w.UsedPercent != 25 || !w.ResetsAt.Equal(time.Unix(1789884000, 0)) {
		t.Fatalf("weekly window: %+v", w)
	}
	w = l.Windows[1]
	if w.Key != WindowFiveHour || w.Scope != "gpt-5-pro" || w.UsedPercent != 60 || !w.ResetsAt.IsZero() {
		t.Fatalf("scoped window: %+v", w)
	}
}

// TestCodexLimitsReadError drops the error reply of an API-key login.
func TestCodexLimitsReadError(t *testing.T) {
	_, s, _ := coaTestStartCodex(t, StartRequest{}, func(p *coaTestPeer, m coaTestFrame) {
		if m.method() == "account/rateLimits/read" {
			p.replyErr(m.m["id"], -32600, "chatgpt login required")
			p.notify("account/rateLimits/updated", map[string]any{"rateLimits": map[string]any{
				"primary":              map[string]any{"usedPercent": 100, "windowDurationMins": 300},
				"rateLimitReachedType": "primary",
			}})
			return
		}
		coaTestCodexHandshake(p, m)
	})
	events := coaTestWatch(t, s.Events())
	ev := events.nextWhere(func(e Event) bool { return e.Type == EventLimits || e.Type == EventError })
	if ev.Type != EventLimits || !ev.Limits.Rejected || ev.Limits.Windows[0].Key != WindowFiveHour {
		t.Fatalf("event after error reply: %+v", ev)
	}
}

func TestWindowKey(t *testing.T) {
	for minutes, want := range map[int]string{300: WindowFiveHour, 1440: WindowDaily, 10080: WindowWeekly, 43200: WindowMonthly, 0: WindowCustom, 120: WindowCustom} {
		if got := WindowKey(minutes); got != want {
			t.Fatalf("WindowKey(%d) = %q, want %q", minutes, got, want)
		}
	}
}

// TestCodexReasoning maps a completed reasoning item to one thought, from its
// summary, else from its content.
func TestCodexReasoning(t *testing.T) {
	peer, s, _ := coaTestStartCodex(t, StartRequest{}, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())

	peer.notify("item/started", map[string]any{"item": map[string]any{"id": "r1", "type": "reasoning"}})
	peer.notify("item/completed", map[string]any{"item": map[string]any{
		"id": "r1", "type": "reasoning", "summary": []any{"**Plan**", "Read the file."}, "content": []any{"raw"},
	}})
	if ev := events.next(EventThought); ev.Text != "**Plan**\n\nRead the file." || ev.Delta {
		t.Fatalf("summary thought: %+v", ev)
	}
	peer.notify("item/completed", map[string]any{"item": map[string]any{
		"id": "r2", "type": "reasoning", "summary": []any{}, "content": []any{"raw text"},
	}})
	if ev := events.next(EventThought); ev.Text != "raw text" {
		t.Fatalf("content thought: %+v", ev)
	}
}

// TestCodexBackgroundCommands counts the command items with a process. One
// that is still open after turn/completed is background work, and its late
// item/completed ends it.
func TestCodexBackgroundCommands(t *testing.T) {
	peer, s, _ := coaTestStartCodex(t, StartRequest{}, coaTestCodexHandshake)
	events := coaTestWatch(t, s.Events())

	count := func(ev Event) int {
		t.Helper()
		if ev.Background == nil {
			t.Fatalf("no count on %+v", ev)
		}
		return *ev.Background
	}
	peer.notify("item/started", map[string]any{"item": map[string]any{"id": "c1", "type": "commandExecution", "command": "ls"}})
	if ev := events.next(EventTool); ev.Background != nil {
		t.Fatalf("command with no process counted: %d", *ev.Background)
	}
	peer.notify("item/started", map[string]any{"item": map[string]any{"id": "c2", "type": "commandExecution", "command": "serve", "processId": "77"}})
	if n := count(events.next(EventTool)); n != 1 {
		t.Fatalf("count after start = %d", n)
	}
	peer.notify("turn/completed", map[string]any{"turn": map[string]any{"id": "turn_1", "status": "completed"}})
	events.next(EventResult)
	peer.notify("item/completed", map[string]any{"item": map[string]any{"id": "c2", "type": "commandExecution", "command": "serve", "processId": "77", "exitCode": 0}})
	if n := count(events.next(EventTool)); n != 0 {
		t.Fatalf("count after the late completion = %d", n)
	}
	peer.notify("item/completed", map[string]any{"item": map[string]any{"id": "c2", "type": "commandExecution", "processId": "77"}})
	if ev := events.next(EventTool); ev.Background != nil {
		t.Fatalf("second completion changed the count: %d", *ev.Background)
	}
}
