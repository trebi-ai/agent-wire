package agentwire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// coaTestSSE serves the OpenCode /event stream. A test pushes bus frames into
// it and the handler writes them as server-sent events.
type coaTestSSE struct {
	frames chan string
	ready  chan struct{}
	stop   chan struct{}

	readyOnce sync.Once
	stopOnce  sync.Once

	mu sync.Mutex
	// dirs records the directory of every /event request, in order.
	dirs []string
}

// streamDirs returns the directory of every /event request seen so far.
func (h *coaTestSSE) streamDirs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.dirs...)
}

// coaTestNewSSE builds an event hub with no subscriber.
func coaTestNewSSE() *coaTestSSE {
	return &coaTestSSE{
		frames: make(chan string),
		ready:  make(chan struct{}),
		stop:   make(chan struct{}),
	}
}

// shutdown releases every streaming handler, so the test server can close.
func (h *coaTestSSE) shutdown() {
	h.stopOnce.Do(func() { close(h.stop) })
}

// wait blocks until the first subscriber connected.
func (h *coaTestSSE) wait(t *testing.T) {
	t.Helper()
	select {
	case <-h.ready:
	case <-time.After(3 * time.Second):
		t.Fatal("coaTestSSE: no subscriber connected")
	}
}

// push sends one bus frame and waits for the subscriber to take it.
func (h *coaTestSSE) push(t *testing.T, typ string, props map[string]any) {
	t.Helper()
	frame, err := json.Marshal(map[string]any{"type": typ, "properties": props})
	if err != nil {
		t.Fatalf("coaTestSSE: encode: %v", err)
	}
	select {
	case h.frames <- string(frame):
	case <-time.After(3 * time.Second):
		t.Fatal("coaTestSSE: no subscriber took the frame")
	}
}

// serve streams the pushed frames until the client goes away.
func (h *coaTestSSE) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.dirs = append(h.dirs, r.URL.Query().Get("directory"))
	h.mu.Unlock()
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if flusher != nil {
		flusher.Flush()
	}
	h.readyOnce.Do(func() { close(h.ready) })
	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.stop:
			return
		case frame := <-h.frames:
			if _, err := io.WriteString(w, "data: "+frame+"\n\n"); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

// coaTestOpenCode is one httptest server that speaks the OpenCode HTTP and
// event surface, plus the router the sessions attach to.
type coaTestOpenCode struct {
	route *openCodeServer
	sse   *coaTestSSE

	mu      sync.Mutex
	prompts []map[string]any
}

