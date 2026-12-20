package agentwire

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func toTestMain(t *testing.T) TranscriptRead {
	t.Helper()
	return trTestRead(t, Transcript{Harness: OMP, Path: trTestPath("omp", "session-v3-19.7.1", "main.jsonl")},
		TranscriptOptions{Final: true, Text: true})
}

func toTestSub(t *testing.T) TranscriptRead {
	t.Helper()
	return trTestRead(t, Transcript{Harness: OMP, Path: trTestPath("omp", "session-v3-19.7.1", "main", "Scout.jsonl")},
		TranscriptOptions{Final: true})
}

func TestReadOMPUsageAndTools(t *testing.T) {
	r := toTestMain(t)
	if r.Info.ID != trTestOMPMainID || r.Info.Cwd != "/work/app" || r.Info.Version != "19.7.1" ||
		!r.Info.Started.Equal(trTestAt(t, "2026-12-17T10:00:00.000Z")) {
		t.Fatalf("info: %+v", r.Info)
	}
	var usages, asides []TranscriptEvent
	tools := map[string]TranscriptEvent{}
	var results []TranscriptEvent
	var textCount int
	for _, ev := range r.Events {
		switch ev.Type {
		case EventUsage:
			if ev.Aside {
				asides = append(asides, ev)
			} else {
				usages = append(usages, ev)
			}
		case EventTool:
			if ev.Tool != nil {
				tools[ev.Tool.ID] = ev
			}
		case EventResult:
			results = append(results, ev)
		case EventAssistant:
			if ev.Text != "<text>" {
				t.Fatalf("assistant text: %+v", ev)
			}
			textCount++
		}
	}
	if textCount != 2 {
		t.Fatalf("assistant text count = %d", textCount)
	}
	if len(usages) != 2 {
		t.Fatalf("got %d usage events: %+v", len(usages), usages)
	}
	want := []Usage{
		{Input: 100, Output: 20, CacheRead: 10, CacheCreation: 5, Reasoning: 4, CostUSD: 0.01, Model: "model-a", MessageID: "resp-1"},
		{Input: 50, Output: 10, CacheRead: 2, Reasoning: 1, CostUSD: 0.005, Model: "model-a", MessageID: "resp-2"},
	}
	for i, u := range usages {
		if u.Usage == nil || *u.Usage != want[i] {
			t.Fatalf("usage %d = %+v, want %+v", i, u.Usage, want[i])
		}
		if u.ID != want[i].MessageID {
			t.Fatalf("usage %d id = %q", i, u.ID)
		}
	}
	if !usages[0].Start.Equal(time.UnixMilli(1797501602000).UTC()) || !usages[0].At.Equal(time.UnixMilli(1797501603000).UTC()) {
		t.Fatalf("resp-1 interval: %s %s", usages[0].Start, usages[0].At)
	}
	if !usages[1].Start.Equal(time.UnixMilli(1797501605000).UTC()) || !usages[1].At.Equal(time.UnixMilli(1797501606000).UTC()) {
		t.Fatalf("resp-2 interval: %s %s", usages[1].Start, usages[1].At)
	}
	if len(asides) != 1 || asides[0].Usage == nil ||
		asides[0].Usage.MessageID != trTestOMPMainID+":mu1" || asides[0].Usage.Model != "model-b" ||
		asides[0].Usage.Input != 5 || asides[0].Usage.Output != 2 {
		t.Fatalf("aside: %+v", asides)
	}
	bash := tools["call-bash"]
	if bash.Tool == nil || bash.Tool.Name != "bash" || bash.Tool.Kind != ToolExec ||
		bash.Tool.Input != `{"command":"ls"}` || bash.Tool.Status != "completed" {
		t.Fatalf("bash: %+v", bash.Tool)
	}
	if !bash.Start.Equal(trTestAt(t, "2026-12-17T10:00:03.100Z")) || !bash.At.Equal(trTestAt(t, "2026-12-17T10:00:03.500Z")) {
		t.Fatalf("bash interval: %s %s", bash.Start, bash.At)
	}
	task := tools["call-task"]
	if task.Tool == nil || task.Tool.Name != "task" || task.Tool.Input != `{"agent":"scout","task":"\u003ctext\u003e"}` ||
		!task.SubAgent || task.Tool.Status != "completed" {
		t.Fatalf("task: %+v %+v", task.Tool, task)
	}
	if len(results) != 1 || results[0].Turn != 1 || results[0].Result.Subtype != "success" {
		t.Fatalf("results: %+v", results)
	}
	if want := (Usage{Input: 150, Output: 30, CacheRead: 12, CacheCreation: 5, Reasoning: 5, CostUSD: 0.015}); results[0].Result.Usage != want {
		t.Fatalf("result usage = %+v, want %+v", results[0].Result.Usage, want)
	}
}

func TestReadOMPSubagentInfo(t *testing.T) {
	r := toTestSub(t)
	info := r.Info
	if info.ID != trTestOMPSubID || info.Parent != trTestOMPMainID || info.Root != trTestOMPMainID ||
		info.Agent != "Scout" || info.AgentType != "scout" || info.Model != "provider/model-a" ||
		info.Version != "19.7.1" || info.Cwd != "/work/app" ||
		!info.Started.Equal(trTestAt(t, "2026-12-17T10:00:00.500Z")) {
		t.Fatalf("info: %+v", info)
	}
	if len([]rune(info.Task)) != 200 || info.Task == "" {
		t.Fatalf("task len %d: %q", len([]rune(info.Task)), info.Task)
	}
}

func TestReadOMPToolFacts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	data := strings.Join([]string{
		`{"type":"session","version":3,"id":"01a23456-789a-7bcd-8ef0-123456789abe","timestamp":"2026-12-17T10:00:00.000Z","cwd":"/work/acme"}`,
		`{"type":"message","id":"e1","timestamp":"2026-12-17T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"run"}],"timestamp":1797501601000}}`,
		`{"type":"message","id":"e2","timestamp":"2026-12-17T10:00:02.000Z","message":{"role":"assistant","model":"model-a","responseId":"resp-1","stopReason":"toolUse","timestamp":1797501602000,"completedAt":1797501603000,"content":[{"type":"toolCall","id":"call-done","name":"bash","arguments":{"command":"acme check"}},{"type":"toolCall","id":"call-open","name":"bash","arguments":{"command":"acme build"}}]}}`,
		`{"type":"message","id":"e3","timestamp":"2026-12-17T10:00:03.500Z","message":{"role":"toolResult","toolCallId":"call-done","toolName":"bash","isError":false,"timestamp":1797501603500}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	r := trTestRead(t, Transcript{Harness: OMP, Path: path}, TranscriptOptions{Final: true})
	if r.Info.Cwd != "/work/acme" {
		t.Fatalf("cwd = %q", r.Info.Cwd)
	}
	tools := map[string]*ToolEvent{}
	for _, ev := range r.Events {
		if ev.Type == EventTool && ev.Tool != nil {
			tools[ev.Tool.ID] = ev.Tool
		}
	}
	done := tools["call-done"]
	if done == nil || done.Kind != ToolExec || done.Command != "acme check" || done.Dir != "" || done.Status != "completed" {
		t.Fatalf("done: %+v", done)
	}
	open := tools["call-open"]
	if open == nil || open.Kind != ToolExec || open.Command != "acme build" || open.Dir != "" || open.Status != "cancelled" {
		t.Fatalf("open: %+v", open)
	}
}
