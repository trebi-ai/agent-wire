package agentwire

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/trebi-ai/agent-wire/internal/waiter"
	"github.com/trebi-ai/agent-wire/internal/wire"
)

// claudeMinVersion is the documented CLI floor.
const claudeMinVersion = "2.0.0"

// claudeCapUsageDetached is the initialize capability that lets get_usage take
// detached: true on a live session.
const claudeCapUsageDetached = "get_usage_detached_v1"

// A bare "allowed" rate_limit_event has no windows. It means that each window
// is below its warning level. Claude Code 2.1.336 sends surpassedThreshold at
// 90 percent for the five-hour window and at 75 percent for the weekly one.
const (
	claudeWarnFiveHour = 90
	claudeWarnWeekly   = 75
)

// claudeDriver speaks Claude Code's stream-json wire over a child process.
type claudeDriver struct{ rt *Runtime }

func (claudeDriver) Name() string { return string(Claude) }

func (d claudeDriver) Start(ctx context.Context, req StartRequest) (Session, error) {
	return d.start(ctx, req, false)
}

func (d claudeDriver) Resume(ctx context.Context, req StartRequest) (Session, error) {
	return d.start(ctx, req, true)
}

func (d claudeDriver) start(ctx context.Context, req StartRequest, resume bool) (Session, error) {
	l, err := d.rt.prepare(ctx, &req, resume)
	if err != nil {
		return nil, err
	}
	if err := d.rt.checkClaudeVersion(ctx, l.bin); err != nil {
		return nil, err
	}
	// The protocol half: stream-json in and out, with partial messages so text
	// arrives as deltas.
	args := []string{"--output-format", "stream-json", "--verbose", "--include-partial-messages"}
	args = append(args, "--input-format", "stream-json")
	if req.OneShot {
		// Narrow one-shot path: -p plus stream-json input. Stdin stays open
		// until the result so permission control frames are still answered;
		// the caller closes it on terminate.
		args = append(args, "--print")
	}
	args = append(args, l.args...)
	// The host permission callback needs the stdio prompt tool. Without it the
	// CLI denies prompts itself and never sends can_use_tool.
	if !hasFlag(args, "--permission-prompt-tool") {
		args = append(args, "--permission-prompt-tool", "stdio")
	}
	proto := newClaudeProtocol(d.rt, req.Permissions)
	proto.resumed = resume
	s, err := d.rt.startWire(ctx, Claude, l, req, args, proto)
	if err != nil {
		return nil, err
	}
	if req.SessionID != "" {
		s.SetID(req.SessionID)
	}
	if req.OneShot {
		if err := s.RunOnce(ctx, req.OneShotPrompt, false); err != nil {
			return nil, fmt.Errorf("claude: write prompt: %w", err)
		}
	}
	return &claudeSession{Session: s, p: proto, login: newLoginFacts(Claude, l.env)}, nil
}

// claudeSession adds the model and steer calls to the wire session.
type claudeSession struct {
	*wire.Session
	p *claudeProtocol
	// login holds the login facts of the start, with no token value.
	login loginFacts
}

// Models returns the models the initialize reply offered.
func (s *claudeSession) Models() []ModelInfo { return s.p.sessionModels() }

// SetModel sends set_model. Claude applies it from its next API call, so the
// running turn goes on.
func (s *claudeSession) SetModel(ctx context.Context, model string) error {
	_, err := s.p.control(ctx, map[string]any{"subtype": "set_model", "model": model})
	return err
}

// ReadLimits implements SessionLimits. It sends get_usage on the session
// control channel. The CLI must list get_usage_detached_v1 in the capabilities
// of its initialize reply.
func (s *claudeSession) ReadLimits(ctx context.Context) (Limits, error) {
	if err := s.p.awaitInit(ctx); err != nil {
		return Limits{}, err
	}
	if !s.p.hasCapability(claudeCapUsageDetached) {
		return Limits{}, fmt.Errorf("%w: claude get_usage needs a newer CLI", ErrUnsupported)
	}
	return s.p.readLimits(ctx, true)
}

// ReadAccount implements SessionAccount. The account comes from the login of
// the start, and the limits from get_usage with detached: true.
func (s *claudeSession) ReadAccount(ctx context.Context) (Account, error) {
	if err := s.p.awaitInit(ctx); err != nil {
		return Account{}, err
	}
	if !s.p.hasCapability(claudeCapUsageDetached) {
		return Account{}, fmt.Errorf("%w: claude get_usage needs a newer CLI", ErrUnsupported)
	}
	a := s.login.claudeAccount()
	if err := a.setLimits(claudeAccountLimits(s.p.readLimits(ctx, true))); err != nil {
		return Account{}, err
	}
	return a, nil
}

// claudeAliases are the model aliases the Claude Code docs list. The lister
// returns them when the initialize reply has no model list.
var claudeAliases = []ModelInfo{
	{ID: "default", Name: "Default", Default: true},
	{ID: "opus", Name: "Opus"},
	{ID: "sonnet", Name: "Sonnet"},
	{ID: "haiku", Name: "Haiku"},
}