// coaTestNewOpenCode starts the test server and the router.
func coaTestNewOpenCode(t *testing.T, rt *Runtime) *coaTestOpenCode {
	t.Helper()
	oc := &coaTestOpenCode{sse: coaTestNewSSE()}
	mux := http.NewServeMux()
	mux.HandleFunc("/event", oc.sse.serve)
	mux.HandleFunc("/session", func(w http.ResponseWriter, r *http.Request) {
		coaTestWriteJSON(t, w, map[string]any{"id": "s1"})
	})
	mux.HandleFunc("/session/s1", func(w http.ResponseWriter, r *http.Request) {
		coaTestWriteJSON(t, w, map[string]any{"id": "s1"})
	})
	mux.HandleFunc("/session/s1/prompt_async", func(w http.ResponseWriter, r *http.Request) {
		body := coaTestReadBody(t, r)
		oc.mu.Lock()
		oc.prompts = append(oc.prompts, body)
		oc.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/session/s1/permissions/p1", func(w http.ResponseWriter, r *http.Request) {
		coaTestReadBody(t, r)
		coaTestWriteJSON(t, w, map[string]any{})
	})
	mux.HandleFunc("/session/s1/abort", func(w http.ResponseWriter, r *http.Request) {
		coaTestWriteJSON(t, w, map[string]any{})
	})
	mux.HandleFunc("/session/s1/message", func(w http.ResponseWriter, r *http.Request) {
		coaTestWriteJSON(t, w, []any{})
	})
	ts := httptest.NewServer(mux)
	u, err := url.Parse(ts.URL)
	if err != nil {
		ts.Close()
		t.Fatalf("coaTestOpenCode: server url: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		ts.Close()
		t.Fatalf("coaTestOpenCode: server port: %v", err)
	}
	oc.route = &openCodeServer{
		port: port, username: "u", password: "p", rt: rt, wire: openCodeV1{},
		sessions: map[string]openCodeRoute{},
	}
	// The streaming handler must stop before the server can close, so the
	// release cleanup runs first (cleanups run last in, first out).
	t.Cleanup(ts.Close)
	t.Cleanup(func() {
		oc.sse.shutdown()
		oc.route.stop()
	})
	return oc
}

// session builds one OpenCode session over the shared route with the fields the
// driver sets, subscribes it, and starts its pump.
func (oc *coaTestOpenCode) session(id, directory, instructions, model, variant string, policy PermissionPolicy) *openCodeSession {
	s := &openCodeSession{
		openCodeBase: newOpenCodeBase(oc.route.rt, oc.route, id, directory, openCodeV1{}),
		instructions: instructions, model: model, variant: variant,
		policy: policy.Normalized(), first: true,
		parts: map[string]int{}, done: map[string]bool{}, roles: map[string]string{}, partOwner: map[string]string{},
	}
	s.prompt = s.Prompt
	oc.route.subscribe(s)
	oc.route.ensureStream(directory)
	go s.pump()
	return s
}

// promptBodies returns the recorded prompt_async request bodies.
func (oc *coaTestOpenCode) promptBodies() []map[string]any {
	oc.mu.Lock()
	defer oc.mu.Unlock()
	return append([]map[string]any(nil), oc.prompts...)
}

// coaTestWriteJSON writes one JSON response from a server handler.
func coaTestWriteJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("coaTestOpenCode: write response: %v", err)
	}
}

// coaTestReadBody decodes one JSON request body from a server handler.
func coaTestReadBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("coaTestOpenCode: decode body: %v", err)
		return map[string]any{}
	}
	return body
}

// coaTestMessageUpdated renders one message.updated frame for a role.
func coaTestMessageUpdated(sessionID, messageID, role string) (string, map[string]any) {
	return "message.updated", map[string]any{
		"info": map[string]any{"id": messageID, "role": role, "sessionID": sessionID},
	}
}

// coaTestTextPart renders one text part of a message.
func coaTestTextPart(sessionID, messageID, partID, text string) (string, map[string]any) {
	return "message.part.updated", map[string]any{"part": map[string]any{
		"id": partID, "messageID": messageID, "sessionID": sessionID, "type": "text", "text": text,
	}}
}

