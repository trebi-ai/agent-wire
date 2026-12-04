package agentwire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strings"
	"time"

	"github.com/trebi-ai/agent-wire/internal/jsonrpc"
	"github.com/trebi-ai/agent-wire/internal/proc"
	"github.com/trebi-ai/agent-wire/internal/wire"
)

// grokBillingMethod is the grok extension request that returns the credit
// use of the plan. grok answers it after initialize, with no session.
const grokBillingMethod = "_x.ai/billing"

// ReadLimits implements LimitsReader. grok reads its billing extension and
// omp reads `omp usage`. The other ACP agents return ErrUnsupported.
func (d acpDriver) ReadLimits(ctx context.Context, q ModelQuery) (Limits, error) {
	switch d.kind {
	case acpGrok:
		return d.grokLimits(ctx, q)
	case acpOMP:
		return d.ompLimits(ctx, q)
	}
	return Limits{}, fmt.Errorf("%w: %s reads no limits", ErrUnsupported, d.kind)
}

// ReadLimits implements SessionLimits for grok. It sends the billing
// request on the live connection.
func (s *acpSession) ReadLimits(ctx context.Context) (Limits, error) {
	if s.p.kind != acpGrok {
		return Limits{}, fmt.Errorf("%w: %s reads no limits in a session", ErrUnsupported, s.p.kind)
	}
	return grokReadLimits(ctx, s.p.client)
}

func (d acpDriver) grokLimits(ctx context.Context, q ModelQuery) (Limits, error) {
	dir, done, err := probeDir(q)
	if err != nil {
		return Limits{}, err
	}
	defer done()
	req := probeRequest(Grok, q, dir)
	l, err := d.rt.prepare(ctx, &req, false)
	if err != nil {
		return Limits{}, err
	}
	defer l.cleanup()
	args, err := d.acpArgs(ctx, l, req, false)
	if err != nil {
		return Limits{}, err
	}
	proto := newACPProtocol(d.rt, d.kind, req, l, false, false)
	var out Limits
	a := probeAdapter{
		run: func(ctx context.Context, w *wire.Writer) error {
			proto.SetWriter(w)
			if _, err := proto.initialize(ctx); err != nil {
				return err
			}
			read, err := grokReadLimits(ctx, proto.client)
			out = read
			return err
		},
		parse: func(line []byte) { proto.client.Handle(line) },
	}
	if err := d.rt.runProbe(ctx, Grok, "limits", l.bin, args, dir, l.env, a); err != nil {
		return Limits{}, err
	}
	return out, nil
}

// grokReadLimits sends the billing request. An older grok without the
// method is ErrUnsupported; another JSON-RPC error is ErrLimitsUnavailable.
func grokReadLimits(ctx context.Context, client *jsonrpc.Client) (Limits, error) {
	raw, err := client.Call(ctx, grokBillingMethod, map[string]any{}, limitsProbeTimeout)
	var rpcErr *jsonrpc.Error
	if errors.As(err, &rpcErr) {
		if rpcErr.Code == -32601 {
			return Limits{}, fmt.Errorf("%w: grok has no billing request", ErrUnsupported)
		}
		return Limits{}, fmt.Errorf("%w: %s", ErrLimitsUnavailable, rpcErr.Message)
	}
	if err != nil {
		return Limits{}, err
	}
	return grokBillingLimits(raw)
}

// grokPeriodMinutes maps the usage period types that grok names.
var grokPeriodMinutes = map[string]int{
	"USAGE_PERIOD_TYPE_DAILY":   1440,
	"USAGE_PERIOD_TYPE_WEEKLY":  10080,
	"USAGE_PERIOD_TYPE_MONTHLY": 43200,
}