// Models implements ModelLister. It starts claude with no MCP servers, reads
// the initialize reply, and kills the child. It sends no prompt.
func (d claudeDriver) Models(ctx context.Context, q ModelQuery) ([]ModelInfo, error) {
	var models []ModelInfo
	err := d.probe(ctx, q, "models", func(ctx context.Context, p *claudeProtocol) error {
		res, err := p.initialize(ctx)
		if err != nil {
			return err
		}
		models = claudeModels(res)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return cloneModels(claudeAliases), nil
	}
	return models, nil
}

// ReadLimits implements LimitsReader. It starts claude, sends initialize and
// get_usage, and kills the child. The request costs no quota.
func (d claudeDriver) ReadLimits(ctx context.Context, q ModelQuery) (Limits, error) {
	var out Limits
	err := d.probe(ctx, q, "limits", func(ctx context.Context, p *claudeProtocol) error {
		if _, err := p.initialize(ctx); err != nil {
			return err
		}
		var err error
		out, err = p.readLimits(ctx, false)
		return err
	})
	if err != nil {
		return Limits{}, err
	}
	return out, nil
}

// ReadAccount implements AccountReader. The login comes from the env token,
// else from oauthAccount in .claude.json. The plan and the limits come from
// one get_usage probe.
func (d claudeDriver) ReadAccount(ctx context.Context, q ModelQuery) (Account, error) {
	a := newLoginFacts(Claude, q.launchEnv(Claude)).claudeAccount()
	err := d.probe(ctx, q, "account", func(ctx context.Context, p *claudeProtocol) error {
		if _, err := p.initialize(ctx); err != nil {
			return err
		}
		return a.setLimits(claudeAccountLimits(p.readLimits(ctx, false)))
	})
	if err != nil {
		return Account{}, err
	}
	return a, nil
}

// claudeAccountLimits keeps the account of a CLI without get_usage: the
// limits are nil, not an error.
func claudeAccountLimits(l Limits, err error) (Limits, error) {
	if errors.Is(err, ErrUnsupported) {
		return l, fmt.Errorf("%w: %w", ErrLimitsUnavailable, err)
	}
	return l, err
}

// claudeAccount is the account of the login facts: the env token, else the
// oauthAccount of .claude.json in the config dir. The default config dir
// keeps the file in the user's home folder.
func (f loginFacts) claudeAccount() Account {
	if f.hasToken {
		return f.token
	}
	a := Account{Harness: Claude, Login: LoginUnknown}
	dir := f.dir
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	if org, account, ok := claudeOAuthAccount(dir); ok {
		a.ID, a.Login = vendorAccountID(Claude, org, account), LoginSubscription
	}
	return a
}

// claudeOAuthAccount reads the organization and account UUIDs of
// <dir>/.claude.json. It reads no other key.
func claudeOAuthAccount(dir string) (org, account string, ok bool) {
	if dir == "" {
		return "", "", false
	}
	var f struct {
		OAuthAccount struct {
			OrganizationUUID string `json:"organizationUuid"`
			AccountUUID      string `json:"accountUuid"`
		} `json:"oauthAccount"`
	}
	readJSON(filepath.Join(dir, ".claude.json"), &f)
	a := f.OAuthAccount
	return a.OrganizationUUID, a.AccountUUID, a.AccountUUID != ""
}

// probe starts a short-lived claude with no MCP servers and runs fn on it.
// what names the probe in error texts.
func (d claudeDriver) probe(ctx context.Context, q ModelQuery, what string, fn func(context.Context, *claudeProtocol) error) error {
	dir, done, err := probeDir(ModelQuery{})
	if err != nil {
		return err
	}
	defer done()
	req := probeRequest(Claude, q, dir)
	l, err := d.rt.prepare(ctx, &req, false)
	if err != nil {
		return err
	}
	defer l.cleanup()
	if err := d.rt.checkClaudeVersion(ctx, l.bin); err != nil {
		return err
	}
	args := append([]string{"--output-format", "stream-json", "--verbose", "--input-format", "stream-json"}, l.args...)
	args = append(args, "--strict-mcp-config")
	proto := newClaudeProtocol(d.rt, PermissionPolicy{})
	a := probeAdapter{
		run: func(ctx context.Context, w *wire.Writer) error {
			proto.SetWriter(w)
			return fn(ctx, proto)
		},
		parse: func(line []byte) { proto.Parse(line) },
	}
	return d.rt.runProbe(ctx, Claude, what, l.bin, args, dir, l.env, a)
}

// checkClaudeVersion fails closed below the CLI floor: an old binary may not
// speak stream-json or the control channel.
func (rt *Runtime) checkClaudeVersion(ctx context.Context, bin string) error {
	ver := rt.Version(ctx, bin)
	if strings.TrimSpace(ver) == "" {
		return fmt.Errorf("claude: cannot determine --version for %s; pin a CLI >= %s or use another runtime", bin, claudeMinVersion)
	}
	if !semverAtLeast(ver, claudeMinVersion) {
		return fmt.Errorf("claude %s is below the supported floor %s: update the binary pin", firstToken(ver), claudeMinVersion)
	}
	return nil
}

// hasFlag reports an exact flag token or its equals form.
func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

// claudeProtocol ports the SDK's stream-json message and control shapes.
type claudeProtocol struct {
	rt     *Runtime
	policy PermissionPolicy

	mu      sync.Mutex
	w       *wire.Writer
	pending map[string]json.RawMessage
	// tools maps a tool_use id to its name: tool_result frames carry only the
	// id, so the completion event would otherwise lose the tool name.
	tools     map[string]string
	sawResult bool
	// turnActive is true from a prompt write until its result.
	turnActive bool
	// costTotal is the last total_cost_usd. It counts all turns of the process.
	costTotal float64
	// initModel is the model of system/init.
	initModel string
	// open is the last count of the open message of each stream, keyed by
	// parent_tool_use_id ("" for the main agent).
	open map[string]Usage
	// turnMsgs is the last count of each message id since the last result.
	turnMsgs map[string]Usage
	// modelTotals is the last modelUsage. It counts all turns of the process,
	// and after a resume also the turns of the earlier processes.
	modelTotals map[string]Usage
	// pendingSince holds the model_usage_since_last_result of task
	// notification results. The next turn gets them.
	pendingSince map[string]Usage
	// resumed is true when the process resumes a session.
	resumed bool
	// replies holds the waiters of the control requests this side sent.
	replies waiter.Table[claudeReply]
	// initID is the id of the initialize request; its reply carries models.
	initID string
	models []ModelInfo
	// capabilities holds the capabilities of the initialize reply.
	capabilities map[string]bool
	// initDone closes when the initialize reply arrives.
	initDone chan struct{}
}

// claudeReply is one control_response to a request this side sent.
type claudeReply struct {
	response map[string]any
	err      error
}

func newClaudeProtocol(rt *Runtime, policy PermissionPolicy) *claudeProtocol {
	return &claudeProtocol{
		rt:       rt,
		policy:   policy.Normalized(),
		pending:  map[string]json.RawMessage{},
		tools:    map[string]string{},
		open:     map[string]Usage{},
		turnMsgs: map[string]Usage{},

		pendingSince: map[string]Usage{},

		initDone: make(chan struct{}),
	}
}

func (p *claudeProtocol) active() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.turnActive
}

