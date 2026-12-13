package agentwire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/trebi-ai/agent-wire/internal/wire"
)

// This file tests the plan limit readers: the Claude get_usage reply and the
// bare allowed frame, the Codex error mapping, and the fake driver.

// lmTestFixture reads one file under testdata/claude.
func lmTestFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "claude", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return b
}

// lmTestUsage returns the inner reply of a get_usage fixture.
func lmTestUsage(t *testing.T, name string) map[string]any {
	t.Helper()
	var frame struct {
		Response struct {
			Response map[string]any `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(lmTestFixture(t, name), &frame); err != nil {
		t.Fatalf("decode fixture %s: %v", name, err)
	}
	return frame.Response.Response
}

// TestClaudeBareAllowedBelow maps a bare allowed frame to two upper bounds.
func TestClaudeBareAllowedBelow(t *testing.T) {
	proto := cpTestClaudeProto(t, PermissionPolicy{})
	evs := cpTestClaudeParseFile(t, proto, "testdata/claude/rate_limit_allowed_bare.ndjson")
	ev := cpTestFirstEvent(evs, EventLimits)
	if ev == nil || ev.Limits == nil || ev.Limits.Rejected {
		t.Fatalf("limits event: %+v", evs)
	}
	cpTestLimitWindows(t, ev.Limits.Windows, []LimitWindow{
		{Key: WindowFiveHour, Minutes: 300, Below: 90},
		{Key: WindowWeekly, Minutes: 10080, Below: 75},
	})
	for _, e := range evs {
		if e.Type == EventStatus && e.Text == "rate_limit:allowed" {
			t.Fatalf("bare allowed frame gave a status event: %+v", e)
		}
	}
}

func TestClaudeUsageLimits(t *testing.T) {
	reset := time.Date(2026, 12, 4, 15, 49, 59, 785700000, time.UTC)
	cases := []struct {
		name    string
		res     func(t *testing.T) map[string]any
		want    Limits
		wantErr error
	}{
		{
			name: "subscription fixture",
			res:  func(t *testing.T) map[string]any { return lmTestUsage(t, "get_usage_subscription.json") },
			want: Limits{Plan: "pro", Windows: []LimitWindow{
				{Key: WindowFiveHour, Minutes: 300, UsedPercent: 0, ResetsAt: reset},
				{Key: WindowWeekly, Minutes: 10080, UsedPercent: 98.6, ResetsAt: time.Date(2026, 12, 6, 5, 59, 59, 785723000, time.UTC)},
			}},
		},
		{
			name:    "saved key fixture",
			res:     func(t *testing.T) map[string]any { return lmTestUsage(t, "get_usage_key.json") },
			wantErr: ErrLimitsUnavailable,
		},
		{
			name: "scope, custom key, order and bad time",
			res: func(*testing.T) map[string]any {
				return map[string]any{
					"subscription_type":     "max",
					"rate_limits_available": true,
					"rate_limits": map[string]any{
						"zeta":           map[string]any{"utilization": 7.0, "resets_at": "2026-12-04T15:49:59.785700+00:00"},
						"seven_day_opus": map[string]any{"utilization": 30.0, "resets_at": "not a time"},
						"seven_day":      map[string]any{"utilization": 40.0},
						"five_hour":      map[string]any{"utilization": 12.0, "utilization_precise": 12.5},
						"extra_usage":    map[string]any{"utilization": 55.0},
						"pace":           nil,
						"indicator":      "text",
						"no_number":      map[string]any{"utilization": nil},
					},
				}
			},
			want: Limits{Plan: "max", Windows: []LimitWindow{
				{Key: WindowFiveHour, Minutes: 300, UsedPercent: 12.5},
				{Key: WindowWeekly, Minutes: 10080, UsedPercent: 40},
				{Key: WindowWeekly, Scope: "opus", Minutes: 10080, UsedPercent: 30},
				{Key: WindowCustom, Scope: "zeta", UsedPercent: 7, ResetsAt: reset},
			}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := claudeUsageLimits(tc.res(t))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if got.Plan != tc.want.Plan || got.Rejected {
				t.Fatalf("limits = %+v, want %+v", got, tc.want)
			}
			cpTestLimitWindows(t, got.Windows, tc.want.Windows)
			for i, w := range got.Windows {
				if !w.ResetsAt.Equal(tc.want.Windows[i].ResetsAt) {
					t.Fatalf("window %d resets at %v, want %v", i, w.ResetsAt, tc.want.Windows[i].ResetsAt)
				}
			}
		})
	}
}

// lmTestClaudeScript writes a claude stub that answers --version, initialize
// and get_usage. The usage mode is a fixture name or "error:<text>". It logs
// each get_usage request to the returned file.
func lmTestClaudeScript(t *testing.T, usage string) (bin, reqLog string) {
	t.Helper()
	rtTestSkipWithoutShell(t)
	dir := t.TempDir()
	reqLog = filepath.Join(dir, "requests.log")
	var reply string
	if text, ok := strings.CutPrefix(usage, "error:"); ok {
		reply = fmt.Sprintf(`printf '{"type":"control_response","response":{"subtype":"error","request_id":"%%s","error":"%s"}}\n' "$id"`, text)
	} else {
		abs, err := filepath.Abs(filepath.Join("testdata", "claude", usage))
		if err != nil {
			t.Fatal(err)
		}
		reply = fmt.Sprintf(`sed "s/USAGE/$id/" %q | tr -d '\n'; echo`, abs)
	}
	initFixture, err := filepath.Abs(filepath.Join("testdata", "claude", "initialize_capabilities.json"))
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
case "$1" in
--version) echo 2.1.336; exit 0;;
--help) exit 0;;
esac
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed 's/.*"request_id":"\([^"]*\)".*/\1/')
  case "$line" in
  *'"initialize"'*) sed "s/INIT/$id/" %q | tr -d '\n'; echo;;
  *'"get_usage"'*) printf '%%s\n' "$line" >> %q; %s;;
  esac
done
`, initFixture, reqLog, reply)
	bin = filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, reqLog
}

func TestClaudeReadLimits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rt := New(Options{})

	t.Run("subscription", func(t *testing.T) {
		bin, reqLog := lmTestClaudeScript(t, "get_usage_subscription.json")
		got, err := rt.Limits(ctx, Claude, ModelQuery{Binary: bin})
		if err != nil {
			t.Fatalf("limits: %v", err)
		}
		if got.Plan != "pro" || len(got.Windows) != 2 || got.Windows[1].UsedPercent != 98.6 {
			t.Fatalf("limits = %+v", got)
		}
		req, err := os.ReadFile(reqLog)
		if err != nil {
			t.Fatal(err)
		}
		var frame struct {
			Request map[string]any `json:"request"`
		}
		if err := json.Unmarshal(req, &frame); err != nil {
			t.Fatalf("request %q: %v", req, err)
		}
		if frame.Request["subtype"] != "get_usage" || frame.Request["skip_behaviors"] != true {
			t.Fatalf("request = %v", frame.Request)
		}
		if _, ok := frame.Request["detached"]; ok {
			t.Fatalf("probe request is detached: %v", frame.Request)
		}
	})
	t.Run("saved key", func(t *testing.T) {
		bin, _ := lmTestClaudeScript(t, "get_usage_key.json")
		if _, err := rt.Limits(ctx, Claude, ModelQuery{Binary: bin}); !errors.Is(err, ErrLimitsUnavailable) {
			t.Fatalf("limits error = %v, want ErrLimitsUnavailable", err)
		}
	})
	t.Run("unknown subtype", func(t *testing.T) {
		bin, _ := lmTestClaudeScript(t, "error:Unsupported control request subtype: get_usage")
		if _, err := rt.Limits(ctx, Claude, ModelQuery{Binary: bin}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("limits error = %v, want ErrUnsupported", err)
		}
	})
	t.Run("other control error", func(t *testing.T) {
		bin, _ := lmTestClaudeScript(t, "error:backend down")
		_, err := rt.Limits(ctx, Claude, ModelQuery{Binary: bin})
		if err == nil || errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "claude limits: claude: backend down") {
			t.Fatalf("limits error = %v", err)
		}
	})
}

