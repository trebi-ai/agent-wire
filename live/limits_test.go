//go:build live

package live

import (
	"context"
	"errors"
	"testing"

	"github.com/trebi-ai/agent-wire"
)

// TestLiveLimits reads the plan limits of Claude through Runtime.Limits. A
// login with no limit data gives ErrLimitsUnavailable, which is not a
// failure.
func TestLiveLimits(t *testing.T) {
	h := agentwire.Claude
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