// TurnActive implements wire.TurnStater.
func (p *claudeProtocol) TurnActive() bool { return p.active() }

// ConcurrentPrompt implements wire.ConcurrentPrompter: the CLI queues a
// second user frame during a turn.
func (p *claudeProtocol) ConcurrentPrompt() bool { return true }

// Steer writes a user frame during the running turn. The CLI adds it to the
// turn at the next tool boundary, and the turn ends with one result.
func (p *claudeProtocol) Steer(_ context.Context, pr Prompt) error {
	if !p.active() {
		return ErrNoActiveTurn
	}
	frame, err := claudeUserFrame(pr)
	if err != nil {
		return err
	}
	p.mu.Lock()
	w := p.w
	p.mu.Unlock()
	if w == nil {
		return ErrNoActiveTurn
	}
	return w.Write(frame)
}

func (p *claudeProtocol) sessionModels() []ModelInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneModels(p.models)
}

// control sends one control request and waits for its control_response. An
// error subtype becomes a Go error.
func (p *claudeProtocol) control(ctx context.Context, request map[string]any) (map[string]any, error) {
	return p.controlWait(ctx, request, modelReplyWait)
}

// controlWait is control with its own reply wait. A wait of 0 follows only the
// context.
func (p *claudeProtocol) controlWait(ctx context.Context, request map[string]any, wait time.Duration) (map[string]any, error) {
	id := p.rt.requestID()
	ch, err := p.replies.Expect(id)
	if err != nil {
		return nil, err
	}
	defer p.replies.Forget(id)
	p.mu.Lock()
	w := p.w
	p.mu.Unlock()
	if w == nil {
		return nil, fmt.Errorf("claude: not connected")
	}
	frame, err := wire.JSONLine(map[string]any{"type": "control_request", "request_id": id, "request": request})
	if err != nil {
		return nil, err
	}
	if err := w.Write(frame); err != nil {
		return nil, err
	}
	var timeout <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		timeout = timer.C
	}
	select {
	case r := <-ch:
		return r.response, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timeout:
		return nil, fmt.Errorf("claude %s: no reply in %s", str(request["subtype"]), wait)
	}
}

// initialize sends the initialize request of a probe and returns its reply.
func (p *claudeProtocol) initialize(ctx context.Context) (map[string]any, error) {
	return p.control(ctx, map[string]any{"subtype": "initialize", "hooks": nil})
}

// awaitInit waits for the initialize reply of the handshake. It returns at once
// when no handshake ran.
func (p *claudeProtocol) awaitInit(ctx context.Context) error {
	p.mu.Lock()
	started := p.initID != ""
	p.mu.Unlock()
	if !started {
		return nil
	}
	timer := time.NewTimer(modelReplyWait)
	defer timer.Stop()
	select {
	case <-p.initDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return fmt.Errorf("claude initialize: no reply in %s", modelReplyWait)
	}
}

func (p *claudeProtocol) hasCapability(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.capabilities[name]
}

// readLimits sends get_usage and maps the reply. The wait follows the
// context, or the probe limit when the context has no deadline.
func (p *claudeProtocol) readLimits(ctx context.Context, detached bool) (Limits, error) {
	req := map[string]any{"subtype": "get_usage", "skip_behaviors": true}
	if detached {
		req["detached"] = true
	}
	var wait time.Duration
	if _, ok := ctx.Deadline(); !ok {
		wait = limitsProbeTimeout
	}
	res, err := p.controlWait(ctx, req, wait)
	if err != nil {
		if claudeUnknownSubtype(err) {
			return Limits{}, fmt.Errorf("%w: claude get_usage: %v", ErrUnsupported, err)
		}
		return Limits{}, fmt.Errorf("claude limits: %w", err)
	}
	return claudeUsageLimits(res)
}

// claudeUnknownSubtype reports a control error for a subtype that the CLI does
// not know.
func claudeUnknownSubtype(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "subtype") && (strings.Contains(msg, "unknown") || strings.Contains(msg, "unsupported") || strings.Contains(msg, "unrecognized"))
}

// parseControlResponse hands a reply to its waiter and reads the models of
// the initialize reply. A reply for an unknown id is dropped.
func (p *claudeProtocol) parseControlResponse(m map[string]any) {
	resp, _ := m["response"].(map[string]any)
	if resp == nil {
		return
	}
	id := str(resp["request_id"])
	r := claudeReply{}
	if str(resp["subtype"]) == "error" {
		r.err = fmt.Errorf("claude: %s", cmp.Or(str(resp["error"]), "control request failed"))
	} else {
		r.response, _ = resp["response"].(map[string]any)
	}
	p.mu.Lock()
	if id != "" && id == p.initID {
		if r.err == nil {
			p.models = claudeModels(r.response)
			p.capabilities = claudeCapabilities(r.response)
		}
		select {
		case <-p.initDone:
		default:
			close(p.initDone)
		}
	}
	p.mu.Unlock()
	p.replies.Deliver(id, r)
}

