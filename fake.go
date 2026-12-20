package agentwire

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/trebi-ai/agent-wire/internal/proc"
	"github.com/trebi-ai/agent-wire/internal/wire"
)

// FakeScriptEnv overrides the fake driver script from the environment.
const FakeScriptEnv = "AGENTWIRE_FAKE_SCRIPT"

// FakeModelsEnv holds the fake model list as a JSON array of ModelInfo, used
// when FakeDriver.ModelList is empty.
const FakeModelsEnv = "AGENTWIRE_FAKE_MODELS"

// FakeLimitsEnv holds the fake plan limits as a JSON Limits object, or the
// word "unavailable". It is used when FakeDriver.Limits is nil.
const FakeLimitsEnv = "AGENTWIRE_FAKE_LIMITS"

// FakeAccountEnv holds the fake account as a JSON Account object, or the
// word "unavailable". It is used when FakeDriver.Account is nil.
const FakeAccountEnv = "AGENTWIRE_FAKE_ACCOUNT"

// FakeAccountID is the account ID that the fake driver gives when the legacy
// limits or the word "unavailable" set its account.
const FakeAccountID = "fake-6201c5acdccf18f5ed4a"

// DefaultFakeScript emits a tiny assistant turn and a success result.
//
// The session writes one NDJSON line to the script's stdin per call:
// {"type":"user","text":…} for Prompt, {"type":"steer","text":…} for Steer
// while a turn runs, and {"type":"set_model","model":…} for SetModel. An
// assistant or thought line with "delta":true is a stream delta. This
// script echoes a steer line that arrives during its turn:
//
//	read -r line
//	echo '{"type":"assistant","text":"working"}'
//	if read -r next; then echo '{"type":"user","text":"got: '"$next"'"}'; fi
//	echo '{"type":"result","subtype":"success"}'
const DefaultFakeScript = `read -r line || true; echo '{"type":"assistant","text":"working"}'; echo '{"type":"result","subtype":"success","text":"done"}'`

// FakeDriver is the scripted driver for tests: it spawns a shell that emits the
// same NDJSON vocabulary the vendors do, so a consumer's event pump is
// exercised without a vendor binary.
//
// It implements Driver on its own, so a consumer injects it with
// Runtime.SetDriver.
type FakeDriver struct {
	// Script is a shell program. Empty uses FakeScriptEnv, then
	// DefaultFakeScript.
	Script string
	// Dir overrides the working directory.
	Dir string
	// ModelList is the list Runtime.Models returns. Empty reads
	// FakeModelsEnv.
	ModelList []ModelInfo
	// Limits is the result of ReadLimits. Nil reads FakeLimitsEnv.
	Limits *Limits
	// Account is the result of ReadAccount. Nil reads FakeAccountEnv, then
	// the legacy Limits and FakeLimitsEnv.
	Account *Account
	// NoSteer makes every steer fail with ErrUnsupported, so Send holds a
	// prompt during a turn and sends it after the result.
	NoSteer bool
}

// Name implements Driver.
func (FakeDriver) Name() string { return string(Fake) }

// Start implements Driver.
func (f FakeDriver) Start(ctx context.Context, req StartRequest) (Session, error) {
	return f.start(ctx, req)
}

// Resume implements Driver.
func (f FakeDriver) Resume(ctx context.Context, req StartRequest) (Session, error) {
	return f.start(ctx, req)
}

// Models implements ModelLister: ModelList, else the list in FakeModelsEnv.
func (f FakeDriver) Models(context.Context, ModelQuery) ([]ModelInfo, error) {
	if len(f.ModelList) > 0 {
		return cloneModels(f.ModelList), nil
	}
	raw := os.Getenv(FakeModelsEnv)
	if raw == "" {
		return nil, nil
	}
	var models []ModelInfo
	if err := json.Unmarshal([]byte(raw), &models); err != nil {
		return nil, fmt.Errorf("fake: %s: %w", FakeModelsEnv, err)
	}
	return models, nil
}