// lmTestClaudeLimitsPeer answers initialize with the given reply and get_usage
// with the key fixture. It records the get_usage request.
func lmTestClaudeLimitsPeer(t *testing.T, initFile string, seen chan<- map[string]any) func(*coaTestPeer, coaTestFrame) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, lmTestFixture(t, initFile)); err != nil {
		t.Fatal(err)
	}
	initReply := buf.String()
	return func(p *coaTestPeer, f coaTestFrame) {
		if f.m["type"] != "control_request" {
			return
		}
		id, _ := f.m["request_id"].(string)
		req, _ := f.m["request"].(map[string]any)
		switch req["subtype"] {
		case "initialize":
			p.push([]byte(strings.Replace(initReply, "INIT", id, 1)))
		case "get_usage":
			seen <- req
			p.push(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "success", "request_id": id, "response": map[string]any{
					"subscription_type": "pro", "rate_limits_available": true,
					"rate_limits": map[string]any{"five_hour": map[string]any{"utilization": 3.0, "utilization_precise": 3.2}},
				},
			}})
		}
	}
}

func TestClaudeSessionReadLimits(t *testing.T) {
	cases := []struct {
		name     string
		initFile string
		wantErr  error
	}{
		{name: "with capability", initFile: "initialize_capabilities.json"},
		{name: "without capability", initFile: "../models/claude_initialize.json", wantErr: ErrUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seen := make(chan map[string]any, 1)
			peer := coaTestNewPeer(t, lmTestClaudeLimitsPeer(t, tc.initFile, seen))
			proto := newClaudeProtocol(coaTestRuntime(), PermissionPolicy{})
			ws := wire.NewMemorySession("claude", proto, peer.inW, peer.out, context.Background(), wire.Config{})
			var s SessionLimits = &claudeSession{Session: ws, p: proto}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got, err := s.ReadLimits(ctx)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				select {
				case req := <-seen:
					t.Fatalf("get_usage sent without the capability: %v", req)
				default:
				}
				return
			}
			req := <-seen
			if req["subtype"] != "get_usage" || req["skip_behaviors"] != true || req["detached"] != true {
				t.Fatalf("request = %v", req)
			}
			if got.Plan != "pro" || len(got.Windows) != 1 || got.Windows[0].UsedPercent != 3.2 {
				t.Fatalf("limits = %+v", got)
			}
		})
	}
}

