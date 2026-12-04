package agentwire

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/trebi-ai/agent-wire/internal/proc"
	"github.com/trebi-ai/agent-wire/internal/wire"
)

// ModelInfo is one model a harness offers.
type ModelInfo struct {
	// ID is the value StartRequest.Model and SetModel take.
	ID string `json:"id"`
	// Name is the display name. Empty means use ID.
	Name string `json:"name,omitempty"`
	// Description is a short vendor note, such as the context size.
	Description string `json:"description,omitempty"`
	// Default marks the model the harness uses when Model is empty.
	Default bool `json:"default,omitempty"`
}

// ModelQuery scopes a model list to one install and one config home.
type ModelQuery struct {
	Binary     string            // empty searches PATH
	Home       string            // same meaning as StartRequest.Home
	Env        map[string]string // same meaning as StartRequest.Env
	WorkingDir string            // some vendors read project config
}

// ModelLister is the optional driver capability that lists models without a
// live session.
type ModelLister interface {
	Models(ctx context.Context, q ModelQuery) ([]ModelInfo, error)
}

// ModelSetter is the optional session capability that changes the model of a
// live session. It never interrupts the running turn.
type ModelSetter interface {
	SetModel(ctx context.Context, model string) error
}

// SessionModels is the optional session capability that returns the models
// the live session offered in its handshake (Claude initialize, ACP
// session/new). It returns nil when the handshake offered none.
type SessionModels interface {
	Models() []ModelInfo
}

// Steerer is the optional session capability that adds input to the running
// turn. It returns ErrNoActiveTurn when no turn runs; the caller then uses
// Prompt. It returns ErrUnsupported when the vendor refused the steer; the
// caller then queues the input. It never interrupts the turn.
type Steerer interface {
	Steer(ctx context.Context, p Prompt) error
}

// ErrNoActiveTurn reports a Steer with no running turn.
var ErrNoActiveTurn = wire.ErrNoActiveTurn

// ErrTurnActive reports a Prompt while a turn runs on a harness that cannot
// take a second prompt then. The caller waits for the result, or steers.
var ErrTurnActive = wire.ErrTurnActive

// Delivery tells how Send delivered a prompt.
type Delivery = wire.Delivery

const (
	// DeliverySteered means the prompt joined the running turn.
	DeliverySteered = wire.DeliverySteered
	// DeliveryPrompted means a new turn starts now, or the vendor queues it.
	DeliveryPrompted = wire.DeliveryPrompted
	// DeliveryHeld means the prompt starts a new turn when the running turn
	// ends.
	DeliveryHeld = wire.DeliveryHeld
)

// CodeHeldPromptDropped is the EventError code of held prompts that never
// reached the vendor, because the session ended first. Text holds them.
const CodeHeldPromptDropped = wire.CodeHeldPromptDropped

// CodeEventsDropped is the error code of the event that marks dropped content
// events. A session emits it when the consumer reads too slowly.
const CodeEventsDropped = wire.CodeEventsDropped

// Sender is the session capability behind Send.
type Sender interface {
	Send(ctx context.Context, p Prompt) (Delivery, error)
}

// Send delivers p in one call: it steers the running turn, else prompts,
// else holds p until the turn ends. A session with no Sender gets Prompt.
func Send(ctx context.Context, s Session, p Prompt) (Delivery, error) {
	if sd, ok := s.(Sender); ok {
		return sd.Send(ctx, p)
	}
	return DeliveryPrompted, s.Prompt(ctx, p)
}

// Model list timings.
const (
	defaultModelTTL = 10 * time.Minute
	// modelErrorTTL keeps a failed probe short, so a login fixes the list fast.
	modelErrorTTL = 30 * time.Second
	// modelProbeTimeout bounds a probe when the caller set no deadline.
	modelProbeTimeout = 20 * time.Second
	// modelReplyWait bounds a live-session model or steer request.
	modelReplyWait = 10 * time.Second
)

// modelKey names one cached model list.
type modelKey struct {
	harness Harness
	bin     string
	version string
	home    string
}

// modelEntry is one cached model list or probe failure.
type modelEntry struct {
	at     time.Time
	models []ModelInfo
	err    error
}

