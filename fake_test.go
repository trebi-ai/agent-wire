package agentwire

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"
)

// rtTestFakeScript emits one frame of each vocabulary kind and exits cleanly.
const rtTestFakeScript = `echo '{"type":"init","session_id":"s1"}'
echo '{"type":"assistant","text":"hello"}'
echo '{"type":"tool","id":"t1","name":"Bash","status":"started"}'
echo '{"type":"tool","id":"t1","name":"Bash","status":"completed"}'
echo '{"type":"permission","id":"p1","tool":"Bash","question":"run it?"}'
echo '{"type":"thought","text":"hm"}'
echo '{"type":"result","subtype":"success","text":"done"}'`

// rtTestCollectEvents drains a session until its event channel closes.
func rtTestCollectEvents(t *testing.T, s Session) []Event {
	t.Helper()
	var out []Event
	deadline := time.After(15 * time.Second)
	for {
		select {
		case e, ok := <-s.Events():
			if !ok {
				return out
			}
			out = append(out, e)
		case <-deadline:
			t.Fatalf("timed out with events %v", rtTestEventTypes(out))
		}
	}
}

// rtTestEventTypes lists the event types of a transcript, for failure output.
func rtTestEventTypes(events []Event) []EventType {
	out := make([]EventType, 0, len(events))
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}

