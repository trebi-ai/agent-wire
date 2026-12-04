package agentwire

import (
	"context"
	"fmt"
	"time"

	"github.com/trebi-ai/agent-wire/internal/wire"
)

// limitsProbeTimeout bounds a limits probe without a live session.
const limitsProbeTimeout = 15 * time.Second

// ErrLimitsUnavailable reports that the harness can read plan limits, but
// this login gets no numbers on request, for example a saved key.
var ErrLimitsUnavailable = wire.ErrLimitsUnavailable

// SessionLimits is the optional session capability that reads the plan
// limits through the live session. It uses the same account and starts no
// second process. It returns ErrUnsupported, ErrLimitsUnavailable, or a
// transport error.
type SessionLimits interface {
	ReadLimits(ctx context.Context) (Limits, error)
}

// LimitsReader is the optional driver capability that reads the plan limits
// of the account without a live session.
type LimitsReader interface {
	ReadLimits(ctx context.Context, q ModelQuery) (Limits, error)
}

// Limits reads the plan limits of one harness account. It starts a
// short-lived child and never caches. Claude, Codex, grok and omp read
// limits. Other harnesses return ErrUnsupported. A login with no limit data returns
// ErrLimitsUnavailable.
func (rt *Runtime) Limits(ctx context.Context, h Harness, q ModelQuery) (Limits, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	d, ok := rt.Driver(h)
	if !ok {
		return Limits{}, fmt.Errorf("agentwire: no driver for harness %q", h)
	}
	reader, ok := d.(LimitsReader)
	if !ok {
		return Limits{}, fmt.Errorf("%w: %s reads no limits", ErrUnsupported, h)
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limitsProbeTimeout)
		defer cancel()
	}
	return reader.ReadLimits(ctx, q)
}