// fresh reports whether the entry still answers under ttl.
func (e modelEntry) fresh(ttl time.Duration) bool {
	if e.err != nil {
		ttl = min(ttl, modelErrorTTL)
	}
	return time.Since(e.at) < ttl
}

// Models lists the models of one harness. It answers from a cache; the first
// call can start a short-lived child. A harness with no lister returns
// ErrUnsupported.
func (rt *Runtime) Models(ctx context.Context, h Harness, q ModelQuery) ([]ModelInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	d, ok := rt.Driver(h)
	if !ok {
		return nil, fmt.Errorf("agentwire: no driver for harness %q", h)
	}
	lister, ok := d.(ModelLister)
	if !ok {
		return nil, fmt.Errorf("%w: %s lists no models", ErrUnsupported, h)
	}
	ttl := rt.opts.ModelCacheTTL
	if ttl == 0 {
		ttl = defaultModelTTL
	}
	probe := func() ([]ModelInfo, error) {
		probeCtx := ctx
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			probeCtx, cancel = context.WithTimeout(ctx, modelProbeTimeout)
			defer cancel()
		}
		return lister.Models(probeCtx, q)
	}
	if ttl < 0 {
		models, err := probe()
		return cloneModels(models), err
	}
	key := modelKey{harness: h, bin: q.Binary, home: q.Home}
	if key.bin == "" {
		key.bin, _ = exec.LookPath(binName(h))
	}
	if key.bin != "" {
		key.version = rt.Version(ctx, key.bin)
	}
	rt.modelMu.Lock()
	e, ok := rt.models[key]
	rt.modelMu.Unlock()
	if !ok || !e.fresh(ttl) {
		e, _ = rt.modelFlt.Do(key, func() (modelEntry, error) {
			rt.modelMu.Lock()
			cached, ok := rt.models[key]
			rt.modelMu.Unlock()
			if ok && cached.fresh(ttl) {
				return cached, nil
			}
			models, err := probe()
			e := modelEntry{at: time.Now(), models: models, err: err}
			rt.modelMu.Lock()
			rt.models[key] = e
			rt.modelMu.Unlock()
			return e, nil
		})
	}
	if e.err != nil {
		return nil, e.err
	}
	return cloneModels(e.models), nil
}

// InvalidateModels drops the cached lists of one harness, for example after
// a login or a config change.
func (rt *Runtime) InvalidateModels(h Harness) {
	rt.modelMu.Lock()
	for key := range rt.models {
		if key.harness == h {
			delete(rt.models, key)
		}
	}
	rt.modelMu.Unlock()
}

func cloneModels(models []ModelInfo) []ModelInfo {
	if models == nil {
		return nil
	}
	return append([]ModelInfo{}, models...)
}

// probeRequest is the start request a model probe prepares its child from.
func probeRequest(h Harness, q ModelQuery, dir string) StartRequest {
	return StartRequest{
		Harness: h, Binary: q.Binary, Home: q.Home, Env: q.Env, WorkingDir: dir,
		Permissions: PermissionPolicy{Mode: PermissionInherit},
	}
}

