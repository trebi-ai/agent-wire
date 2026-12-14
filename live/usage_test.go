//go:build live

package live

import (
	"cmp"
	"context"
	"testing"
	"time"

	"github.com/trebi-ai/agent-wire"
)

// liveUsagePrompt starts one sub-agent in the foreground.
const liveUsagePrompt = "Call the Agent tool one time with subagent_type general-purpose, model haiku, " +
	"run_in_background false, description ping, and prompt 'Reply with PONG only. Use no tools.' " +
	"Then reply with its answer only."

// liveUsageTurn is what TestLiveUsage reads in one turn.
type liveUsageTurn struct {
	result *agentwire.Result
	// last is the last usage event of each message.
	last map[string]agentwire.Usage
	// agents holds the ids of the Agent tool calls.
	agents map[string]bool
	// raw holds the vendor frames of the usage events.
	raw [][]byte
}

// liveUsageRun writes one prompt and reads until the result.
func liveUsageRun(t *testing.T, h agentwire.Harness, s agentwire.Session, prompt string) *liveUsageTurn {
	t.Helper()
	liveTestPrompt(t, h, s, prompt, liveTestTurnTimeout)
	turn := &liveUsageTurn{last: map[string]agentwire.Usage{}, agents: map[string]bool{}}
	deadline := time.After(liveTestTurnTimeout)
	for turn.result == nil {
		select {
		case ev, ok := <-s.Events():
			if !ok {
				t.Fatalf("live tier: %s: events closed before the result", h)
			}
			switch ev.Type {
			case agentwire.EventTool:
				if ev.Tool.Status == "started" && (ev.Tool.Name == "Agent" || ev.Tool.Name == "Task") {
					turn.agents[ev.Tool.ID] = true
				}
			case agentwire.EventUsage:
				turn.last[ev.Usage.MessageID] = *ev.Usage
				turn.raw = append(turn.raw, ev.Raw)
				if p := ev.Usage.ParentToolUseID; p != "" && !turn.agents[p] {
					t.Errorf("live tier: %s: usage %+v names no Agent tool call", h, *ev.Usage)
				}
			case agentwire.EventResult:
				turn.result = ev.Result
			}
		case <-deadline:
			t.Fatalf("live tier: %s: no result within %s", h, liveTestTurnTimeout)
		}
	}
	if turn.result.IsError {
		t.Fatalf("live tier: %s: result is an error: %+v", h, turn.result)
	}
	return turn
}

// TestLiveUsage checks the token usage of a turn. Claude: a turn with a
// sub-agent counts at least the last usage event of each message, and the
// first turn after a resume in a new process does not count the earlier
// turns. The CLI shows the messages of a sub-agent only when it runs in the
// background, so a foreground sub-agent gives no usage event of its own.
// Codex: the test logs the token usage frame.
func TestLiveUsage(t *testing.T) {
	for _, h := range []agentwire.Harness{agentwire.Claude, agentwire.Codex} {
		t.Run(string(h), func(t *testing.T) {
			if !liveEnabled(t, h) {
				return
			}
			rt := liveRuntime(t)
			liveTestReady(t, rt, h)
			req := liveTestRequest(h, liveWorkDir(t))
			if req.Model == "" {
				req.Model = liveResumeModels[h]
			}
			s := liveTestStart(t, rt, req)

			if h == agentwire.Codex {
				turn := liveUsageRun(t, h, s, "Reply with OK only.")
				for _, raw := range turn.raw {
					t.Logf("live tier: codex token usage frame: %s", raw)
				}
				t.Logf("live tier: codex turn usage %+v", turn.result.Usage)
				return
			}

			turn := liveUsageRun(t, h, s, liveUsagePrompt)
			var sum agentwire.Usage
			sub := 0
			for _, u := range turn.last {
				sum.Input += u.Input
				sum.Output += u.Output
				if u.ParentToolUseID != "" {
					sub++
				}
			}
			got := turn.result.Usage
			if got.Input < sum.Input || got.Output < sum.Output {
				t.Errorf("live tier: claude: turn usage %+v is below the sum of the messages %+v", got, sum)
			}
			if len(turn.result.Models) == 0 {
				t.Errorf("live tier: claude: the result has no models")
			}
			id := cmp.Or(s.ID(), turn.result.SessionID)
			liveTestCloseSession(t, h, s, &liveTestObs{})

			req.SessionID = id
			ctx, cancel := context.WithTimeout(context.Background(), liveTestStartTimeout)
			r, err := rt.Resume(ctx, req)
			cancel()
			if err != nil {
				t.Fatalf("live tier: claude resume %q: %v", id, err)
			}
			t.Cleanup(func() { liveTestCloseSession(t, h, r, &liveTestObs{}) })
			resumed := liveUsageRun(t, h, r, "Reply with OK only.")
			if resumed.result.Usage.Output >= got.Output {
				t.Errorf("live tier: claude: the resumed turn %+v counts the earlier turn %+v", resumed.result.Usage, got)
			}
			t.Logf("live tier: claude: turn usage %+v, models %+v, %d sub-agent messages, resumed turn usage %+v",
				got, turn.result.Models, sub, resumed.result.Usage)
		})
	}
}