// claudeModels maps the models of an initialize reply. The Agent SDK reads the
// same fields in supportedModels(). The first entry is the default.
func claudeModels(res map[string]any) []ModelInfo {
	list, _ := res["models"].([]any)
	out := make([]ModelInfo, 0, len(list))
	for _, item := range list {
		m, _ := item.(map[string]any)
		if id := str(m["value"]); id != "" {
			out = append(out, ModelInfo{ID: id, Name: str(m["displayName"]), Description: str(m["description"]), Default: id == "default"})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// claudeCapabilities maps the capabilities array of an initialize reply.
func claudeCapabilities(res map[string]any) map[string]bool {
	list, _ := res["capabilities"].([]any)
	out := make(map[string]bool, len(list))
	for _, item := range list {
		if name := str(item); name != "" {
			out[name] = true
		}
	}
	return out
}

func (p *claudeProtocol) SetWriter(w *wire.Writer) {
	p.mu.Lock()
	p.w = w
	p.mu.Unlock()
}

func (p *claudeProtocol) writer() *wire.Writer {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.w
}

// Handshake sends the control initialize request without waiting for the
// reply: the first prompt goes out immediately. Parse reads the models from
// the reply when it arrives.
func (p *claudeProtocol) Handshake(_ context.Context, w *wire.Writer) ([]Event, error) {
	id := p.rt.requestID()
	p.mu.Lock()
	p.initID = id
	p.mu.Unlock()
	frame, err := wire.JSONLine(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request":    map[string]any{"subtype": "initialize", "hooks": nil},
	})
	if err != nil {
		return nil, err
	}
	return nil, w.Write(frame)
}

// EncodePrompt ports the SDK user-message shape and opens a turn.
func (p *claudeProtocol) EncodePrompt(pr Prompt) ([]byte, error) {
	frame, err := claudeUserFrame(pr)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.turnActive = true
	p.mu.Unlock()
	return frame, nil
}

// claudeUserFrame renders one user message. Attachments become content
// blocks, images first.
func claudeUserFrame(pr Prompt) ([]byte, error) {
	content, err := claudeContent(pr)
	if err != nil {
		return nil, err
	}
	return wire.JSONLine(map[string]any{
		"type":               "user",
		"session_id":         "",
		"message":            map[string]any{"role": "user", "content": content},
		"parent_tool_use_id": nil,
	})
}

// claudeContent renders the prompt body: a plain string when there is nothing
// but text, a content-block list otherwise.
func claudeContent(pr Prompt) (any, error) {
	if len(pr.Attachments) == 0 {
		return pr.Text, nil
	}
	blocks := make([]map[string]any, 0, len(pr.Attachments)+1)
	for _, a := range sortedAttachments(pr.Attachments) {
		data, media, err := loadAttachment(a)
		if err != nil {
			return nil, err
		}
		if imageAttachment(media) {
			blocks = append(blocks, map[string]any{
				"type": "image",
				"source": map[string]any{
					"type": "base64", "media_type": media, "data": encodeBase64(data),
				},
			})
			continue
		}
		blocks = append(blocks, map[string]any{"type": "text", "text": string(data)})
	}
	blocks = append(blocks, map[string]any{"type": "text", "text": pr.Text})
	return blocks, nil
}

func (p *claudeProtocol) EncodeInterrupt() ([]byte, error) {
	return wire.JSONLine(map[string]any{
		"type":       "control_request",
		"request_id": p.rt.requestID(),
		"request":    map[string]any{"subtype": "interrupt"},
	})
}

// EncodeDecision answers a can_use_tool control request.
func (p *claudeProtocol) EncodeDecision(id string, d Decision) ([]byte, error) {
	p.mu.Lock()
	orig := p.pending[id]
	delete(p.pending, id)
	p.mu.Unlock()

	response := map[string]any{}
	if d.Allow {
		response["behavior"] = "allow"
		switch {
		case len(d.UpdatedInput) > 0:
			response["updatedInput"] = json.RawMessage(d.UpdatedInput)
		case len(orig) > 0:
			response["updatedInput"] = json.RawMessage(orig)
		default:
			response["updatedInput"] = map[string]any{}
		}
	} else {
		response["behavior"] = "deny"
		if d.Message != "" {
			response["message"] = d.Message
		}
	}
	return wire.JSONLine(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": id,
			"response":   response,
		},
	})
}

// Fragment marks the partial-message frames: content block deltas and the
// running thinking token count. The complete assistant frame repeats them.
func (p *claudeProtocol) Fragment(line []byte) bool {
	if !bytes.Contains(line, []byte(`"stream_event"`)) && !bytes.Contains(line, []byte(`"thinking_tokens"`)) {
		return false
	}
	var f struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Event   struct {
			Type string `json:"type"`
		} `json:"event"`
	}
	if json.Unmarshal(line, &f) != nil {
		return false
	}
	return (f.Type == "stream_event" && f.Event.Type == "content_block_delta") ||
		(f.Type == "system" && f.Subtype == "thinking_tokens")
}

// Parse maps one stdout frame to normalized events.
func (p *claudeProtocol) Parse(line []byte) []Event {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] != '{' {
		// The CLI writes non-JSON diagnostics to stdout; skip them without
		// failing the wire, but keep the line visible as a status.
		return []Event{{Type: EventStatus, Text: string(trimmed), Status: StatusRunning}}
	}
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		return []Event{{Type: EventError, Error: "claude: malformed JSON frame: " + err.Error(), Code: "malformed_frame", EndReason: string(FailProtocol)}}
	}
	switch str(m["type"]) {
	case "system":
		return p.parseSystem(m)
	case "assistant":
		return p.parseAssistant(m)
	case "user":
		return p.parseUser(m)
	case "stream_event":
		return p.parseStreamEvent(m)
	case "result":
		return p.parseResult(m)
	case "control_request":
		return p.parseControlRequest(m)
	case "control_response":
		p.parseControlResponse(m)
		return nil
	case "rate_limit_event":
		return p.parseRateLimit(m)
	}
	return nil
}

func (p *claudeProtocol) parseSystem(m map[string]any) []Event {
	switch str(m["subtype"]) {
	case "init":
		ev := Event{Type: EventInit, SessionID: str(m["session_id"])}
		if model := str(m["model"]); model != "" {
			ev.Text = model
			p.mu.Lock()
			p.initModel = model
			p.mu.Unlock()
		}
		return []Event{ev}
	case "session_state_changed":
		switch str(m["state"]) {
		case "idle":
			return []Event{{Type: EventStatus, Status: StatusIdle}}
		case "running":
			return []Event{{Type: EventStatus, Status: StatusRunning}}
		}
	case "status":
		// For example compacting; the turn is still active.
		return []Event{{Type: EventStatus, Status: StatusRunning, Text: str(m["status"])}}
	case "compact_boundary":
		return []Event{{Type: EventStatus, Status: StatusRunning, Text: "compacting"}}
	case "background_tasks_changed":
		// The frame lists all open tasks; an empty list means none. An ambient
		// task runs for the whole session, so it holds nothing.
		tasks, _ := m["tasks"].([]any)
		n := 0
		for _, t := range tasks {
			if task, _ := t.(map[string]any); task != nil && task["ambient"] != true {
				n++
			}
		}
		return []Event{{Type: EventStatus, Background: &n}}
	}
	return nil
}