// ReadLimits implements LimitsReader: Limits, else FakeLimitsEnv. The word
// "unavailable" gives ErrLimitsUnavailable. No value gives ErrUnsupported.
func (f FakeDriver) ReadLimits(context.Context, ModelQuery) (Limits, error) {
	return fakeLimits(f.Limits)
}

func fakeLimits(l *Limits) (Limits, error) {
	if l != nil {
		return *l, nil
	}
	raw := os.Getenv(FakeLimitsEnv)
	switch raw {
	case "":
		return Limits{}, fmt.Errorf("%w: fake reads no limits", ErrUnsupported)
	case "unavailable":
		return Limits{}, ErrLimitsUnavailable
	}
	var out Limits
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return Limits{}, fmt.Errorf("fake: %s: %w", FakeLimitsEnv, err)
	}
	return out, nil
}

// ReadAccount implements AccountReader. It reads, in this order: Account,
// FakeAccountEnv in q.Env and then in the process env, and the legacy Limits
// and FakeLimitsEnv. The word "unavailable" gives an account with nil Limits.
// No value gives ErrUnsupported.
func (f FakeDriver) ReadAccount(_ context.Context, q ModelQuery) (Account, error) {
	return fakeAccount{account: f.Account, limits: f.Limits, env: fakeEnv(q.Env)}.read()
}

// fakeAccount holds the account sources of the fake driver or of one fake
// session.
type fakeAccount struct {
	account *Account
	limits  *Limits
	// env holds only the fake account keys of a request env.
	env map[string]string
}

// fakeEnv keeps the fake account keys of env.
func fakeEnv(env map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range []string{FakeAccountEnv, FakeLimitsEnv} {
		if v := env[k]; v != "" {
			out[k] = v
		}
	}
	return out
}

// get gives the value of key: the request env, then the process env.
func (f fakeAccount) get(key string) string {
	if v := f.env[key]; v != "" {
		return v
	}
	return os.Getenv(key)
}

func (f fakeAccount) read() (Account, error) {
	now := time.Now().UTC()
	if f.account != nil {
		a := *f.account
		if a.Limits != nil {
			l := *a.Limits
			l.Windows = slices.Clone(l.Windows)
			a.Limits = &l
		}
		a.Harness = cmp.Or(a.Harness, Fake)
		a.ReadAt = now
		return a, nil
	}
	unavailable := Account{ID: FakeAccountID, Harness: Fake, Login: LoginAPIKey, ReadAt: now}
	switch raw := f.get(FakeAccountEnv); raw {
	case "":
	case "unavailable":
		return unavailable, nil
	default:
		var a Account
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return Account{}, fmt.Errorf("fake: %s: %w", FakeAccountEnv, err)
		}
		a.Harness = cmp.Or(a.Harness, Fake)
		a.ReadAt = now
		return a, nil
	}
	l := f.limits
	if l == nil {
		switch raw := f.get(FakeLimitsEnv); raw {
		case "":
			return Account{}, fmt.Errorf("%w: fake reads no account", ErrUnsupported)
		case "unavailable":
			return unavailable, nil
		default:
			l = &Limits{}
			if err := json.Unmarshal([]byte(raw), l); err != nil {
				return Account{}, fmt.Errorf("fake: %s: %w", FakeLimitsEnv, err)
			}
		}
	}
	a := Account{ID: FakeAccountID, Harness: Fake, Login: LoginSubscription}
	if err := a.setLimits(*l, nil); err != nil {
		return Account{}, err
	}
	a.Limits.Windows = slices.Clone(a.Limits.Windows)
	return a, nil
}

