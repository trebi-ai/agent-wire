package agentwire

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
)

// This file tests the Claude token usage: modelUsage, the change of each
// turn, the message id of each usage event, the cache split, sub-agents,
// thinking tokens and resume.

const (
	cuTestAllow    = "testdata/claude/0.3.273-2.1.267/permission_allow.ndjson"
	cuTestHaiku45  = "claude-haiku-4-5-20251001"
	cuTestTwoTurns = "testdata/claude/live-2.1.346/two_turns.ndjson"
	cuTestResume   = "testdata/claude/live-2.1.346/resume.ndjson"
	cuTestSubagent = "testdata/claude/live-2.1.346/subagent.ndjson"
)

// cuTestResults returns the result payloads of the events.
func cuTestResults(evs []Event) []*Result {
	var out []*Result
	for _, e := range evs {
		if e.Type == EventResult {
			out = append(out, e.Result)
		}
	}
	return out
}

// cuTestUsages returns the payloads of the usage events.
func cuTestUsages(evs []Event) []Usage {
	var out []Usage
	for _, e := range evs {
		if e.Type == EventUsage {
			out = append(out, *e.Usage)
		}
	}
	return out
}

// cuTestNoCost returns u with no cost, for an exact compare of the counters.
func cuTestNoCost(u Usage) Usage {
	u.CostUSD = 0
	return u
}

func cuTestNear(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestClaudeModelUsageTotals(t *testing.T) {
	t.Parallel()
	evs := cpTestClaudeParseFile(t, cpTestClaudeProto(t, PermissionPolicy{}), cuTestAllow)
	res := cpTestFirstEvent(evs, EventResult).Result
	want := Usage{Input: 947, Output: 120, CacheRead: 66312, CacheCreation: 189, CacheCreation1h: 189, Model: cuTestHaiku45}
	if cuTestNoCost(res.Usage) != want || !cuTestNear(res.Usage.CostUSD, 0.0085562) {
		t.Fatalf("usage = %+v, want %+v and cost 0.0085562", res.Usage, want)
	}
	if len(res.Models) != 1 || cuTestNoCost(res.Models[0]) != want {
		t.Fatalf("models = %+v", res.Models)
	}
}

func TestClaudeModelUsageDelta(t *testing.T) {
	t.Parallel()
	frame := func(models string) []byte {
		return []byte(`{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"input_tokens":1,"output_tokens":1},"modelUsage":` + models + `}`)
	}
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	var got []*Result
	for _, models := range []string{
		`{"A":{"inputTokens":100,"outputTokens":10}}`,
		`{"A":{"inputTokens":150,"outputTokens":20},"B":{"inputTokens":30,"outputTokens":5}}`,
		`{"A":{"inputTokens":40,"outputTokens":4}}`,
	} {
		got = append(got, cuTestResults(proto.Parse(frame(models)))...)
	}
	if len(got) != 3 {
		t.Fatalf("results = %d", len(got))
	}
	turn2 := []Usage{{Input: 50, Output: 10, Model: "A"}, {Input: 30, Output: 5, Model: "B"}}
	if !slices.Equal(got[1].Models, turn2) || got[1].Usage != (Usage{Input: 80, Output: 15, Model: "A"}) {
		t.Fatalf("turn 2 = %+v %+v", got[1].Models, got[1].Usage)
	}
	// A count that goes down is a new count.
	if turn3 := []Usage{{Input: 40, Output: 4, Model: "A"}}; !slices.Equal(got[2].Models, turn3) {
		t.Fatalf("turn 3 models = %+v", got[2].Models)
	}
}

// TestClaudeModelUsageTwoTurns replays two turns of one process. The change
// of modelUsage is the same as model_usage_since_last_result.
func TestClaudeModelUsageTwoTurns(t *testing.T) {
	t.Parallel()
	withSince := cuTestResults(cpTestClaudeParseFile(t, cpTestClaudeProto(t, PermissionPolicy{}), cuTestTwoTurns))
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	var withTotals []*Result
	for _, line := range cpTestClaudeLines(t, cuTestTwoTurns) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		delete(m, "model_usage_since_last_result")
		b, _ := json.Marshal(m)
		withTotals = append(withTotals, cuTestResults(proto.Parse(b))...)
	}
	if len(withSince) != 2 || len(withTotals) != 2 {
		t.Fatalf("results = %d and %d, want 2", len(withSince), len(withTotals))
	}
	want := Usage{Input: 2, Output: 4, CacheRead: 15529, CacheCreation: 4586, CacheCreation1h: 4586, Model: "claude-haiku-5-5"}
	for _, res := range []*Result{withSince[1], withTotals[1]} {
		if cuTestNoCost(res.Usage) != want || !cuTestNear(res.Usage.CostUSD, 0.00107469) {
			t.Fatalf("turn 2 usage = %+v, want %+v", res.Usage, want)
		}
		if len(res.Models) != 1 || cuTestNoCost(res.Models[0]) != want {
			t.Fatalf("turn 2 models = %+v", res.Models)
		}
	}
}