func (p *claudeProtocol) parseAssistant(m map[string]any) []Event {
	msg, _ := m["message"].(map[string]any)
	if msg == nil {
		return nil
	}
	var out []Event
	for _, block := range contentBlocks(msg["content"]) {
		switch str(block["type"]) {
		case "text":
			if text := str(block["text"]); text != "" {
				out = append(out, Event{Type: EventAssistant, Text: text})
			}
		case "thinking":
			// A redacted block has a signature and no text.
			if text := str(block["thinking"]); text != "" {
				out = append(out, Event{Type: EventThought, Text: text})
			}
		case "tool_use":
			out = append(out, p.toolStarted(block)...)
		}
	}
	if u := messageUsage(msg["usage"]); u != nil {
		u = p.noteMessage(str(m["parent_tool_use_id"]), str(msg["id"]), str(msg["model"]), u)
		out = append(out, Event{Type: EventUsage, Usage: u})
	}
	return out
}

// noteMessage sets the message id, model, and sub-agent of one usage count. A
// frame with no id (message_delta) gets them from the open message of its
// stream, and a frame with no cache split gets the split of the last count.
func (p *claudeProtocol) noteMessage(parent, id, model string, u *Usage) *Usage {
	p.mu.Lock()
	defer p.mu.Unlock()
	if open, ok := p.open[parent]; ok && id == "" {
		id = open.MessageID
	}
	var last Usage
	seen := false
	if id != "" {
		last, seen = p.turnMsgs[id]
		if open := p.open[parent]; !seen && open.MessageID == id {
			last, seen = open, true
		}
	}
	model = cmp.Or(model, u.Model)
	if model == "" && seen {
		model = last.Model
	}
	if seen && u.CacheCreation5m+u.CacheCreation1h == 0 {
		claudeSetSplit(u, last.CacheCreation5m, last.CacheCreation1h)
	}
	u.MessageID, u.Model, u.ParentToolUseID = id, model, parent
	p.open[parent] = *u
	p.turnMsgs[id] = *u
	return u
}

// toolStarted records the tool name and emits the start event.
func (p *claudeProtocol) toolStarted(block map[string]any) []Event {
	input := "{}"
	if raw, ok := block["input"]; ok {
		if b, err := json.Marshal(raw); err == nil {
			input = string(b)
		}
	}
	id, name := str(block["id"]), str(block["name"])
	kind := classifyToolName(name)
	if id != "" && name != "" {
		p.mu.Lock()
		p.tools[id] = name
		p.mu.Unlock()
	}
	return []Event{{Type: EventTool, Tool: toolFacts(&ToolEvent{
		ID: id, Name: name, Kind: kind, Input: input,
		Paths: toolPaths(kind, input), Status: "started",
	}, nil)}}
}

func (p *claudeProtocol) parseUser(m map[string]any) []Event {
	msg, _ := m["message"].(map[string]any)
	if msg == nil {
		return nil
	}
	var out []Event
	for _, block := range contentBlocks(msg["content"]) {
		switch str(block["type"]) {
		case "tool_result":
			status := "completed"
			if isErr, _ := block["is_error"].(bool); isErr {
				status = "failed"
			}
			id := str(block["tool_use_id"])
			p.mu.Lock()
			name := p.tools[id]
			delete(p.tools, id)
			delete(p.open, id)
			p.mu.Unlock()
			out = append(out, Event{Type: EventTool, Tool: toolFacts(&ToolEvent{
				ID: id, Name: name, Kind: classifyToolName(name),
				Output: flattenContent(block["content"]), Status: status,
			}, nil)})
		case "text":
			if text := str(block["text"]); text != "" {
				out = append(out, Event{Type: EventUser, Text: text})
			}
		}
	}
	if len(out) == 0 {
		if text, ok := msg["content"].(string); ok && text != "" {
			out = append(out, Event{Type: EventUser, Text: text})
		}
	}
	return out
}

func (p *claudeProtocol) parseStreamEvent(m map[string]any) []Event {
	ev, _ := m["event"].(map[string]any)
	if ev == nil {
		return nil
	}
	parent := str(m["parent_tool_use_id"])
	switch str(ev["type"]) {
	case "content_block_delta":
		delta, _ := ev["delta"].(map[string]any)
		if delta == nil {
			return nil
		}
		switch str(delta["type"]) {
		case "text_delta":
			if text := str(delta["text"]); text != "" {
				return []Event{{Type: EventAssistant, Text: text, Delta: true}}
			}
		case "thinking_delta":
			if text := str(delta["thinking"]); text != "" {
				return []Event{{Type: EventThought, Text: text, Delta: true}}
			}
		}
	case "content_block_start":
		block, _ := ev["content_block"].(map[string]any)
		if block != nil && str(block["type"]) == "tool_use" {
			return p.toolStarted(block)
		}
	case "message_start":
		msg, _ := ev["message"].(map[string]any)
		if msg != nil {
			if u := messageUsage(msg["usage"]); u != nil {
				u = p.noteMessage(parent, str(msg["id"]), str(msg["model"]), u)
				return []Event{{Type: EventUsage, Usage: u}}
			}
		}
	case "message_delta":
		if u := messageUsage(ev["usage"]); u != nil {
			u = p.noteMessage(parent, "", "", u)
			return []Event{{Type: EventUsage, Usage: u}}
		}
	case "message_stop":
		p.mu.Lock()
		delete(p.open, parent)
		p.mu.Unlock()
	}
	return nil
}