// TestFakeDriverScriptEventOrder covers the scripted transcript: each frame
// becomes its event, in order, and EventExit is last.
func TestFakeDriverScriptEventOrder(t *testing.T) {
	rtTestSkipWithoutShell(t)
	sess, err := FakeDriver{Script: rtTestFakeScript}.Start(context.Background(), StartRequest{Harness: Fake})
	if err != nil {
		t.Fatalf("start the fake session: %v", err)
	}
	t.Cleanup(func() { rtTestCloseSession(t, sess) })

	events := rtTestCollectEvents(t, sess)
	want := []EventType{EventInit, EventAssistant, EventTool, EventTool, EventPermission, EventThought, EventResult, EventExit}
	if got := rtTestEventTypes(events); !slices.Equal(got, want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	if got := sess.ID(); got != "s1" {
		t.Fatalf("session id = %q, want s1", got)
	}
	if events[1].Text != "hello" || events[1].SessionID != "s1" {
		t.Fatalf("assistant event = %+v, want the scripted text", events[1])
	}
	if tool := events[2].Tool; tool == nil || tool.ID != "t1" || tool.Name != "Bash" || tool.Status != "started" {
		t.Fatalf("tool start event = %+v", events[2].Tool)
	}
	// A frame with no input gives an empty input, and the name gives the kind.
	if tool := events[2].Tool; tool.Kind != ToolExec || tool.Input != "" || tool.Command != "" {
		t.Fatalf("tool start facts = %+v", tool)
	}
	if tool := events[3].Tool; tool == nil || tool.ID != "t1" || tool.Status != "completed" {
		t.Fatalf("tool completion event = %+v", events[3].Tool)
	}
	if perm := events[4].Permission; perm == nil || perm.ID != "p1" || perm.Tool != "Bash" {
		t.Fatalf("permission event = %+v", events[4].Permission)
	}
	if th := events[5]; th.Text != "hm" || th.Delta {
		t.Fatalf("thought event = %+v", th)
	}
	if res := events[6].Result; res == nil || res.Subtype != "success" || res.IsError {
		t.Fatalf("result event = %+v", events[6].Result)
	}
	last := events[len(events)-1]
	if last.Type != EventExit || last.ExitCode == nil || *last.ExitCode != 0 {
		t.Fatalf("last event = %+v, want a clean exit", last)
	}
}

// TestFakeDriverEnvScript covers the environment override: an empty Script
// takes the script from AGENTWIRE_FAKE_SCRIPT.
func TestFakeDriverEnvScript(t *testing.T) {
	rtTestSkipWithoutShell(t)
	const script = `echo '{"type":"init","session_id":"env-1"}'
echo '{"type":"assistant","text":"from-env"}'
echo '{"type":"result","subtype":"success"}'`
	t.Setenv(FakeScriptEnv, script)

	sess, err := FakeDriver{}.Start(context.Background(), StartRequest{Harness: Fake})
	if err != nil {
		t.Fatalf("start the fake session: %v", err)
	}
	t.Cleanup(func() { rtTestCloseSession(t, sess) })

	events := rtTestCollectEvents(t, sess)
	want := []EventType{EventInit, EventAssistant, EventResult, EventExit}
	if got := rtTestEventTypes(events); !slices.Equal(got, want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	if events[0].SessionID != "env-1" || events[1].Text != "from-env" {
		t.Fatalf("env script events = %+v", events)
	}
}

// TestFakeDriverResultUsage covers the optional usage and session id of a
// fake result frame.
func TestFakeDriverResultUsage(t *testing.T) {
	rtTestSkipWithoutShell(t)
	const script = `echo '{"type":"result","subtype":"success","session_id":"s2","usage":{"input":12,"output":4,"model":"m1"}}'`
	sess, err := FakeDriver{Script: script}.Start(context.Background(), StartRequest{Harness: Fake})
	if err != nil {
		t.Fatalf("start the fake session: %v", err)
	}
	t.Cleanup(func() { rtTestCloseSession(t, sess) })

	events := rtTestCollectEvents(t, sess)
	res := events[0].Result
	if res == nil || res.SessionID != "s2" || res.Usage.Input != 12 || res.Usage.Output != 4 || res.Usage.Model != "m1" {
		t.Fatalf("result event = %+v", res)
	}
}

// TestFakeDriverUsageFrame reads a usage frame and a result with models.
func TestFakeDriverUsageFrame(t *testing.T) {
	rtTestSkipWithoutShell(t)
	const script = `echo '{"type":"usage","input":3,"output":9,"cache_read":40,"cache_creation":30,"cache_creation_5m":10,"cache_creation_1h":20,"reasoning":4,"model":"m1","message_id":"msg_1","parent_tool_use_id":"tool_1","cost_usd":0.5}'
echo '{"type":"result","subtype":"success","usage":{"input":5,"output":11,"model":"m1"},"models":[{"input":3,"output":9,"model":"m1"},{"input":2,"output":2,"model":"m2"}]}'`
	sess, err := FakeDriver{Script: script}.Start(context.Background(), StartRequest{Harness: Fake})
	if err != nil {
		t.Fatalf("start the fake session: %v", err)
	}
	t.Cleanup(func() { rtTestCloseSession(t, sess) })

	var usage *Usage
	var res *Result
	for _, e := range rtTestCollectEvents(t, sess) {
		switch e.Type {
		case EventUsage:
			usage = e.Usage
		case EventResult:
			res = e.Result
		}
	}
	want := Usage{Input: 3, Output: 9, CacheRead: 40, CacheCreation: 30, CacheCreation5m: 10, CacheCreation1h: 20,
		Reasoning: 4, Model: "m1", MessageID: "msg_1", ParentToolUseID: "tool_1", CostUSD: 0.5}
	if usage == nil || *usage != want {
		t.Fatalf("usage = %+v, want %+v", usage, want)
	}
	models := []Usage{{Input: 3, Output: 9, Model: "m1"}, {Input: 2, Output: 2, Model: "m2"}}
	if res == nil || res.Usage != (Usage{Input: 5, Output: 11, Model: "m1"}) || !slices.Equal(res.Models, models) {
		t.Fatalf("result = %+v", res)
	}
}

// TestFakeDriverNonZeroExit covers the failure path: a script that exits
// non-zero produces an error event and a non-zero EventExit.
func TestFakeDriverNonZeroExit(t *testing.T) {
	rtTestSkipWithoutShell(t)
	sess, err := FakeDriver{Script: "exit 3"}.Start(context.Background(), StartRequest{Harness: Fake})
	if err != nil {
		t.Fatalf("start the fake session: %v", err)
	}
	t.Cleanup(func() { rtTestCloseSession(t, sess) })

	events := rtTestCollectEvents(t, sess)
	if len(events) == 0 {
		t.Fatal("no events for a failing script")
	}
	last := events[len(events)-1]
	if last.Type != EventExit {
		t.Fatalf("last event = %q, want exit: %v", last.Type, rtTestEventTypes(events))
	}
	if last.ExitCode == nil || *last.ExitCode == 0 {
		t.Fatalf("exit event = %+v, want a non-zero exit code", last)
	}
	var sawError bool
	for _, e := range events {
		if e.Type != EventError {
			continue
		}
		sawError = true
		if e.ExitCode == nil || *e.ExitCode != 3 {
			t.Fatalf("error event exit code = %v, want 3", e.ExitCode)
		}
	}
	if !sawError {
		t.Fatalf("no EventError for a non-zero exit: %v", rtTestEventTypes(events))
	}
}

// TestFakeDriverOverridesHarnessOnRuntime covers the substitution point: a
// FakeDriver replaces the built-in driver for a harness, and Runtime.Start
// then drives the fake.
func TestFakeDriverOverridesHarnessOnRuntime(t *testing.T) {
	rtTestSkipWithoutShell(t)
	rt := New(Options{})
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	if d, ok := rt.Driver(Claude); !ok || d.Name() != string(Claude) {
		t.Fatalf("built-in driver = %v ok=%v, want the claude driver", d, ok)
	}
	rt.SetDriver(Claude, FakeDriver{Script: rtTestFakeScript})
	if d, ok := rt.Driver(Claude); !ok || d.Name() != string(Fake) {
		t.Fatalf("overridden driver = %v ok=%v, want the fake", d, ok)
	}

	sess, err := rt.Start(context.Background(), StartRequest{Harness: Claude})
	if err != nil {
		t.Fatalf("Start through the fake override: %v", err)
	}
	t.Cleanup(func() { rtTestCloseSession(t, sess) })
	events := rtTestCollectEvents(t, sess)
	if len(events) < 2 || events[0].Type != EventInit || events[1].Text != "hello" {
		t.Fatalf("Runtime.Start did not drive the fake script: %v", rtTestEventTypes(events))
	}
	if sess.Provider() != string(Fake) {
		t.Fatalf("session provider = %q, want fake", sess.Provider())
	}
}

// TestFakeToolFrameFacts pins the tool frame: the kind comes from the kind key
// or from the tool name, an object input becomes its JSON text, and the frame
// gives the same facts as a vendor frame.
func TestFakeToolFrameFacts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		frame string
		input string
		want  ToolEvent
		paths []string
	}{
		{"tool name gives the kind", `{"type":"tool","id":"t1","name":"Bash","input":{"command":"ls"}}`, `{"command":"ls"}`, ToolEvent{Kind: ToolExec, Command: "ls"}, nil},
		{"kind key", `{"type":"tool","id":"t1","name":"command","kind":"exec","input":{"command":"ls","cwd":"/w"}}`, `{"command":"ls","cwd":"/w"}`, ToolEvent{Kind: ToolExec, Command: "ls", Dir: "/w"}, nil},
		{"skill", `{"type":"tool","id":"t1","name":"Skill","input":{"skill":"acme"}}`, `{"skill":"acme"}`, ToolEvent{Kind: ToolOther, Skill: "acme"}, nil},
		{"read", `{"type":"tool","id":"t1","name":"Read","input":{"file_path":"/a/SKILL.md"}}`, `{"file_path":"/a/SKILL.md"}`, ToolEvent{Kind: ToolRead, File: "/a/SKILL.md"}, nil},
		{"edit paths", `{"type":"tool","id":"t1","name":"Edit","input":{"file_path":"/a/x.go"}}`, `{"file_path":"/a/x.go"}`, ToolEvent{Kind: ToolEdit}, []string{"/a/x.go"}},
		{"mcp name", `{"type":"tool","id":"t1","name":"mcp__acme__echo","input":{"text":"hi"}}`, `{"text":"hi"}`, ToolEvent{Kind: ToolMCP, Server: "acme", ServerTool: "echo"}, nil},
		{"string input", `{"type":"tool","id":"t1","name":"Bash","input":"ls -la"}`, `ls -la`, ToolEvent{Kind: ToolExec, Command: "ls -la"}, nil},
		{"no input", `{"type":"tool","id":"t1","name":"Bash"}`, "", ToolEvent{Kind: ToolExec}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			evs := (&fakeProtocol{}).Parse([]byte(tc.frame))
			if len(evs) != 1 || evs[0].Type != EventTool || evs[0].Tool == nil {
				t.Fatalf("events = %+v", evs)
			}
			tool := evs[0].Tool
			if tool.ID != "t1" || tool.Status != "started" || tool.Input != tc.input {
				t.Fatalf("tool event = %+v", tool)
			}
			if got := cpTestFacts(tool); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("facts = %+v, want %+v", got, tc.want)
			}
			if !slices.Equal(tool.Paths, tc.paths) {
				t.Fatalf("paths = %q, want %q", tool.Paths, tc.paths)
			}
		})
	}
}