// TestOpenCodeSessionEvents maps the OpenCode bus events to normalized events.
func TestOpenCodeSessionEvents(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())
	sess := oc.session("s1", "", "", "", "", PermissionPolicy{})
	events := coaTestWatch(t, sess.Events())
	oc.sse.wait(t)

	// A part of a user message is dropped: the bus echoes the prompt back.
	typ, props := coaTestMessageUpdated("s1", "m1", "user")
	oc.sse.push(t, typ, props)
	typ, props = coaTestTextPart("s1", "m1", "p1", "my own words")
	oc.sse.push(t, typ, props)

	typ, props = coaTestMessageUpdated("s1", "m2", "assistant")
	oc.sse.push(t, typ, props)
	typ, props = coaTestTextPart("s1", "m2", "p2", "pong")
	oc.sse.push(t, typ, props)

	first := events.next(EventAssistant)
	if first.Text != "pong" || !first.Delta {
		t.Fatalf("first assistant event: %+v", first)
	}
	for _, ev := range events.buf {
		if strings.Contains(ev.Text, "my own words") {
			t.Fatalf("user text leaked into the stream: %+v", ev)
		}
	}

	// One part streamed three times becomes three deltas.
	typ, props = coaTestTextPart("s1", "m2", "p3", "po")
	oc.sse.push(t, typ, props)
	typ, props = coaTestTextPart("s1", "m2", "p3", "pon")
	oc.sse.push(t, typ, props)
	typ, props = coaTestTextPart("s1", "m2", "p3", "pong")
	oc.sse.push(t, typ, props)
	for _, want := range []string{"po", "n", "g"} {
		delta := events.next(EventAssistant)
		if delta.Text != want || !delta.Delta {
			t.Fatalf("delta event: %+v", delta)
		}
	}

	// A tool call ends the open blocks: each goes out once in full.
	oc.sse.push(t, "message.part.updated", map[string]any{"part": map[string]any{
		"id": "p4", "messageID": "m2", "sessionID": "s1", "type": "tool", "tool": "bash",
		"state": map[string]any{
			"status": "completed",
			"input":  map[string]any{"command": "ls"},
			"output": "total 0",
		},
	}})
	for _, want := range []string{"pong", "pong"} {
		if ev := events.next(EventAssistant); ev.Text != want || ev.Delta {
			t.Fatalf("flushed block: %+v", ev)
		}
	}
	tool := events.next(EventTool)
	if tool.Tool == nil || tool.Tool.Name != "bash" || tool.Tool.Kind != ToolExec {
		t.Fatalf("tool event: %+v", tool.Tool)
	}
	if tool.Tool.Status != "completed" {
		t.Fatalf("tool status: %+v", tool.Tool)
	}

	oc.sse.push(t, "session.idle", map[string]any{"sessionID": "s1"})
	idle := events.next(EventResult)
	if idle.Result == nil || idle.Result.IsError || idle.Result.Subtype != "success" {
		t.Fatalf("idle result: %+v", idle.Result)
	}

	oc.sse.push(t, "session.error", map[string]any{
		"sessionID": "s1",
		"error":     map[string]any{"message": "provider failed with 503"},
	})
	failure := events.next(EventError)
	if !strings.HasPrefix(failure.Code, "opencode.") {
		t.Fatalf("error code: %q", failure.Code)
	}

	// The error is remembered, so the next idle ends the turn as an error.
	oc.sse.push(t, "session.idle", map[string]any{"sessionID": "s1"})
	after := events.next(EventResult)
	if after.Result == nil || !after.Result.IsError {
		t.Fatalf("idle after an error: %+v", after.Result)
	}
	if !strings.HasPrefix(after.Result.Code, "opencode.") {
		t.Fatalf("idle after an error: code %q", after.Result.Code)
	}
}

// TestOpenCodeSessionDeleted proves a deleted session ends with a code and an
// exit code instead of a bare channel close.
func TestOpenCodeSessionDeleted(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())
	sess := oc.session("s1", "", "", "", "", PermissionPolicy{})
	events := coaTestWatch(t, sess.Events())
	oc.sse.wait(t)

	oc.sse.push(t, "session.deleted", map[string]any{"sessionID": "s1"})
	exit := events.next(EventExit)
	if exit.Code != "session_deleted" {
		t.Fatalf("exit event: %+v", exit)
	}
	if exit.ExitCode == nil {
		t.Fatalf("exit event has no exit code: %+v", exit)
	}
}

// TestOpenCodeSessionRouting proves two sessions on one server each receive
// only their own events.
func TestOpenCodeSessionRouting(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())
	first := oc.session("s1", "", "", "", "", PermissionPolicy{})
	second := oc.session("s2", "", "", "", "", PermissionPolicy{})
	firstEvents := coaTestWatch(t, first.Events())
	secondEvents := coaTestWatch(t, second.Events())
	oc.sse.wait(t)

	typ, props := coaTestMessageUpdated("s1", "a1", "assistant")
	oc.sse.push(t, typ, props)
	typ, props = coaTestTextPart("s1", "a1", "q1", "one")
	oc.sse.push(t, typ, props)
	typ, props = coaTestMessageUpdated("s2", "b1", "assistant")
	oc.sse.push(t, typ, props)
	typ, props = coaTestTextPart("s2", "b1", "q2", "two")
	oc.sse.push(t, typ, props)

	if ev := firstEvents.next(EventAssistant); ev.Text != "one" {
		t.Fatalf("first session event: %+v", ev)
	}
	if ev := secondEvents.next(EventAssistant); ev.Text != "two" {
		t.Fatalf("second session event: %+v", ev)
	}
}