func (p *claudeProtocol) parseResult(m map[string]any) []Event {
	subtype := str(m["subtype"])
	isErr, _ := m["is_error"].(bool)
	origin, _ := m["origin"].(map[string]any)
	totals := claudeModelUsage(m["modelUsage"])
	since := claudeModelUsage(m["model_usage_since_last_result"])
	p.mu.Lock()
	// The CLI closes a task notification with its own result before it
	// answers the queued prompt. The turn is still open. Its tokens go into
	// the next result.
	if !isErr && str(origin["kind"]) == "task-notification" && messageUsage(m["usage"]) == nil && p.turnActive {
		if cost, ok := m["total_cost_usd"].(float64); ok {
			p.costTotal = cost
		}
		for model, u := range since {
			p.pendingSince[model] = claudeUsageAdd(p.pendingSince[model], u)
		}
		p.mu.Unlock()
		return []Event{{Type: EventStatus, Status: StatusRunning, Text: "task notification"}}
	}
	p.sawResult = true
	p.turnActive = false
	p.mu.Unlock()
	// Every tool still open when the turn ends is over; the vendor stream
	// lost its completion (plan 2026-09-26 B). Close them as cancelled.
	out := p.cancelOpenTools()
	res := &Result{
		Subtype:   subtype,
		IsError:   isErr,
		SessionID: str(m["session_id"]),
	}
	if isErr {
		res.Text = resultFrameText(m)
	} else {
		res.Text = strings.TrimSpace(str(m["result"]))
	}
	fallback := messageUsage(m["usage"])
	p.mu.Lock()
	// The first result after a resume has totals that also count the earlier
	// processes. Only model_usage_since_last_result gives its change.
	baseline := p.resumed && p.modelTotals == nil
	models, msgSplit := p.turnModels(totals, since, baseline)
	initModel := p.initModel
	p.mu.Unlock()
	switch {
	case models != nil:
		res.Models = models
		res.Usage = claudeSumModels(models, initModel)
		if fallback != nil && res.Usage.CacheCreation5m+res.Usage.CacheCreation1h == 0 {
			claudeSetSplit(&res.Usage, fallback.CacheCreation5m, fallback.CacheCreation1h)
		}
	case fallback != nil:
		res.Usage = *fallback
		if res.Usage.CacheCreation5m+res.Usage.CacheCreation1h == 0 {
			claudeSetSplit(&res.Usage, msgSplit.CacheCreation5m, msgSplit.CacheCreation1h)
		}
	}
	if cost, ok := m["total_cost_usd"].(float64); ok {
		p.mu.Lock()
		res.Usage.CostUSD = cost
		switch {
		case baseline && since != nil:
			// total_cost_usd also counts the earlier processes.
			res.Usage.CostUSD = 0
			for _, u := range res.Models {
				res.Usage.CostUSD += u.CostUSD
			}
		case cost >= p.costTotal:
			res.Usage.CostUSD = cost - p.costTotal
		}
		p.costTotal = cost
		p.mu.Unlock()
	}
	if isErr {
		c := ClassifyResultFor(Claude, res)
		res.EndReason = string(c.Class)
		res.Code = c.Code
	}
	return append(out, Event{Type: EventResult, Result: res, SessionID: res.SessionID})
}

// cancelOpenTools emits one cancelled tool event per open tool_use id and
// clears the table (plan 2026-09-26 B).
func (p *claudeProtocol) cancelOpenTools() []Event {
	p.mu.Lock()
	ids := make([]string, 0, len(p.tools))
	for id := range p.tools {
		ids = append(ids, id)
	}
	clear(p.tools)
	p.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	out := make([]Event, 0, len(ids))
	for _, id := range ids {
		out = append(out, Event{Type: EventTool, Tool: &ToolEvent{ID: id, Status: "cancelled"}})
	}
	return out
}

// resultFrameText ports the SDK's error result text picker: errors[], then
// result, then subtype, then api_error_status.
func resultFrameText(m map[string]any) string {
	var errs []string
	switch v := m["errors"].(type) {
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok && s != "" {
				errs = append(errs, s)
			}
		}
	case string:
		if v != "" {
			errs = append(errs, v)
		}
	}
	status := 0
	if f, ok := m["api_error_status"].(float64); ok {
		status = int(f)
	}
	return cmp.Or(
		strings.Join(errs, "; "),
		strings.TrimSpace(str(m["result"])),
		subtypeText(str(m["subtype"])),
		statusText(status),
		"unknown error",
	)
}

func subtypeText(subtype string) string {
	if subtype == "" || subtype == "success" {
		return ""
	}
	return subtype
}

func statusText(status int) string {
	if status <= 0 {
		return ""
	}
	return fmt.Sprintf("API error (HTTP %d)", status)
}

func (p *claudeProtocol) parseRateLimit(m map[string]any) []Event {
	info, _ := m["rate_limit_info"].(map[string]any)
	if info == nil {
		info = m
	}
	status := str(info["status"])
	rejected := status == "rejected" || status == "blocked"
	var out []Event
	if l := claudeLimits(info, rejected); l != nil {
		out = append(out, Event{Type: EventLimits, Limits: l})
	}
	if rejected {
		text := cmp.Or(str(info["message"]), str(m["message"]))
		if text == "" {
			text = "claude rate limit rejected"
		}
		out = append(out, ClassifyFor(Claude, text, 0).errorEvent(text))
	}
	if len(out) == 0 && status == "allowed" {
		out = append(out, Event{Type: EventLimits, Limits: &Limits{Windows: []LimitWindow{
			{Key: WindowFiveHour, Minutes: 300, Below: claudeWarnFiveHour},
			{Key: WindowWeekly, Minutes: 10080, Below: claudeWarnWeekly},
		}}})
	}
	if len(out) == 0 {
		out = append(out, Event{Type: EventStatus, Status: StatusRunning, Text: "rate_limit:" + status})
	}
	return out
}

// claudeLimits maps the unifiedWindows of a rate_limit_info. Utilization is a
// fraction and resetsAt is epoch seconds. It returns nil when the frame has no
// window and no rejection.
func claudeLimits(info map[string]any, rejected bool) *Limits {
	windows, _ := info["unifiedWindows"].(map[string]any)
	l := &Limits{Rejected: rejected}
	names := make([]string, 0, len(windows))
	for name := range windows {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w, _ := windows[name].(map[string]any)
		u, ok := w["utilization"].(float64)
		if !ok {
			continue
		}
		lw := claudeWindow(name)
		lw.UsedPercent = u * 100
		if at, ok := w["resetsAt"].(float64); ok && at > 0 {
			lw.ResetsAt = time.Unix(int64(at), 0).UTC()
		}
		l.Windows = append(l.Windows, lw)
	}
	if len(l.Windows) == 0 && !rejected {
		return nil
	}
	return l
}