func (f FakeDriver) start(ctx context.Context, req StartRequest) (Session, error) {
	script := f.Script
	if script == "" {
		script = os.Getenv(FakeScriptEnv)
	}
	if script == "" {
		script = DefaultFakeScript
	}
	dir := f.Dir
	if dir == "" {
		dir = req.WorkingDir
	}
	p, err := proc.Start(ctx, proc.Opts{
		Path: "sh", Args: []string{"-c", script}, Dir: dir, Env: proc.ChildEnv(req.Env),
	})
	if err != nil {
		return nil, err
	}
	proto := &fakeProtocol{noSteer: f.NoSteer}
	s, err := wire.Start(ctx, string(Fake), p, proto, wire.Config{})
	if err != nil {
		return nil, err
	}
	if req.SessionID != "" {
		s.SetID(req.SessionID)
	}
	if req.OneShot {
		if err := s.RunOnce(ctx, req.OneShotPrompt, true); err != nil {
			return nil, err
		}
	}
	return &fakeSession{Session: s, p: proto, limits: f.Limits,
		account: fakeAccount{account: f.Account, limits: f.Limits, env: fakeEnv(req.Env)}}, nil
}

// fakeSession adds the model and steer calls to the wire session.
type fakeSession struct {
	*wire.Session
	p       *fakeProtocol
	limits  *Limits
	account fakeAccount
}

// ReadAccount implements SessionAccount with the order of
// FakeDriver.ReadAccount. The env of the start request takes the place of
// ModelQuery.Env.
func (s *fakeSession) ReadAccount(context.Context) (Account, error) {
	return s.account.read()
}

// ReadLimits implements SessionLimits with the result of FakeDriver.ReadLimits.
func (s *fakeSession) ReadLimits(context.Context) (Limits, error) {
	return fakeLimits(s.limits)
}

// SetModel writes a set_model line to the script.
func (s *fakeSession) SetModel(_ context.Context, model string) error {
	frame, err := json.Marshal(map[string]any{"type": "set_model", "model": model})
	if err != nil {
		return err
	}
	return s.WriteFrame(frame)
}

// fakeProtocol parses the fake NDJSON vocabulary.
type fakeProtocol struct {
	mu         sync.Mutex
	w          *wire.Writer
	turnActive bool
	// noSteer refuses every steer, so Send holds the prompt.
	noSteer bool
}

func (p *fakeProtocol) active() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.turnActive
}

// TurnActive implements wire.TurnStater.
func (p *fakeProtocol) TurnActive() bool { return p.active() }

// Steer writes a steer line to the script while a turn runs.
func (p *fakeProtocol) Steer(_ context.Context, pr Prompt) error {
	if p.noSteer {
		return fmt.Errorf("%w: fake steer is off", ErrUnsupported)
	}
	if !p.active() {
		return ErrNoActiveTurn
	}
	frame, err := wire.JSONLine(map[string]any{"type": "steer", "text": pr.Text})
	if err != nil {
		return err
	}
	return p.w.Write(frame)
}

func (p *fakeProtocol) SetWriter(w *wire.Writer) {
	p.mu.Lock()
	p.w = w
	p.mu.Unlock()
}

func (*fakeProtocol) Handshake(context.Context, *wire.Writer) ([]Event, error) { return nil, nil }

func (p *fakeProtocol) EncodePrompt(pr Prompt) ([]byte, error) {
	p.mu.Lock()
	p.turnActive = true
	p.mu.Unlock()
	return json.Marshal(map[string]any{"type": "user", "text": pr.Text})
}