// TestOpenCodeToolFacts pins the facts of a tool part: the command and the
// work folder of a bash call, the skill of a skill call, the file of a read,
// and the server and the tool of a call to an injected server.
func TestOpenCodeToolFacts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		servers []string
		tool    string
		input   map[string]any
		want    ToolEvent
	}{
		{"bash", nil, "bash", map[string]any{"command": "ls", "workdir": "/w"}, ToolEvent{Kind: ToolExec, Command: "ls", Dir: "/w"}},
		{"skill", nil, "skill", map[string]any{"name": "acme"}, ToolEvent{Kind: ToolOther, Skill: "acme"}},
		{"read", nil, "read", map[string]any{"filePath": "/a/SKILL.md"}, ToolEvent{Kind: ToolRead, File: "/a/SKILL.md"}},
		{"injected server", []string{"acme"}, "acme_job", map[string]any{"x": 1}, ToolEvent{Kind: ToolMCP, Server: "acme", ServerTool: "job"}},
		{"no injected server", nil, "acme_job", nil, ToolEvent{Kind: ToolOther}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := &openCodeSession{openCodeBase: &openCodeBase{mcp: tc.servers}}
			evs := s.parseToolPart(map[string]any{
				"id": "p1", "type": "tool", "tool": tc.tool,
				"state": map[string]any{"status": "completed", "input": tc.input},
			}, "p1")
			if len(evs) != 1 || evs[0].Tool == nil {
				t.Fatalf("events = %+v", evs)
			}
			tool := evs[0].Tool
			if tool.ID != "p1" || tool.Name != tc.tool || tool.Status != "completed" {
				t.Fatalf("tool event = %+v", tool)
			}
			if got := cpTestFacts(tool); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("facts = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestOpenCodePromptBody pins the prompt_async body: model and variant every
// turn, system only on the first turn of the session.
func TestOpenCodePromptBody(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())
	sess := oc.session("s1", t.TempDir(), "be brief", "anthropic/claude-sonnet-4", "high", PermissionPolicy{})
	oc.sse.wait(t)

	events := coaTestWatch(t, sess.Events())
	if err := sess.Prompt(context.Background(), Prompt{Text: "hello"}); err != nil {
		t.Fatalf("first prompt: %v", err)
	}
	// A second prompt during the turn is refused, not queued.
	if err := sess.Prompt(context.Background(), Prompt{Text: "early"}); !errors.Is(err, ErrTurnActive) {
		t.Fatalf("prompt during a turn: %v, want ErrTurnActive", err)
	}
	oc.sse.push(t, "session.idle", map[string]any{"sessionID": "s1"})
	events.next(EventResult)
	if err := sess.Prompt(context.Background(), Prompt{Text: "again"}); err != nil {
		t.Fatalf("second prompt: %v", err)
	}

	bodies := oc.promptBodies()
	if len(bodies) != 2 {
		t.Fatalf("prompt_async bodies: %d", len(bodies))
	}
	model, _ := bodies[0]["model"].(map[string]any)
	if model == nil || model["providerID"] != "anthropic" || model["modelID"] != "claude-sonnet-4" {
		t.Fatalf("first prompt model: %+v", bodies[0]["model"])
	}
	if bodies[0]["variant"] != "high" {
		t.Fatalf("first prompt variant: %+v", bodies[0]["variant"])
	}
	if bodies[0]["system"] != "be brief" {
		t.Fatalf("first prompt system: %+v", bodies[0]["system"])
	}
	if _, ok := bodies[1]["system"]; ok {
		t.Fatalf("second prompt carried system: %+v", bodies[1])
	}
	if bodies[1]["variant"] != "high" {
		t.Fatalf("second prompt variant: %+v", bodies[1]["variant"])
	}
	parts, _ := bodies[0]["parts"].([]any)
	if len(parts) == 0 {
		t.Fatalf("first prompt parts: %+v", bodies[0]["parts"])
	}
	last, _ := parts[len(parts)-1].(map[string]any)
	if last["type"] != "text" || last["text"] != "hello" {
		t.Fatalf("first prompt text part: %+v", last)
	}
}

// TestOpenCodeStreamIsDirectoryScoped pins the OpenCode event-bus scope: the
// /event stream is scoped by directory, so a stream opened without one never
// delivers a session that runs in another directory, and the session hangs
// with no events at all. One stream is kept per directory on the server.
func TestOpenCodeStreamIsDirectoryScoped(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())

	oc.route.ensureStream("/tmp/aw-proj-one")
	oc.sse.wait(t)
	oc.route.ensureStream("/tmp/aw-proj-two")
	oc.route.ensureStream("/tmp/aw-proj-one") // already open: no second stream

	deadline := time.After(3 * time.Second)
	for {
		if len(oc.sse.streamDirs()) >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("got %d /event streams, want 2", len(oc.sse.streamDirs()))
		case <-time.After(10 * time.Millisecond):
		}
	}

	dirs := oc.sse.streamDirs()
	if len(dirs) != 2 {
		t.Fatalf("got %d /event streams %q, want one per directory", len(dirs), dirs)
	}
	if dirs[0] != "/tmp/aw-proj-one" || dirs[1] != "/tmp/aw-proj-two" {
		t.Fatalf("stream directories are %q, want [/tmp/aw-proj-one /tmp/aw-proj-two]", dirs)
	}
	for _, d := range dirs {
		if d == "" {
			t.Fatal("an /event stream was opened without a directory")
		}
	}
}