func TestClaudeResultWithoutModelUsage(t *testing.T) {
	t.Parallel()
	evs := cpTestClaudeParseFile(t, cpTestClaudeProto(t, PermissionPolicy{}), "testdata/claude/0.3.273-2.1.267/mcp_auto_allow.ndjson")
	res := cpTestFirstEvent(evs, EventResult).Result
	if res.Usage.Input != 8 || res.Usage.Output != 17 || res.Models != nil {
		t.Fatalf("result = %+v", res)
	}
	evs = cpTestClaudeParseFile(t, cpTestClaudeProto(t, PermissionPolicy{}), "testdata/claude/basic.ndjson")
	if res := cpTestFirstEvent(evs, EventResult).Result; res.Usage.Model != "claude-sonnet-4-5" || res.Models != nil {
		t.Fatalf("basic result = %+v", res)
	}
}

func TestClaudeUsageMessageID(t *testing.T) {
	t.Parallel()
	usages := cuTestUsages(cpTestClaudeParseFile(t, cpTestClaudeProto(t, PermissionPolicy{}), cuTestAllow))
	if len(usages) != 6 {
		t.Fatalf("usage events = %d, want 6: %+v", len(usages), usages)
	}
	last := map[string]Usage{}
	count := map[string]int{}
	for _, u := range usages {
		if u.Model != cuTestHaiku45 {
			t.Fatalf("usage model = %q", u.Model)
		}
		last[u.MessageID] = u
		count[u.MessageID]++
	}
	first, second := last["msg_011Cf7BNsqZrSx378azRxMhS"], last["msg_011Cf7BNypz49MQWCGy1wnot"]
	if count[first.MessageID] != 3 || count[second.MessageID] != 3 || len(count) != 2 {
		t.Fatalf("events per message = %v", count)
	}
	if first.Output != 100 || second.Output != 5 {
		t.Fatalf("last outputs = %d and %d, want 100 and 5", first.Output, second.Output)
	}
	sum := claudeUsageAdd(first, second)
	if sum.Input != 8 || sum.Output != 105 || sum.CacheRead != 66312 || sum.CacheCreation != 189 {
		t.Fatalf("sum of the last events = %+v", sum)
	}
}