// claudeWindow maps a unifiedWindows key such as "seven_day_opus".
func claudeWindow(name string) LimitWindow {
	switch {
	case name == "five_hour":
		return LimitWindow{Key: WindowFiveHour, Minutes: 300}
	case name == "seven_day":
		return LimitWindow{Key: WindowWeekly, Minutes: 10080}
	case strings.HasPrefix(name, "seven_day_"):
		return LimitWindow{Key: WindowWeekly, Scope: strings.TrimPrefix(name, "seven_day_"), Minutes: 10080}
	}
	return LimitWindow{Key: WindowCustom, Scope: name}
}

// claudeUsageLimits maps the get_usage reply. A key is a window when its value
// is an object with a numeric utilization (0-100). Null keys and extra_usage
// are not windows.
func claudeUsageLimits(res map[string]any) (Limits, error) {
	out := Limits{Plan: str(res["subscription_type"])}
	if avail, ok := res["rate_limits_available"].(bool); ok && !avail {
		return Limits{Plan: out.Plan}, ErrLimitsUnavailable
	}
	raw, _ := res["rate_limits"].(map[string]any)
	for name, v := range raw {
		w, _ := v.(map[string]any)
		if name == "extra_usage" || w == nil {
			continue
		}
		used, ok := w["utilization_precise"].(float64)
		if !ok {
			if used, ok = w["utilization"].(float64); !ok {
				continue
			}
		}
		lw := claudeWindow(name)
		lw.UsedPercent = used
		if at, err := time.Parse(time.RFC3339Nano, str(w["resets_at"])); err == nil {
			lw.ResetsAt = at.UTC()
		}
		out.Windows = append(out.Windows, lw)
	}
	slices.SortFunc(out.Windows, func(a, b LimitWindow) int {
		return cmp.Or(
			cmp.Compare(windowRank(a.Key), windowRank(b.Key)),
			cmp.Compare(a.Scope, b.Scope),
		)
	})
	return out, nil
}

// windowRank orders window keys from the shortest window to the longest.
func windowRank(key string) int {
	if i := slices.Index([]string{WindowFiveHour, WindowDaily, WindowWeekly, WindowMonthly}, key); i >= 0 {
		return i
	}
	return 4
}

// parseControlRequest maps a permission request, or answers an unimplemented
// one so the CLI never waits on it.
func (p *claudeProtocol) parseControlRequest(m map[string]any) []Event {
	request, _ := m["request"].(map[string]any)
	if request == nil {
		return nil
	}
	id := str(m["request_id"])
	if str(request["subtype"]) != "can_use_tool" {
		frame, _ := wire.JSONLine(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "error",
				"request_id": id,
				"error":      "agentwire: unsupported control request subtype " + str(request["subtype"]),
			},
		})
		if w := p.writer(); w != nil {
			_ = w.Write(frame)
		}
		return nil
	}
	input := "{}"
	var raw json.RawMessage
	if v, ok := request["input"]; ok {
		if b, err := json.Marshal(v); err == nil {
			input = string(b)
			raw = json.RawMessage(b)
		}
	}
	tool := str(request["tool_name"])
	kind := classifyPermissionKind(tool, input)
	if d, ok := p.policy.Answer(kind, tool); ok {
		// The policy answers without the consumer; record the input so the
		// allow response carries it back unchanged. No tool event: the
		// tool_use block already announced the start, and the tool_result
		// carries the same tool_use id (plan 2026-09-26 B). An event keyed
		// by the control request_id would never complete.
		p.mu.Lock()
		p.pending[id] = raw
		p.mu.Unlock()
		frame, err := p.EncodeDecision(id, d)
		if err == nil {
			if w := p.writer(); w != nil {
				_ = w.Write(frame)
			}
		}
		return nil
	}
	question := cmp.Or(str(request["title"]), str(request["description"]), "Allow "+tool+"?")
	if len(raw) > 0 {
		p.mu.Lock()
		p.pending[id] = raw
		p.mu.Unlock()
	}
	return []Event{{Type: EventPermission, Permission: &Permission{
		ID: id, Tool: tool, Kind: kind, Question: question, Input: input,
		ToolUseID: str(request["tool_use_id"]),
	}}}
}

// Exit classifies a process exit that never produced a result frame.
func (p *claudeProtocol) Exit(code int, err error, stderr string) []Event {
	// Tools left open die with the process (plan 2026-09-26 B).
	out := p.cancelOpenTools()
	p.mu.Lock()
	saw := p.sawResult
	p.mu.Unlock()
	if saw {
		return out
	}
	text := exitText(stderr, err, fmt.Sprintf("claude exited with code %d before a result", code))
	return append(out, ClassifyFor(Claude, text, 0).errorEvent(text))
}

func contentBlocks(v any) []map[string]any {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if b, ok := item.(map[string]any); ok {
			out = append(out, b)
		}
	}
	return out
}

func messageUsage(v any) *Usage {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	u := &Usage{
		Input:         int64(num(m["input_tokens"])),
		Output:        int64(num(m["output_tokens"])),
		CacheRead:     int64(num(m["cache_read_input_tokens"])),
		CacheCreation: int64(num(m["cache_creation_input_tokens"])),
	}
	if u.Input == 0 && u.Output == 0 && u.CacheRead == 0 && u.CacheCreation == 0 {
		return nil
	}
	if cc, _ := m["cache_creation"].(map[string]any); cc != nil {
		claudeSetSplit(u, int64(num(cc["ephemeral_5m_input_tokens"])), int64(num(cc["ephemeral_1h_input_tokens"])))
	}
	if d, _ := m["output_tokens_details"].(map[string]any); d != nil {
		u.Reasoning = int64(num(d["thinking_tokens"]))
	}
	u.Model = str(m["model"])
	return u
}