// lmTestCodexScript writes a codex stub that answers initialize,
// account/read and account/rateLimits/read. account and limits name a
// fixture under testdata/codex, or "error" for a JSON-RPC error.
func lmTestCodexScript(t *testing.T, account, limits string) string {
	t.Helper()
	rtTestSkipWithoutShell(t)
	reply := func(name string) string {
		if name == "error" {
			return `printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32600,"message":"chatgpt login required"}}\n' "$id"`
		}
		abs, err := filepath.Abs(filepath.Join("testdata", "codex", name))
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`printf '{"jsonrpc":"2.0","id":%%s,"result":%%s}\n' "$id" "$(tr -d '\n' < %q)"`, abs)
	}
	script := fmt.Sprintf(`#!/bin/sh
case "$1" in
--version) echo 'codex-cli 0.159.3'; exit 0;;
esac
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed 's/.*"id":\([^,}]*\).*/\1/')
  case "$line" in
  *'"initialize"'*) printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id";;
  *'"account/read"'*) %s;;
  *'"account/rateLimits/read"'*) %s;;
  esac
done
`, reply(account), reply(limits))
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestCodexReadLimitsUnavailable(t *testing.T) {
	t.Run("driver", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := New(Options{}).Limits(ctx, Codex, ModelQuery{Binary: lmTestCodexScript(t, "error", "error")})
		if !errors.Is(err, ErrLimitsUnavailable) || !strings.Contains(err.Error(), "chatgpt login required") {
			t.Fatalf("limits error = %v", err)
		}
	})
	t.Run("session", func(t *testing.T) {
		_, ws, proto := coaTestStartCodex(t, StartRequest{}, func(p *coaTestPeer, m coaTestFrame) {
			if m.method() == "account/rateLimits/read" {
				p.replyErr(m.m["id"], -32600, "chatgpt login required")
				return
			}
			coaTestCodexHandshake(p, m)
		})
		coaTestWatch(t, ws.Events()).next(EventInit)
		var s SessionLimits = &codexSession{Session: ws, p: proto}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := s.ReadLimits(ctx); !errors.Is(err, ErrLimitsUnavailable) {
			t.Fatalf("session limits error = %v", err)
		}
	})
}

