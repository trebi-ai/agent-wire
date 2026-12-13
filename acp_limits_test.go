package agentwire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// This file tests the grok billing reader and the omp usage reader.

func alTestFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "acp", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return b
}

func TestGrokBillingLimits(t *testing.T) {
	got, err := grokBillingLimits(alTestFixture(t, "grok/billing.json"))
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 12, 7, 11, 12, 14, 727295000, time.UTC)
	if got.Plan != "X Premium+" || len(got.Windows) != 1 {
		t.Fatalf("limits = %+v", got)
	}
	w := got.Windows[0]
	if w.Key != WindowWeekly || w.Minutes != 10080 || w.UsedPercent != 76 || !w.ResetsAt.Equal(end) {
		t.Fatalf("window = %+v", w)
	}

	// An unknown period type takes its length from the period.
	got, err = grokBillingLimits(json.RawMessage(`{"config":{"creditUsagePercent":5,"currentPeriod":{"type":"X","start":"2026-12-01T00:00:00Z","end":"2026-12-01T05:00:00Z"}}}`))
	if err != nil || got.Windows[0].Key != WindowFiveHour {
		t.Fatalf("period length: %+v %v", got, err)
	}
	if _, err := grokBillingLimits(json.RawMessage(`{"config":{}}`)); !errors.Is(err, ErrLimitsUnavailable) {
		t.Fatalf("no percent: %v", err)
	}
}

func TestGrokSessionReadLimits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var billing map[string]any
	if err := json.Unmarshal(alTestFixture(t, "grok/billing.json"), &billing); err != nil {
		t.Fatal(err)
	}
	start := func(kind acpKind, answer func(*coaTestPeer, coaTestFrame)) *acpSession {
		handler := func(p *coaTestPeer, f coaTestFrame) {
			if f.method() == grokBillingMethod {
				answer(p, f)
				return
			}
			coaTestACPAgent(p, f)
		}
		_, ws, proto := coaTestStartACP(t, kind, StartRequest{}, handler)
		return &acpSession{Session: ws, p: proto}
	}

	s := start(acpGrok, func(p *coaTestPeer, f coaTestFrame) { p.reply(f.m["id"], billing) })
	got, err := s.ReadLimits(ctx)
	if err != nil || len(got.Windows) != 1 || got.Windows[0].UsedPercent != 76 {
		t.Fatalf("limits = %+v, %v", got, err)
	}
	s = start(acpGrok, func(p *coaTestPeer, f coaTestFrame) { p.replyErr(f.m["id"], -32601, "Method not found") })
	if _, err := s.ReadLimits(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("old grok: %v", err)
	}
	s = start(acpGrok, func(p *coaTestPeer, f coaTestFrame) { p.replyErr(f.m["id"], -32000, "not signed in") })
	if _, err := s.ReadLimits(ctx); !errors.Is(err, ErrLimitsUnavailable) {
		t.Fatalf("no login: %v", err)
	}
	s = start(acpOMP, func(p *coaTestPeer, f coaTestFrame) { t.Error("omp got a billing request") })
	if _, err := s.ReadLimits(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("omp session: %v", err)
	}
}

func TestOMPUsageLimits(t *testing.T) {
	raw := alTestFixture(t, "omp/usage.json")
	got, err := ompUsageLimits(raw, "opencode-go")
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]LimitWindow{}
	for _, w := range got.Windows {
		keys[w.Key] = w
	}
	if len(got.Windows) != 3 || keys[WindowFiveHour].Minutes != 300 || keys[WindowWeekly].UsedPercent != 15 ||
		keys[WindowMonthly].Minutes != 43200 || !keys[WindowWeekly].ResetsAt.Equal(time.UnixMilli(1796601600000)) {
		t.Fatalf("opencode-go = %+v", got.Windows)
	}

	// An OAuth provider has a suffix. The most used limit of one length wins.
	got, err = ompUsageLimits(raw, "xai")
	if err != nil || len(got.Windows) != 1 || got.Windows[0].Key != WindowWeekly || got.Windows[0].UsedPercent != 76 {
		t.Fatalf("xai = %+v, %v", got, err)
	}
	if _, err := ompUsageLimits(raw, "anthropic"); !errors.Is(err, ErrLimitsUnavailable) {
		t.Fatalf("no report: %v", err)
	}
}

func TestOMPDefaultProvider(t *testing.T) {
	if p, err := ompDefaultProvider(alTestFixture(t, "omp/model_roles.json")); err != nil || p != "opencode-go" {
		t.Fatalf("provider = %q, %v", p, err)
	}
	if _, err := ompDefaultProvider([]byte(`{"value":{"plan":"anthropic/x"}}`)); !errors.Is(err, ErrLimitsUnavailable) {
		t.Fatalf("no default: %v", err)
	}
}

// alTestOMPScript writes an omp stub that answers the model roles and the
// usage report from the fixtures.
func alTestOMPScript(t *testing.T) string {
	t.Helper()
	rtTestSkipWithoutShell(t)
	roles, err := filepath.Abs(filepath.Join("testdata", "acp", "omp", "model_roles.json"))
	if err != nil {
		t.Fatal(err)
	}
	usage, err := filepath.Abs(filepath.Join("testdata", "acp", "omp", "usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "omp")
	script := fmt.Sprintf(`#!/bin/sh
case "$1 $2 $3" in
"config get modelRoles") cat %q;;
"usage --json ") cat %q;;
"--version  ") echo omp/18.12.6;;
*) echo "unexpected: $*" >&2; exit 2;;
esac
`, roles, usage)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestOMPReadLimits runs the reader against a scripted omp.
func TestOMPReadLimits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bin := alTestOMPScript(t)
	got, err := New(Options{}).Limits(ctx, OMP, ModelQuery{Binary: bin})
	if err != nil || len(got.Windows) != 3 {
		t.Fatalf("limits = %+v, %v", got, err)
	}
	if _, err := New(Options{}).Limits(ctx, Cursor, ModelQuery{Binary: bin}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("cursor: %v", err)
	}
	if f := featuresFor(Grok); !f.Limits || !f.SessionLimits {
		t.Fatalf("grok features = %+v", f)
	}
	if f := featuresFor(OMP); !f.Limits || f.SessionLimits {
		t.Fatalf("omp features = %+v", f)
	}
}