// TestOpenCodeTurnUsage checks that the turn reports the newest totals of each
// assistant message, also for a free model, with the nested cache counters and
// the reasoning tokens as output.
func TestOpenCodeTurnUsage(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())
	sess := oc.session("s1", "", "", "", "", PermissionPolicy{})
	events := coaTestWatch(t, sess.Events())
	oc.sse.wait(t)

	msg := func(id string, input, output, reasoning, cache float64) {
		oc.sse.push(t, "message.updated", map[string]any{"info": map[string]any{
			"id": id, "role": "assistant", "sessionID": "s1", "modelID": "free-model", "cost": 0,
			"tokens": map[string]any{
				"input": input, "output": output, "reasoning": reasoning,
				"cache": map[string]any{"read": cache, "write": 0},
			},
		}})
	}
	msg("m1", 10, 1, 0, 0)
	msg("m1", 100, 20, 5, 1000) // the same message again, with its final totals
	msg("m2", 50, 10, 0, 2000)
	oc.sse.push(t, "session.idle", map[string]any{"sessionID": "s1"})

	want := Usage{Input: 150, Output: 35, CacheRead: 3000, Reasoning: 5, Model: "free-model"}
	if ev := events.next(EventUsage); ev.Usage == nil || *ev.Usage != want {
		t.Fatalf("turn usage: %+v, want %+v", ev.Usage, want)
	}
	if ev := events.next(EventResult); ev.Result == nil || ev.Result.Usage != want {
		t.Fatalf("result usage: %+v", ev.Result)
	}
}

// TestOpenCodeReasoningPart checks that a reasoning part streams as thought
// deltas and goes out in full when the part ends.
func TestOpenCodeReasoningPart(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())
	sess := oc.session("s1", "", "", "", "", PermissionPolicy{})
	events := coaTestWatch(t, sess.Events())
	oc.sse.wait(t)

	typ, props := coaTestMessageUpdated("s1", "m1", "assistant")
	oc.sse.push(t, typ, props)
	part := func(text string, end float64) map[string]any {
		p := map[string]any{"id": "r1", "messageID": "m1", "sessionID": "s1", "type": "reasoning", "text": text}
		if end > 0 {
			p["time"] = map[string]any{"start": 1, "end": end}
		}
		return map[string]any{"part": p}
	}
	oc.sse.push(t, "message.part.updated", part("Check", 0))
	oc.sse.push(t, "message.part.updated", part("Check the cursor.", 2))
	for _, want := range []string{"Check", " the cursor."} {
		if ev := events.next(EventThought); ev.Text != want || !ev.Delta {
			t.Fatalf("thought delta: %+v", ev)
		}
	}
	if ev := events.next(EventThought); ev.Text != "Check the cursor." || ev.Delta {
		t.Fatalf("full thought: %+v", ev)
	}
	// An ended part sends nothing more, also when the turn ends.
	oc.sse.push(t, "message.part.updated", part("Check the cursor.", 2))
	oc.sse.push(t, "session.idle", map[string]any{"sessionID": "s1"})
	events.next(EventResult)
	for _, ev := range events.buf {
		if ev.Type == EventThought {
			t.Fatalf("the ended part went out again: %+v", ev)
		}
	}
}