func TestCodexReadLimitsSession(t *testing.T) {
	_, ws, proto := coaTestStartCodex(t, StartRequest{}, func(p *coaTestPeer, m coaTestFrame) {
		if m.method() == "account/rateLimits/read" {
			p.reply(m.m["id"], coaTestCodexLimits())
			return
		}
		coaTestCodexHandshake(p, m)
	})
	coaTestWatch(t, ws.Events()).next(EventInit)
	s := &codexSession{Session: ws, p: proto}
	got, err := s.ReadLimits(context.Background())
	if err != nil || got.Plan != "plus" || len(got.Windows) != 2 {
		t.Fatalf("session limits = %+v, %v", got, err)
	}
}

// TestRunProbeWhat names the probe in the error text.
func TestRunProbeWhat(t *testing.T) {
	a := probeAdapter{run: func(context.Context, *wire.Writer) error { return nil }, parse: func([]byte) {}}
	err := New(Options{}).runProbe(context.Background(), Claude, "limits", filepath.Join(t.TempDir(), "missing"), nil, t.TempDir(), nil, a)
	if err == nil || !strings.HasPrefix(err.Error(), "claude limits: ") || strings.Contains(err.Error(), "models") {
		t.Fatalf("probe error = %v", err)
	}
}

func TestFakeLimits(t *testing.T) {
	rtTestSkipWithoutShell(t)
	field := Limits{Plan: "field", Windows: []LimitWindow{{Key: WindowWeekly, Minutes: 10080, UsedPercent: 5}}}
	cases := []struct {
		name    string
		field   *Limits
		env     string
		want    string
		wantErr error
	}{
		{name: "field wins", field: &field, env: "unavailable", want: "field"},
		{name: "env json", env: `{"Plan":"env","Windows":[{"Key":"weekly","Minutes":10080,"UsedPercent":9}]}`, want: "env"},
		{name: "unavailable", env: "unavailable", wantErr: ErrLimitsUnavailable},
		{name: "no value", wantErr: ErrUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(FakeLimitsEnv, tc.env)
			rt := New(Options{})
			rt.SetDriver(Fake, FakeDriver{Limits: tc.field})
			got, err := rt.Limits(context.Background(), Fake, ModelQuery{})
			if !errors.Is(err, tc.wantErr) || got.Plan != tc.want {
				t.Fatalf("driver limits = %+v, %v", got, err)
			}
			sess, err := rt.Start(context.Background(), StartRequest{Harness: Fake, WorkingDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = sess.Close(context.Background()) })
			sl, ok := sess.(SessionLimits)
			if !ok {
				t.Fatalf("fake session %T is not a SessionLimits", sess)
			}
			got, err = sl.ReadLimits(context.Background())
			if !errors.Is(err, tc.wantErr) || got.Plan != tc.want {
				t.Fatalf("session limits = %+v, %v", got, err)
			}
		})
	}
}