func (p *fakeProtocol) Parse(line []byte) []Event {
	var m map[string]any
	if json.Unmarshal(line, &m) != nil {
		return nil
	}
	text := func(key string) string { return fmt.Sprint(m[key]) }
	switch strings.ToLower(text("type")) {
	case "init":
		return []Event{{Type: EventInit, SessionID: text("session_id")}}
	case "assistant":
		delta, _ := m["delta"].(bool)
		return []Event{{Type: EventAssistant, Text: text("text"), Delta: delta}}
	case "thought":
		delta, _ := m["delta"].(bool)
		return []Event{{Type: EventThought, Text: text("text"), Delta: delta}}
	case "user":
		return []Event{{Type: EventUser, Text: text("text")}}
	case "tool":
		name := text("name")
		kind := ToolKind(orDefault(text("kind"), ""))
		if kind == "" {
			kind = classifyToolName(name)
		}
		input := fakeToolInput(m["input"])
		return []Event{{Type: EventTool, Tool: toolFacts(&ToolEvent{
			ID: text("id"), Name: name, Kind: kind,
			Input: input, Output: text("output"), Paths: toolPaths(kind, input),
			Status: orDefault(text("status"), "started"),
		}, nil)}}
	case "permission":
		return []Event{{Type: EventPermission, Permission: &Permission{
			ID: text("id"), Tool: text("tool"), Question: text("question"),
		}}}
	case "result":
		p.mu.Lock()
		p.turnActive = false
		p.mu.Unlock()
		isErr, _ := m["is_error"].(bool)
		res := &Result{
			Subtype: orDefault(text("subtype"), "success"),
			IsError: isErr,
			Text:    text("text"),
		}
		if sid, ok := m["session_id"].(string); ok {
			res.SessionID = sid
		}
		if u, ok := m["usage"].(map[string]any); ok {
			res.Usage = fakeUsage(u)
		}
		if list, ok := m["models"].([]any); ok {
			for _, item := range list {
				if u, ok := item.(map[string]any); ok {
					res.Models = append(res.Models, fakeUsage(u))
				}
			}
		}
		return []Event{{Type: EventResult, Result: res}}
	case "usage":
		u := fakeUsage(m)
		return []Event{{Type: EventUsage, Usage: &u}}
	case "error":
		return []Event{{Type: EventError, Error: text("error"), Code: text("code"), EndReason: text("end_reason")}}
	case "status":
		return []Event{{Type: EventStatus, Status: SessionStatus(text("status"))}}
	}
	return nil
}

// fakeToolInput reads the input of a fake tool frame. A string stays as it
// is, and an object or a list becomes its JSON text, as the vendors send it.
func fakeToolInput(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// fakeUsage reads the usage keys of a fake frame.
func fakeUsage(m map[string]any) Usage {
	s := func(key string) string { v, _ := m[key].(string); return v }
	n := func(key string) int64 { return int64(num(m[key])) }
	return Usage{
		Input: n("input"), Output: n("output"), CacheRead: n("cache_read"),
		CacheCreation: n("cache_creation"), CacheCreation5m: n("cache_creation_5m"),
		CacheCreation1h: n("cache_creation_1h"), Reasoning: n("reasoning"),
		Model: s("model"), MessageID: s("message_id"), ParentToolUseID: s("parent_tool_use_id"),
		CostUSD: num(m["cost_usd"]),
	}
}

func (*fakeProtocol) EncodeDecision(id string, d Decision) ([]byte, error) {
	behavior := "deny"
	if d.Allow {
		behavior = "allow"
	}
	return json.Marshal(map[string]any{"type": "decision", "id": id, "behavior": behavior, "message": d.Message})
}

func (*fakeProtocol) Exit(code int, err error, stderr string) []Event {
	if code == 0 && err == nil {
		return nil
	}
	msg := strings.TrimSpace(stderr)
	if msg == "" && err != nil {
		msg = err.Error()
	}
	if msg == "" {
		msg = fmt.Sprintf("fake harness exited with code %d", code)
	}
	return []Event{{Type: EventError, Error: msg, Code: "process_exited", ExitCode: &code}}
}

// ensure the fake session has every optional capability.
var (
	_ ModelLister    = FakeDriver{}
	_ LimitsReader   = FakeDriver{}
	_ SessionLimits  = (*fakeSession)(nil)
	_ AccountReader  = FakeDriver{}
	_ SessionAccount = (*fakeSession)(nil)
	_ ModelSetter    = (*fakeSession)(nil)
	_ Steerer        = (*fakeSession)(nil)
)