// coaTestDeadStream serves a stream that never connects and counts the session
// creates.
func coaTestDeadStream(t *testing.T, w openCodeWire) (*openCodeServer, *int32) {
	t.Helper()
	var posts int32
	ts := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			atomic.AddInt32(&posts, 1)
		}
		rw.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(ts.Close)
	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	s := &openCodeServer{
		port: port, username: "u", password: "p", rt: coaTestRuntime(), wire: w,
		sessions: map[string]openCodeRoute{},
	}
	t.Cleanup(s.stop)
	return s, &posts
}

func TestOpenCodeOpenSessionStreamFails(t *testing.T) {
	s, posts := coaTestDeadStream(t, openCodeV1{})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := s.openSession(ctx, t.TempDir(), "", map[string]any{})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.HasPrefix(err.Error(), "opencode: event stream:") {
		t.Fatalf("err = %v", err)
	}
	if n := atomic.LoadInt32(posts); n != 0 {
		t.Fatalf("session creates = %d, want 0", n)
	}
}

func TestOpenCodeOpenSessionCreate(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())
	id, err := oc.route.openSession(context.Background(), t.TempDir(), "", map[string]any{})
	if err != nil || id != "s1" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
	oc.sse.wait(t)
}

func TestOpenCodeOpenSessionResume(t *testing.T) {
	oc := coaTestNewOpenCode(t, coaTestRuntime())
	dir := t.TempDir()
	id, err := oc.route.openSession(context.Background(), dir, "s1", nil)
	if err != nil || id != "s1" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
	_, err = oc.route.openSession(context.Background(), dir, "missing", nil)
	if !errors.Is(err, ErrResumeUnsupported) {
		t.Fatalf("err = %v, want ErrResumeUnsupported", err)
	}
}

func coaTestAssistants(n int) []Event {
	evs := make([]Event, n)
	for i := range evs {
		evs[i] = Event{Type: EventAssistant, Text: "x"}
	}
	return evs
}

func TestOpenCodeQueueLimit(t *testing.T) {
	b := newOpenCodeBase(coaTestRuntime(), nil, "s1", "", openCodeV1{})
	b.deliver(coaTestAssistants(openCodeQueueLimit + 10))
	b.deliver([]Event{{Type: EventPermission}, {Type: EventExit}})
	if got, want := len(b.queue), openCodeQueueLimit+3; got != want {
		t.Fatalf("queue = %d, want %d", got, want)
	}
	m := b.queue[openCodeQueueLimit]
	if m.Type != EventError || m.Code != CodeEventsDropped || m.EndReason != "" {
		t.Fatalf("marker = %+v", m)
	}
	if b.queue[openCodeQueueLimit+1].Type != EventPermission || b.queue[openCodeQueueLimit+2].Type != EventExit {
		t.Fatalf("control events out of order: %v, %v", b.queue[openCodeQueueLimit+1].Type, b.queue[openCodeQueueLimit+2].Type)
	}
}

func TestOpenCodeQueueLimitResets(t *testing.T) {
	b := newOpenCodeBase(coaTestRuntime(), nil, "s1", "", openCodeV1{})
	go b.pump()
	defer close(b.pumpStop)
	markers := 0
	for round := 0; round < 2; round++ {
		// One call, so the pump sees the whole overflow in one queue.
		b.deliver(append(coaTestAssistants(openCodeQueueLimit+10), Event{Type: EventStatus, Text: "end"}))
		for ev := range b.events {
			if ev.Code == CodeEventsDropped {
				markers++
			}
			if ev.Type == EventStatus {
				break
			}
		}
	}
	if markers != 2 {
		t.Fatalf("markers = %d, want 2", markers)
	}
}