// claudeSetSplit sets the cache lifetime split of u. The sum stays at most
// CacheCreation.
func claudeSetSplit(u *Usage, m5, h1 int64) {
	u.CacheCreation1h = max(min(h1, u.CacheCreation), 0)
	u.CacheCreation5m = max(min(m5, u.CacheCreation-u.CacheCreation1h), 0)
}

// claudeModelUsage reads a modelUsage object: the usage of each model. It
// returns nil when v is not an object.
func claudeModelUsage(v any) map[string]Usage {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]Usage, len(m))
	for model, raw := range m {
		mu, _ := raw.(map[string]any)
		if mu == nil {
			continue
		}
		out[model] = Usage{
			Input:           int64(num(mu["inputTokens"])),
			Output:          int64(num(mu["outputTokens"])),
			CacheRead:       int64(num(mu["cacheReadInputTokens"])),
			CacheCreation:   int64(num(mu["cacheCreationInputTokens"])),
			CacheCreation5m: int64(num(mu["cacheCreationEphemeral5mInputTokens"])),
			CacheCreation1h: int64(num(mu["cacheCreationEphemeral1hInputTokens"])),
			Reasoning:       int64(num(mu["thinkingTokens"])),
			Model:           model,
			CostUSD:         num(mu["costUSD"]),
		}
	}
	return out
}

// turnModels gives the usage of each model for the turn that a result ends.
// since is the change that the CLI reports. Without it, the change is the
// totals minus the last totals; a counter that goes down starts a new count,
// so the new totals are the change. With baseline, the totals only become
// the base. It also gives the cache split of the messages of the turn, and
// clears the turn state. Call with p.mu held.
func (p *claudeProtocol) turnModels(totals, since map[string]Usage, baseline bool) ([]Usage, Usage) {
	var msgSplit Usage
	for _, u := range p.turnMsgs {
		msgSplit.CacheCreation5m += u.CacheCreation5m
		msgSplit.CacheCreation1h += u.CacheCreation1h
	}
	var turn map[string]Usage
	switch {
	case since != nil:
		turn = since
		for model, u := range p.pendingSince {
			turn[model] = claudeUsageAdd(turn[model], u)
		}
	case totals != nil && !baseline:
		turn = make(map[string]Usage, len(totals))
		for model, t := range totals {
			d := t
			if prev, ok := p.modelTotals[model]; ok && !claudeUsageBelow(t, prev) {
				d = claudeUsageSub(t, prev)
			}
			turn[model] = d
		}
	}
	if totals != nil {
		p.modelTotals = totals
	}
	out := make([]Usage, 0, len(turn))
	for model, u := range turn {
		if u.Input == 0 && u.Output == 0 && u.CacheRead == 0 && u.CacheCreation == 0 {
			continue
		}
		if u.CacheCreation5m+u.CacheCreation1h == 0 {
			var m5, h1 int64
			for _, msg := range p.turnMsgs {
				if msg.Model == model {
					m5 += msg.CacheCreation5m
					h1 += msg.CacheCreation1h
				}
			}
			claudeSetSplit(&u, m5, h1)
		}
		u.Model = model
		out = append(out, u)
	}
	clear(p.turnMsgs)
	clear(p.pendingSince)
	if len(out) == 0 {
		return nil, msgSplit
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out, msgSplit
}

// claudeSumModels adds the counters of the models of one turn. Its model is
// the init model when it is in the list, else the model with the most output.
func claudeSumModels(models []Usage, initModel string) Usage {
	var sum Usage
	top := models[0]
	for _, u := range models {
		sum = claudeUsageAdd(sum, u)
		if u.Output > top.Output {
			top = u
		}
	}
	sum.Model = top.Model
	for _, u := range models {
		if u.Model == initModel {
			sum.Model = initModel
		}
	}
	return sum
}

func claudeUsageAdd(a, b Usage) Usage {
	a.Input += b.Input
	a.Output += b.Output
	a.CacheRead += b.CacheRead
	a.CacheCreation += b.CacheCreation
	a.CacheCreation5m += b.CacheCreation5m
	a.CacheCreation1h += b.CacheCreation1h
	a.Reasoning += b.Reasoning
	a.CostUSD += b.CostUSD
	a.Model = cmp.Or(a.Model, b.Model)
	return a
}

func claudeUsageSub(a, b Usage) Usage {
	a.Input -= b.Input
	a.Output -= b.Output
	a.CacheRead -= b.CacheRead
	a.CacheCreation -= b.CacheCreation
	a.CacheCreation5m -= b.CacheCreation5m
	a.CacheCreation1h -= b.CacheCreation1h
	a.Reasoning -= b.Reasoning
	a.CostUSD -= b.CostUSD
	return a
}

// claudeUsageBelow reports whether a counter of a is below the same counter
// of b.
func claudeUsageBelow(a, b Usage) bool {
	return a.Input < b.Input || a.Output < b.Output || a.CacheRead < b.CacheRead ||
		a.CacheCreation < b.CacheCreation || a.CacheCreation5m < b.CacheCreation5m ||
		a.CacheCreation1h < b.CacheCreation1h || a.Reasoning < b.Reasoning || a.CostUSD < b.CostUSD
}

func num(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case json.Number:
		f, _ := t.Float64()
		return f
	}
	return 0
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// flattenContent renders a tool_result content value (a string or a block
// list).
func flattenContent(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var parts []string
		for _, item := range t {
			if b, ok := item.(map[string]any); ok {
				if s := str(b["text"]); s != "" {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// ensure the Claude session has the optional capabilities.
var (
	_ ModelLister    = claudeDriver{}
	_ LimitsReader   = claudeDriver{}
	_ SessionLimits  = (*claudeSession)(nil)
	_ AccountReader  = claudeDriver{}
	_ SessionAccount = (*claudeSession)(nil)
	_ ModelSetter    = (*claudeSession)(nil)
	_ SessionModels  = (*claudeSession)(nil)
	_ Steerer        = (*claudeSession)(nil)
)