func TestClaudeUsageCacheSplit(t *testing.T) {
	t.Parallel()
	var second []Usage
	for _, u := range cuTestUsages(cpTestClaudeParseFile(t, cpTestClaudeProto(t, PermissionPolicy{}), cuTestAllow)) {
		if u.MessageID == "msg_011Cf7BNypz49MQWCGy1wnot" {
			second = append(second, u)
		}
	}
	if len(second) != 3 {
		t.Fatalf("events of the second message = %+v", second)
	}
	for _, u := range second {
		if u.CacheCreation1h != 189 || u.CacheCreation5m != 0 {
			t.Fatalf("split = %+v, want 1h 189", u)
		}
	}
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	evs := proto.Parse([]byte(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_5m","model":"m","usage":{"input_tokens":3,"cache_creation_input_tokens":120,"cache_creation":{"ephemeral_5m_input_tokens":120,"ephemeral_1h_input_tokens":0}}}},"parent_tool_use_id":null}`))
	if u := cuTestUsages(evs); len(u) != 1 || u[0].CacheCreation5m != 120 || u[0].CacheCreation1h != 0 {
		t.Fatalf("5m split = %+v", u)
	}
}

func TestClaudeSubagentUsage(t *testing.T) {
	t.Parallel()
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	start := func(id, parent string) string {
		return `{"type":"stream_event","event":{"type":"message_start","message":{"id":"` + id + `","model":"m","usage":{"input_tokens":1,"output_tokens":1}}},"parent_tool_use_id":` + parent + `}`
	}
	delta := func(parent string) string {
		return `{"type":"stream_event","event":{"type":"message_delta","usage":{"input_tokens":1,"output_tokens":9}},"parent_tool_use_id":` + parent + `}`
	}
	var usages []Usage
	for _, line := range []string{start("msg_sub", `"toolu_A"`), start("msg_main", "null"), delta(`"toolu_A"`), delta("null")} {
		usages = append(usages, cuTestUsages(proto.Parse([]byte(line)))...)
	}
	if len(usages) != 4 {
		t.Fatalf("usage events = %+v", usages)
	}
	if u := usages[2]; u.MessageID != "msg_sub" || u.ParentToolUseID != "toolu_A" || u.Model != "m" {
		t.Fatalf("sub-agent delta = %+v", u)
	}
	if u := usages[3]; u.MessageID != "msg_main" || u.ParentToolUseID != "" {
		t.Fatalf("main delta = %+v", u)
	}

	// The recorded sub-agent runs on another model. Its usage names the
	// Agent tool call, and the turn has two models.
	evs := cpTestClaudeParseFile(t, cpTestClaudeProto(t, PermissionPolicy{}), cuTestSubagent)
	tools := map[string]string{}
	sub := 0
	for _, e := range evs {
		if e.Type == EventTool && e.Tool.Status == "started" {
			tools[e.Tool.ID] = e.Tool.Name
		}
		if e.Type != EventUsage || e.Usage.ParentToolUseID == "" {
			continue
		}
		sub++
		if name := tools[e.Usage.ParentToolUseID]; name != "Agent" {
			t.Fatalf("sub-agent usage %+v names tool %q", e.Usage, name)
		}
		if e.Usage.Model != "claude-sonnet-5-5" || e.Usage.CacheCreation5m != 10776 {
			t.Fatalf("sub-agent usage = %+v", e.Usage)
		}
	}
	if sub == 0 {
		t.Fatal("no sub-agent usage event")
	}
	res := cuTestResults(evs)[0]
	if len(res.Models) != 2 || res.Models[0].Model != "claude-haiku-5-5" || res.Models[1].Model != "claude-sonnet-5-5" {
		t.Fatalf("models = %+v", res.Models)
	}
	if res.Usage.Model != "claude-haiku-5-5" || res.Usage.Output != 175 || res.Usage.CacheCreation5m != 10776 {
		t.Fatalf("usage = %+v", res.Usage)
	}
}

func TestClaudeThinkingTokens(t *testing.T) {
	t.Parallel()
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	evs := proto.Parse([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"input_tokens":5,"output_tokens":90,"output_tokens_details":{"thinking_tokens":40}},"modelUsage":{"m":{"inputTokens":5,"outputTokens":90,"thinkingTokens":40}}}`))
	res := cuTestResults(evs)[0]
	if res.Usage.Reasoning != 40 || res.Usage.Output != 90 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	u := messageUsage(map[string]any{"output_tokens": 90.0, "output_tokens_details": map[string]any{"thinking_tokens": 40.0}})
	if u.Reasoning != 40 || u.Output != 90 {
		t.Fatalf("message usage = %+v", u)
	}
}

// TestClaudeResumeBaseline: after a resume, modelUsage also counts the
// earlier processes. The first result takes result.usage, and its totals
// only become the base.
func TestClaudeResumeBaseline(t *testing.T) {
	t.Parallel()
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	proto.resumed = true
	frame := func(in, out int, models string) []byte {
		b, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "ok",
			"usage": map[string]any{"input_tokens": in, "output_tokens": out}})
		return append(b[:len(b)-1], []byte(`,"modelUsage":`+models+`}`)...)
	}
	first := cuTestResults(proto.Parse(frame(2, 6, `{"m":{"inputTokens":600,"outputTokens":140}}`)))[0]
	if first.Usage != (Usage{Input: 2, Output: 6}) || first.Models != nil {
		t.Fatalf("first result = %+v", first)
	}
	second := cuTestResults(proto.Parse(frame(3, 4, `{"m":{"inputTokens":603,"outputTokens":144}}`)))[0]
	if want := []Usage{{Input: 3, Output: 4, Model: "m"}}; !slices.Equal(second.Models, want) {
		t.Fatalf("second models = %+v", second.Models)
	}
}

// TestClaudeResumeSinceLastResult replays the recorded turn after a resume.
// Its modelUsage and total_cost_usd count the earlier process too, so the
// turn comes from model_usage_since_last_result.
func TestClaudeResumeSinceLastResult(t *testing.T) {
	t.Parallel()
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	proto.resumed = true
	res := cuTestResults(cpTestClaudeParseFile(t, proto, cuTestResume))[0]
	want := Usage{Input: 2, Output: 6, CacheRead: 20090, CacheCreation: 68, CacheCreation1h: 68, Model: "claude-haiku-5-5"}
	if cuTestNoCost(res.Usage) != want || !cuTestNear(res.Usage.CostUSD, 0.0002177) {
		t.Fatalf("usage = %+v, want %+v and cost 0.0002177", res.Usage, want)
	}
}

// TestClaudeTaskNotificationSince gives the tokens of a task notification
// result to the next turn.
func TestClaudeTaskNotificationSince(t *testing.T) {
	t.Parallel()
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	if _, err := proto.EncodePrompt(Prompt{Text: "q"}); err != nil {
		t.Fatal(err)
	}
	notice := `{"type":"result","subtype":"success","is_error":false,"result":"","origin":{"kind":"task-notification"},"usage":{"input_tokens":0,"output_tokens":0},"model_usage_since_last_result":{"m":{"inputTokens":5,"outputTokens":1}}}`
	real := `{"type":"result","subtype":"success","is_error":false,"result":"done","usage":{"input_tokens":8,"output_tokens":2},"model_usage_since_last_result":{"m":{"inputTokens":8,"outputTokens":2}}}`
	if r := cuTestResults(proto.Parse([]byte(notice))); r != nil {
		t.Fatalf("notice gave a result: %+v", r)
	}
	res := cuTestResults(proto.Parse([]byte(real)))[0]
	if res.Usage != (Usage{Input: 13, Output: 3, Model: "m"}) {
		t.Fatalf("usage = %+v", res.Usage)
	}
}