// probeDir is the working directory of a probe: the query's own, or a temp
// directory the returned func removes.
func probeDir(q ModelQuery) (string, func(), error) {
	if q.WorkingDir != "" {
		return q.WorkingDir, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "agentwire-models-")
	if err != nil {
		return "", nil, err
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// probeAdapter is the wire adapter of a model probe: one request exchange
// with a short-lived child, and no events.
type probeAdapter struct {
	run   func(ctx context.Context, w *wire.Writer) error
	parse func(line []byte)
}

func (a probeAdapter) Handshake(ctx context.Context, w *wire.Writer) ([]Event, error) {
	return nil, a.run(ctx, w)
}

func (probeAdapter) EncodePrompt(Prompt) ([]byte, error) { return nil, ErrUnsupported }

func (a probeAdapter) Parse(line []byte) []Event {
	a.parse(line)
	return nil
}

func (probeAdapter) EncodeDecision(string, Decision) ([]byte, error) { return nil, ErrUnsupported }

func (probeAdapter) Exit(int, error, string) []Event { return nil }

// runProbe starts one child, runs the adapter exchange, and kills the child.
// what names the probe in error texts, "models" or "limits".
func (rt *Runtime) runProbe(ctx context.Context, h Harness, what, bin string, args []string, dir string, env map[string]string, a probeAdapter) error {
	p, err := proc.Start(ctx, proc.Opts{
		Path: bin, Args: args, Dir: dir, Env: proc.ChildEnv(env),
		OnStderr: rt.stderrHook(h, nil),
	})
	if err != nil {
		return fmt.Errorf("%s %s: %w", h, what, err)
	}
	s, err := wire.Start(ctx, string(h), p, a, rt.wireConfig(StartRequest{}))
	if err != nil {
		if tail := proc.FirstLine(p.Stderr()); tail != "" {
			return fmt.Errorf("%s %s: %w (%s)", h, what, err, tail)
		}
		return fmt.Errorf("%s %s: %w", h, what, err)
	}
	_ = s.KillTree()
	return nil
}

// staticModels are the models of the harnesses whose CLI has no list
// command. Aliases come first: they follow the newest vendor model. Checked
// on 2026-10-01: Codex from its models cache (codex-cli 0.159.3), Copilot
// from its --model choices (1.0.27).
var staticModels = map[Harness][]ModelInfo{
	Claude: {
		{ID: "sonnet", Name: "Sonnet (latest)"},
		{ID: "opus", Name: "Opus (latest)"},
		{ID: "haiku", Name: "Haiku (latest)"},
	},
	Codex: {
		{ID: "gpt-5.6-sol"},
		{ID: "gpt-5.6-terra"},
		{ID: "gpt-5.6-luna"},
		{ID: "gpt-5.5"},
		{ID: "gpt-5.4"},
		{ID: "gpt-5.4-mini"},
	},
	Copilot: {
		{ID: "claude-sonnet-4.6"},
		{ID: "claude-sonnet-4.5"},
		{ID: "claude-haiku-4.5"},
		{ID: "claude-opus-4.6"},
		{ID: "claude-opus-4.6-fast"},
		{ID: "claude-opus-4.6-1m"},
		{ID: "claude-opus-4.5"},
		{ID: "claude-sonnet-4"},
		{ID: "gpt-5.4"},
		{ID: "gpt-5.4-mini"},
		{ID: "gpt-5.3-codex"},
		{ID: "gpt-5.2-codex"},
		{ID: "gpt-5.2"},
		{ID: "gpt-5.1"},
		{ID: "gpt-5-mini"},
		{ID: "gpt-4.1"},
	},
}

// StaticModels returns a fixed model list for a harness whose CLI cannot
// list models without a session, or nil. It needs no install and no login.
// Runtime.Models gives the live list.
func StaticModels(h Harness) []ModelInfo {
	return cloneModels(staticModels[h])
}

// effortLevels are the effort values that the vendor CLI takes, from low
// to high. ModelArgs passes them through; it also maps "max" to "xhigh" for
// Codex and Grok.
var effortLevels = map[Harness][]string{
	Claude:  {"low", "medium", "high", "xhigh", "max"},
	Codex:   {"none", "minimal", "low", "medium", "high", "xhigh"},
	Copilot: {"low", "medium", "high", "xhigh", "max"},
	Grok:    {"low", "medium", "high", "xhigh"},
	Pi:      {"off", "minimal", "low", "medium", "high", "xhigh", "max"},
	OMP:     {"off", "minimal", "low", "medium", "high", "xhigh", "max"},
}

// Efforts returns the effort levels of model on harness h, from low to
// high. The levels are the same for each model of a harness, except
// OpenCode: there the levels are the variants of each model, and Efforts
// returns nil (use the live model list). An empty, non-nil result means
// that the harness has no effort setting.
func Efforts(h Harness, model string) []string {
	switch h {
	case OpenCode, OpenCode2:
		return nil
	}
	return append([]string{}, effortLevels[h]...)
}

// DefaultEffort returns the effort that harness h uses when no effort is
// set, or "" when the vendor does not document one. A user config can
// change it.
func DefaultEffort(h Harness) string {
	if h == Codex {
		return "medium"
	}
	return ""
}
