//go:build live

package live

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/trebi-ai/agent-wire"
)

// TestLiveLimits reads the plan limits of each reader through
// Runtime.Limits. A login with no limit data gives ErrLimitsUnavailable,
// which is not a failure.
func TestLiveLimits(t *testing.T) {
	for _, h := range []agentwire.Harness{agentwire.Claude, agentwire.Grok, agentwire.OMP} {
		t.Run(string(h), func(t *testing.T) { liveLimits(t, h) })
	}
}

func liveLimits(t *testing.T, h agentwire.Harness) {
	if !liveEnabled(t, h) {
		return
	}
	rt := liveRuntime(t)
	d := liveTestReady(t, rt, h)
	if !d.Features.Limits {
		t.Fatalf("live tier: %s: Features.Limits is false", h)
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveTestDetectTimeout)
	defer cancel()
	l, err := rt.Limits(ctx, h, agentwire.ModelQuery{WorkingDir: liveWorkDir(t)})
	if errors.Is(err, agentwire.ErrLimitsUnavailable) {
		t.Skipf("live tier: %s login has no limit data: %v", h, err)
	}
	if err != nil {
		t.Fatalf("live tier: %s limits: %v", h, err)
	}
	if len(l.Windows) == 0 {
		t.Fatalf("live tier: %s limits: no windows: %+v", h, l)
	}
	for _, w := range l.Windows {
		if w.UsedPercent < 0 || w.UsedPercent > 100 {
			t.Fatalf("live tier: %s limits: bad window %+v", h, w)
		}
	}
	t.Logf("live tier: %s plan %q, windows %+v", h, l.Plan, l.Windows)
}

// TestLiveAccount reads the account of each harness login two times. Both
// reads give the same ID. The ID is a hash, so it has no "@".
func TestLiveAccount(t *testing.T) {
	for _, h := range []agentwire.Harness{agentwire.Claude, agentwire.Codex, agentwire.Grok} {
		t.Run(string(h), func(t *testing.T) { liveAccount(t, h) })
	}
}

func liveAccount(t *testing.T, h agentwire.Harness) {
	if !liveEnabled(t, h) {
		return
	}
	rt := liveRuntime(t)
	d := liveTestReady(t, rt, h)
	if !d.Features.Account {
		t.Fatalf("live tier: %s: Features.Account is false", h)
	}
	read := func() agentwire.Account {
		ctx, cancel := context.WithTimeout(context.Background(), liveTestDetectTimeout)
		defer cancel()
		a, err := rt.Account(ctx, h, agentwire.ModelQuery{WorkingDir: liveWorkDir(t)})
		if err != nil {
			t.Fatalf("live tier: %s account: %v", h, err)
		}
		return a
	}
	first, second := read(), read()
	if first.ID == "" || first.ID != second.ID || strings.Contains(first.ID, "@") {
		t.Fatalf("live tier: %s account ids %q and %q", h, first.ID, second.ID)
	}
	if first.Login == agentwire.LoginUnknown {
		t.Fatalf("live tier: %s account login is unknown", h)
	}
	t.Logf("live tier: %s account %s, login %s, plan %q, limits %v", h, first.ID, first.Login, first.Plan, first.Limits != nil)
}