// grokBillingLimits reads one credit window from the billing reply. A reply
// with no credit percent (for example an API key) is ErrLimitsUnavailable.
func grokBillingLimits(raw json.RawMessage) (Limits, error) {
	var b struct {
		Config struct {
			CreditUsagePercent *float64 `json:"creditUsagePercent"`
			CurrentPeriod      struct {
				Type  string `json:"type"`
				Start string `json:"start"`
				End   string `json:"end"`
			} `json:"currentPeriod"`
		} `json:"config"`
		Tier string `json:"subscription_tier"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return Limits{}, fmt.Errorf("grok billing: %w", err)
	}
	if b.Config.CreditUsagePercent == nil {
		return Limits{}, fmt.Errorf("%w: grok gives no credit use for this login", ErrLimitsUnavailable)
	}
	p := b.Config.CurrentPeriod
	start, _ := time.Parse(time.RFC3339Nano, p.Start)
	end, _ := time.Parse(time.RFC3339Nano, p.End)
	minutes := grokPeriodMinutes[p.Type]
	if minutes == 0 && !start.IsZero() && end.After(start) {
		minutes = int(math.Round(end.Sub(start).Minutes()))
	}
	return Limits{Plan: b.Tier, Windows: []LimitWindow{{
		Key: WindowKey(minutes), Minutes: minutes, UsedPercent: *b.Config.CreditUsagePercent, ResetsAt: end,
	}}}, nil
}

// ompLimits reads `omp usage --json` for the provider of the default model
// role of omp. A job can pick another model; the default one is the account
// that most runs use.
func (d acpDriver) ompLimits(ctx context.Context, q ModelQuery) (Limits, error) {
	dir, done, err := probeDir(q)
	if err != nil {
		return Limits{}, err
	}
	defer done()
	req := probeRequest(OMP, q, dir)
	l, err := d.rt.prepare(ctx, &req, false)
	if err != nil {
		return Limits{}, err
	}
	defer l.cleanup()
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, l.bin, args...)
		cmd.Dir, cmd.Env = dir, proc.ChildEnv(l.env)
		out, err := cmd.Output()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				if line := proc.FirstLine(string(exit.Stderr)); line != "" {
					return nil, fmt.Errorf("omp %s: %w (%s)", args[0], err, line)
				}
			}
			return nil, fmt.Errorf("omp %s: %w", args[0], err)
		}
		return out, nil
	}
	roles, err := run("config", "get", "modelRoles", "--json")
	if err != nil {
		return Limits{}, err
	}
	provider, err := ompDefaultProvider(roles)
	if err != nil {
		return Limits{}, err
	}
	usage, err := run("usage", "--json")
	if err != nil {
		return Limits{}, err
	}
	return ompUsageLimits(usage, provider)
}

// ompDefaultProvider reads the provider of the default model role, for
// example "opencode-go" from "opencode-go/deepseek-v4.1-flash:max".
func ompDefaultProvider(raw []byte) (string, error) {
	var roles struct {
		Value map[string]string `json:"value"`
	}
	if err := json.Unmarshal(raw, &roles); err != nil {
		return "", fmt.Errorf("omp model roles: %w", err)
	}
	provider, _, ok := strings.Cut(roles.Value["default"], "/")
	if !ok || provider == "" {
		return "", fmt.Errorf("%w: omp has no default model", ErrLimitsUnavailable)
	}
	return provider, nil
}

// ompWindowMinutes gives the length of a window that omp sends with no
// durationMs.
var ompWindowMinutes = map[string]int{"5h": 300, "1d": 1440, "1w": 10080, "7d": 10080, "1mo": 43200, "monthly": 43200}

// ompUsageLimits keeps the reports of provider. omp names an OAuth account
// with a suffix ("xai-oauth" for "xai"). Each window length gives one
// window: the most used limit of that length.
func ompUsageLimits(raw []byte, provider string) (Limits, error) {
	var u struct {
		Reports []struct {
			Provider string `json:"provider"`
			Limits   []struct {
				Window struct {
					ID         string `json:"id"`
					DurationMs int64  `json:"durationMs"`
					ResetsAt   int64  `json:"resetsAt"`
				} `json:"window"`
				Amount struct {
					UsedFraction *float64 `json:"usedFraction"`
				} `json:"amount"`
			} `json:"limits"`
		} `json:"reports"`
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		return Limits{}, fmt.Errorf("omp usage: %w", err)
	}
	var out Limits
	at := map[int]int{}
	for _, r := range u.Reports {
		if r.Provider != provider && !strings.HasPrefix(r.Provider, provider+"-") {
			continue
		}
		for _, lim := range r.Limits {
			minutes := int(lim.Window.DurationMs / int64(time.Minute/time.Millisecond))
			if minutes <= 0 {
				minutes = ompWindowMinutes[lim.Window.ID]
			}
			if lim.Amount.UsedFraction == nil || minutes <= 0 {
				continue
			}
			w := LimitWindow{Key: WindowKey(minutes), Minutes: minutes, UsedPercent: *lim.Amount.UsedFraction * 100}
			if lim.Window.ResetsAt > 0 {
				w.ResetsAt = time.UnixMilli(lim.Window.ResetsAt).UTC()
			}
			i, seen := at[minutes]
			switch {
			case !seen:
				at[minutes] = len(out.Windows)
				out.Windows = append(out.Windows, w)
			case w.UsedPercent > out.Windows[i].UsedPercent:
				out.Windows[i] = w
			}
		}
	}
	if len(out.Windows) == 0 {
		return Limits{}, fmt.Errorf("%w: omp gives no limits for %s", ErrLimitsUnavailable, provider)
	}
	return out, nil
}
