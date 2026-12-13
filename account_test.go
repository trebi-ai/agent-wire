package agentwire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/trebi-ai/agent-wire/internal/wire"
)

// This file tests the account readers: the IDs, the token accounts, the
// Runtime.Account fallback, each vendor reader, and the fake driver.

// acTestNoTokens blanks the token keys of h, so a token in the process env
// of the test does not change the login.
func acTestNoTokens(h Harness, env map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range accountEnvKeys[h] {
		out[k.key] = ""
	}
	for k, v := range env {
		out[k] = v
	}
	return out
}

// acTestHome makes a config dir with one fixture copied to name.
func acTestHome(t *testing.T, fixture, name string) string {
	t.Helper()
	dir := t.TempDir()
	if fixture == "" {
		return dir
	}
	b, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

var acTestIDPattern = regexp.MustCompile(`^[a-z]+-[0-9a-f]{20}$`)

func TestTokenAccount(t *testing.T) {
	t.Parallel()
	const token = "sk-test-secret-value"
	cases := []struct {
		name      string
		h         Harness
		env       map[string]string
		wantOK    bool
		wantLogin LoginKind
		wantValue string
	}{
		{name: "claude oauth token", h: Claude, env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": token}, wantOK: true, wantLogin: LoginToken, wantValue: token},
		{name: "claude api key", h: Claude, env: map[string]string{"ANTHROPIC_API_KEY": token}, wantOK: true, wantLogin: LoginAPIKey, wantValue: token},
		{name: "claude order", h: Claude, env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "tok-b", "ANTHROPIC_API_KEY": "tok-a", "ANTHROPIC_AUTH_TOKEN": "tok-c"}, wantOK: true, wantLogin: LoginAPIKey, wantValue: "tok-c"},
		{name: "claude key before token", h: Claude, env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "tok-b", "ANTHROPIC_API_KEY": "tok-a"}, wantOK: true, wantLogin: LoginAPIKey, wantValue: "tok-a"},
		{name: "empty value skipped", h: Claude, env: map[string]string{"ANTHROPIC_API_KEY": "", "CLAUDE_CODE_OAUTH_TOKEN": token}, wantOK: true, wantLogin: LoginToken, wantValue: token},
		{name: "codex key", h: Codex, env: map[string]string{"OPENAI_API_KEY": token}, wantOK: true, wantLogin: LoginAPIKey, wantValue: token},
		{name: "grok key", h: Grok, env: map[string]string{"XAI_API_KEY": token}, wantOK: true, wantLogin: LoginAPIKey, wantValue: token},
		{name: "no key", h: Claude, env: map[string]string{"OPENAI_API_KEY": token}},
		{name: "no keys for harness", h: Cursor, env: map[string]string{"CURSOR_API_KEY": token}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := TokenAccount(tc.h, tc.env)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				if got != (Account{}) {
					t.Fatalf("account = %+v, want zero", got)
				}
				return
			}
			if got.Login != tc.wantLogin || got.Harness != tc.h || got.ID != tokenAccountID(tc.h, tc.wantValue) {
				t.Fatalf("account = %+v", got)
			}
			if !acTestIDPattern.MatchString(got.ID) || !strings.HasPrefix(got.ID, string(tc.h)+"-") || strings.Contains(got.ID, tc.wantValue) {
				t.Fatalf("id = %q", got.ID)
			}
			again, _ := TokenAccount(tc.h, tc.env)
			if again.ID != got.ID {
				t.Fatalf("second id = %q, want %q", again.ID, got.ID)
			}
		})
	}
	if tokenAccountID(Claude, token) == tokenAccountID(Codex, token) {
		t.Fatal("two harnesses give the same id")
	}
}

func TestVendorAndTokenIDsDiffer(t *testing.T) {
	t.Parallel()
	if vendorAccountID(Codex, "same") == tokenAccountID(Codex, "same") {
		t.Fatal("a vendor id and a token give the same id")
	}
	if vendorAccountID(Claude, "ab", "c") == vendorAccountID(Claude, "a", "bc") {
		t.Fatal("the parts are not kept apart")
	}
	if got := vendorAccountID(Fake, "fake"); got != FakeAccountID {
		t.Fatalf("FakeAccountID = %q, want %q", FakeAccountID, got)
	}
}

func TestRuntimeAccountUnsupported(t *testing.T) {
	t.Parallel()
	rt := New(Options{})
	if _, err := rt.Account(context.Background(), Cursor, ModelQuery{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("cursor: %v", err)
	}
	_, err := rt.Account(context.Background(), Harness("nobody"), ModelQuery{})
	if err == nil || !strings.Contains(err.Error(), "no driver for harness") {
		t.Fatalf("unknown harness: %v", err)
	}
}

// acTestLimitsDriver has only the old LimitsReader. It sends the deadline of
// each read to deadline.
type acTestLimitsDriver struct {
	limits   Limits
	err      error
	deadline chan time.Duration
}

func (acTestLimitsDriver) Name() string { return "acctest" }

func (acTestLimitsDriver) Start(context.Context, StartRequest) (Session, error) {
	return nil, ErrUnsupported
}

func (acTestLimitsDriver) Resume(context.Context, StartRequest) (Session, error) {
	return nil, ErrUnsupported
}

func (d acTestLimitsDriver) ReadLimits(ctx context.Context, _ ModelQuery) (Limits, error) {
	if d.deadline != nil {
		at, ok := ctx.Deadline()
		if !ok {
			d.deadline <- -1
		} else {
			d.deadline <- time.Until(at)
		}
	}
	return d.limits, d.err
}

func TestRuntimeAccountLimitsReaderFallback(t *testing.T) {
	t.Parallel()
	h := Harness("acctest")
	l := Limits{Plan: "team", Windows: []LimitWindow{{Key: WindowWeekly, Minutes: 10080, UsedPercent: 12}}}
	cases := []struct {
		name       string
		d          acTestLimitsDriver
		wantLimits bool
		wantErr    bool
	}{
		{name: "limits", d: acTestLimitsDriver{limits: l}, wantLimits: true},
		{name: "unavailable", d: acTestLimitsDriver{limits: Limits{Plan: "team"}, err: ErrLimitsUnavailable}},
		{name: "error", d: acTestLimitsDriver{err: errors.New("down")}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt := New(Options{})
			rt.SetDriver(h, tc.d)
			got, err := rt.Account(context.Background(), h, ModelQuery{})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("account = %+v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != "" || got.Harness != h || got.Login != LoginUnknown || got.Plan != "team" || got.ReadAt.IsZero() {
				t.Fatalf("account = %+v", got)
			}
			if (got.Limits != nil) != tc.wantLimits {
				t.Fatalf("limits = %+v, want limits %v", got.Limits, tc.wantLimits)
			}
			if tc.wantLimits && len(got.Limits.Windows) != 1 {
				t.Fatalf("windows = %+v", got.Limits.Windows)
			}
		})
	}
}

func TestRuntimeAccountDeadline(t *testing.T) {
	t.Parallel()
	h := Harness("acctest")
	deadline := make(chan time.Duration, 1)
	rt := New(Options{})
	rt.SetDriver(h, acTestLimitsDriver{deadline: deadline})
	if _, err := rt.Account(context.Background(), h, ModelQuery{}); err != nil {
		t.Fatal(err)
	}
	if d := <-deadline; d <= 0 || d > limitsProbeTimeout {
		t.Fatalf("deadline in %v, want (0, %v]", d, limitsProbeTimeout)
	}
}

func TestClaudeAccountID(t *testing.T) {
	t.Parallel()
	home := acTestHome(t, "claude/claude_json_oauth.json", ".claude.json")
	want := vendorAccountID(Claude, "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", "11111111-2222-4333-8444-555555555555")
	read := func(q ModelQuery) Account {
		q.Env = acTestNoTokens(Claude, q.Env)
		return newLoginFacts(Claude, q.launchEnv(Claude)).claudeAccount()
	}

	for name, q := range map[string]ModelQuery{
		"home":       {Home: home},
		"config dir": {Env: map[string]string{"CLAUDE_CONFIG_DIR": home}},
		"home wins":  {Home: home, Env: map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()}},
	} {
		if got := read(q); got.ID != want || got.Login != LoginSubscription || got.Harness != Claude {
			t.Fatalf("%s: account = %+v, want id %s", name, got, want)
		}
	}
	if strings.Contains(want, "example.com") || !acTestIDPattern.MatchString(want) {
		t.Fatalf("id = %q", want)
	}

	write := func(t *testing.T, org, account, email string) string {
		dir := t.TempDir()
		b, _ := json.Marshal(map[string]any{"oauthAccount": map[string]any{
			"organizationUuid": org, "accountUuid": account, "emailAddress": email,
		}})
		if err := os.WriteFile(filepath.Join(dir, ".claude.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	base := read(ModelQuery{Home: write(t, "org-1", "acct-1", "a@example.com")}).ID
	if got := read(ModelQuery{Home: write(t, "org-1", "acct-1", "b@example.com")}).ID; got != base {
		t.Fatalf("a new email gives id %q, want %q", got, base)
	}
	if got := read(ModelQuery{Home: write(t, "org-2", "acct-1", "a@example.com")}).ID; got == base {
		t.Fatal("a new organization gives the same id")
	}
	if got := read(ModelQuery{Home: t.TempDir()}); got.ID != "" || got.Login != LoginUnknown {
		t.Fatalf("no file: account = %+v", got)
	}
}

func TestClaudeReadAccount(t *testing.T) {
	t.Parallel()
	home := acTestHome(t, "claude/claude_json_oauth.json", ".claude.json")
	fileID := vendorAccountID(Claude, "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", "11111111-2222-4333-8444-555555555555")
	tokenID := tokenAccountID(Claude, "sk-ant-oat-test")
	cases := []struct {
		name       string
		usage      string
		env        map[string]string
		wantID     string
		wantLogin  LoginKind
		wantPlan   string
		wantLimits int
	}{
		{name: "subscription", usage: "get_usage_subscription.json", wantID: fileID, wantLogin: LoginSubscription, wantPlan: "pro", wantLimits: 2},
		{name: "saved key", usage: "get_usage_key.json", wantID: fileID, wantLogin: LoginSubscription, wantLimits: -1},
		{name: "token env", usage: "get_usage_key.json", env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "sk-ant-oat-test"}, wantID: tokenID, wantLogin: LoginToken, wantLimits: -1},
		{name: "unknown subtype", usage: "error:Unsupported control request subtype: get_usage", wantID: fileID, wantLogin: LoginSubscription, wantLimits: -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			bin, _ := lmTestClaudeScript(t, tc.usage)
			got, err := New(Options{}).Account(ctx, Claude, ModelQuery{Binary: bin, Home: home, Env: acTestNoTokens(Claude, tc.env)})
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tc.wantID || got.Login != tc.wantLogin || got.Plan != tc.wantPlan || got.Harness != Claude || got.ReadAt.IsZero() {
				t.Fatalf("account = %+v", got)
			}
			switch {
			case tc.wantLimits < 0 && got.Limits != nil:
				t.Fatalf("limits = %+v, want nil", got.Limits)
			case tc.wantLimits >= 0 && (got.Limits == nil || len(got.Limits.Windows) != tc.wantLimits):
				t.Fatalf("limits = %+v, want %d windows", got.Limits, tc.wantLimits)
			}
		})
	}
	t.Run("other control error", func(t *testing.T) {
		t.Parallel()
		bin, _ := lmTestClaudeScript(t, "error:backend down")
		if _, err := New(Options{}).Account(context.Background(), Claude, ModelQuery{Binary: bin, Home: home}); err == nil {
			t.Fatal("no error")
		}
	})
}

func TestClaudeSessionReadAccount(t *testing.T) {
	t.Parallel()
	home := acTestHome(t, "claude/claude_json_oauth.json", ".claude.json")
	fileID := vendorAccountID(Claude, "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", "11111111-2222-4333-8444-555555555555")
	cases := []struct {
		name     string
		initFile string
		env      map[string]string
		wantID   string
		wantErr  error
	}{
		{name: "with capability", initFile: "initialize_capabilities.json", wantID: fileID},
		{name: "token env", initFile: "initialize_capabilities.json", env: map[string]string{"ANTHROPIC_API_KEY": "sk-test"}, wantID: tokenAccountID(Claude, "sk-test")},
		{name: "without capability", initFile: "../models/claude_initialize.json", wantErr: ErrUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seen := make(chan map[string]any, 1)
			peer := coaTestNewPeer(t, lmTestClaudeLimitsPeer(t, tc.initFile, seen))
			proto := newClaudeProtocol(coaTestRuntime(), PermissionPolicy{})
			ws := wire.NewMemorySession("claude", proto, peer.inW, peer.out, context.Background(), wire.Config{})
			env := acTestNoTokens(Claude, tc.env)
			env["CLAUDE_CONFIG_DIR"] = home
			var s SessionAccount = &claudeSession{Session: ws, p: proto, login: newLoginFacts(Claude, env)}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got, err := s.ReadAccount(ctx)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if req := <-seen; req["detached"] != true {
				t.Fatalf("request = %v", req)
			}
			if got.ID != tc.wantID || got.Plan != "pro" || got.Limits == nil || len(got.Limits.Windows) != 1 {
				t.Fatalf("account = %+v", got)
			}
		})
	}
}

func TestCodexReadAccount(t *testing.T) {
	t.Parallel()
	home := acTestHome(t, "codex/auth_chatgpt.json", "auth.json")
	fileID := vendorAccountID(Codex, "99999999-8888-4777-8666-555555555555")
	keyHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(keyHome, "auth.json"), []byte(`{"OPENAI_API_KEY":"sk-file-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		account    string
		limits     string
		home       string
		env        map[string]string
		wantID     string
		wantLogin  LoginKind
		wantPlan   string
		wantLimits bool
	}{
		{name: "chatgpt", account: "account_read_chatgpt.json", limits: "rate_limits.json", home: home, wantID: fileID, wantLogin: LoginSubscription, wantPlan: "plus", wantLimits: true},
		{name: "no account read", account: "error", limits: "rate_limits.json", home: home, wantID: fileID, wantLogin: LoginSubscription, wantPlan: "plus", wantLimits: true},
		{name: "rate limit error", account: "account_read_chatgpt.json", limits: "error", home: home, wantID: fileID, wantLogin: LoginSubscription, wantPlan: "plus"},
		{name: "api key in file", account: "account_read_apikey.json", limits: "error", home: keyHome, wantID: tokenAccountID(Codex, "sk-file-key"), wantLogin: LoginAPIKey},
		{name: "api key in env", account: "account_read_apikey.json", limits: "error", home: keyHome, env: map[string]string{"OPENAI_API_KEY": "sk-env-key"}, wantID: tokenAccountID(Codex, "sk-env-key"), wantLogin: LoginAPIKey},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			bin := lmTestCodexScript(t, tc.account, tc.limits)
			got, err := New(Options{}).Account(ctx, Codex, ModelQuery{Binary: bin, Home: tc.home, Env: acTestNoTokens(Codex, tc.env)})
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tc.wantID || got.Login != tc.wantLogin || got.Plan != tc.wantPlan || got.Harness != Codex {
				t.Fatalf("account = %+v, want id %s", got, tc.wantID)
			}
			if (got.Limits != nil) != tc.wantLimits {
				t.Fatalf("limits = %+v, want limits %v", got.Limits, tc.wantLimits)
			}
		})
	}
}

func TestCodexAccountReply(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw       string
		wantLogin LoginKind
		wantPlan  string
		wantID    string
	}{
		{raw: `{"account":{"type":"chatgpt","email":"a@example.com","planType":"pro"},"requiresOpenaiAuth":true}`, wantLogin: LoginSubscription, wantPlan: "pro"},
		{raw: `{"account":{"type":"chatgpt","planType":"unknown"},"workspaceRouting":{"chatgptAccountId":"ws-1"}}`, wantLogin: LoginSubscription, wantID: "ws-1"},
		{raw: `{"account":{"type":"apiKey"}}`, wantLogin: LoginAPIKey},
		{raw: `{"account":{"type":"amazonBedrock"}}`, wantLogin: LoginUnknown},
		{raw: `{"account":null,"requiresOpenaiAuth":false}`, wantLogin: LoginUnknown},
		{raw: `not json`, wantLogin: LoginUnknown},
	}
	for _, tc := range cases {
		login, plan, id := codexAccount(json.RawMessage(tc.raw))
		if login != tc.wantLogin || plan != tc.wantPlan || id != tc.wantID {
			t.Fatalf("%s: got %s %q %q", tc.raw, login, plan, id)
		}
	}
}

func TestCodexSessionReadAccount(t *testing.T) {
	t.Parallel()
	home := acTestHome(t, "codex/auth_chatgpt.json", "auth.json")
	reply := func(t *testing.T, name string) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(lmTestCodexFixture(t, name), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	cases := []struct {
		name      string
		account   string
		wantID    string
		wantLogin LoginKind
	}{
		{name: "chatgpt", account: "account_read_chatgpt.json", wantID: vendorAccountID(Codex, "99999999-8888-4777-8666-555555555555"), wantLogin: LoginSubscription},
		{name: "rpc error", account: "error", wantID: vendorAccountID(Codex, "99999999-8888-4777-8666-555555555555"), wantLogin: LoginSubscription},
		{name: "api key", account: "account_read_apikey.json", wantLogin: LoginAPIKey},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, ws, proto := coaTestStartCodex(t, StartRequest{}, func(p *coaTestPeer, m coaTestFrame) {
				switch m.method() {
				case "account/read":
					if tc.account == "error" {
						p.replyErr(m.m["id"], -32601, "method not found")
						return
					}
					p.reply(m.m["id"], reply(t, tc.account))
				case "account/rateLimits/read":
					p.reply(m.m["id"], coaTestCodexLimits())
				default:
					coaTestCodexHandshake(p, m)
				}
			})
			coaTestWatch(t, ws.Events()).next(EventInit)
			env := acTestNoTokens(Codex, map[string]string{"CODEX_HOME": home})
			var s SessionAccount = &codexSession{Session: ws, p: proto, login: newLoginFacts(Codex, env)}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got, err := s.ReadAccount(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tc.wantID || got.Login != tc.wantLogin || got.Plan != "plus" || got.Limits == nil || len(got.Limits.Windows) != 2 {
				t.Fatalf("account = %+v", got)
			}
		})
	}
}

// lmTestCodexFixture reads one file under testdata/codex.
func lmTestCodexFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "codex", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// acTestGrokScript writes a grok stub that answers initialize and the
// billing request with the fixture.
func acTestGrokScript(t *testing.T) string {
	t.Helper()
	rtTestSkipWithoutShell(t)
	billing, err := filepath.Abs(filepath.Join("testdata", "acp", "grok", "billing.json"))
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed 's/.*"id":\([^,}]*\).*/\1/')
  case "$line" in
  *'"initialize"'*) printf '{"jsonrpc":"2.0","id":%%s,"result":{"protocolVersion":1}}\n' "$id";;
  *'"_x.ai/billing"'*) printf '{"jsonrpc":"2.0","id":%%s,"result":%%s}\n' "$id" "$(tr -d '\n' < %q)";;
  esac
done
`, billing)
	bin := filepath.Join(t.TempDir(), "grok")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestGrokReadAccount(t *testing.T) {
	t.Parallel()
	home := acTestHome(t, "acp/grok/auth.json", "auth.json")
	fileID := vendorAccountID(Grok, "55555555-6666-4777-8888-999999999999", "00000000-1111-4222-8333-444444444444")
	cases := []struct {
		name      string
		env       map[string]string
		wantID    string
		wantLogin LoginKind
	}{
		{name: "login file", wantID: fileID, wantLogin: LoginSubscription},
		{name: "api key", env: map[string]string{"XAI_API_KEY": "xai-test"}, wantID: tokenAccountID(Grok, "xai-test"), wantLogin: LoginAPIKey},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			q := ModelQuery{Binary: acTestGrokScript(t), Home: home, Env: acTestNoTokens(Grok, tc.env)}
			got, err := New(Options{}).Account(ctx, Grok, q)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tc.wantID || got.Login != tc.wantLogin || got.Plan != "X Premium+" || got.Limits == nil || len(got.Limits.Windows) != 1 {
				t.Fatalf("account = %+v", got)
			}
		})
	}

	t.Run("session", func(t *testing.T) {
		t.Parallel()
		var billing map[string]any
		if err := json.Unmarshal(alTestFixture(t, "grok/billing.json"), &billing); err != nil {
			t.Fatal(err)
		}
		start := func(kind acpKind) *acpSession {
			_, ws, proto := coaTestStartACP(t, kind, StartRequest{}, func(p *coaTestPeer, f coaTestFrame) {
				if f.method() == grokBillingMethod {
					p.reply(f.m["id"], billing)
					return
				}
				coaTestACPAgent(p, f)
			})
			env := acTestNoTokens(Grok, map[string]string{"GROK_HOME": home})
			return &acpSession{Session: ws, p: proto, login: newLoginFacts(kind.harness(), env)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		got, err := start(acpGrok).ReadAccount(ctx)
		if err != nil || got.ID != fileID || got.Plan != "X Premium+" || got.Limits == nil {
			t.Fatalf("account = %+v, %v", got, err)
		}
		if _, err := start(acpOMP).ReadAccount(ctx); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("omp session: %v", err)
		}
	})
}

func TestOMPReadAccount(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := New(Options{}).Account(ctx, OMP, ModelQuery{Binary: alTestOMPScript(t)})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "" || got.Login != LoginUnknown || got.Plan != "OpenCode Go" || got.Limits == nil || len(got.Limits.Windows) != 3 {
		t.Fatalf("account = %+v", got)
	}
}

func TestFakeAccount(t *testing.T) {
	rtTestSkipWithoutShell(t)
	field := Account{ID: "fake-field", Login: LoginToken, Plan: "field"}
	legacy := Limits{Plan: "legacy", Windows: []LimitWindow{{Key: WindowWeekly, Minutes: 10080, UsedPercent: 5}}}
	cases := []struct {
		name       string
		field      *Account
		limits     *Limits
		processEnv map[string]string
		reqEnv     map[string]string
		wantID     string
		wantLogin  LoginKind
		wantPlan   string
		wantLimits bool
		wantErr    error
	}{
		{name: "field wins", field: &field, reqEnv: map[string]string{FakeAccountEnv: "unavailable"}, wantID: "fake-field", wantLogin: LoginToken, wantPlan: "field"},
		{name: "account env", reqEnv: map[string]string{FakeAccountEnv: `{"ID":"fake-env","Login":"subscription","Plan":"env"}`}, wantID: "fake-env", wantLogin: LoginSubscription, wantPlan: "env"},
		{name: "process account env", processEnv: map[string]string{FakeAccountEnv: `{"ID":"fake-proc","Login":"api_key"}`}, wantID: "fake-proc", wantLogin: LoginAPIKey},
		{name: "request env wins", processEnv: map[string]string{FakeAccountEnv: `{"ID":"fake-proc"}`}, reqEnv: map[string]string{FakeAccountEnv: `{"ID":"fake-req"}`}, wantID: "fake-req"},
		{name: "legacy field", limits: &legacy, wantID: FakeAccountID, wantLogin: LoginSubscription, wantPlan: "legacy", wantLimits: true},
		{name: "legacy env", processEnv: map[string]string{FakeLimitsEnv: `{"Plan":"old","Windows":[{"Key":"weekly","Minutes":10080,"UsedPercent":9}]}`}, wantID: FakeAccountID, wantLogin: LoginSubscription, wantPlan: "old", wantLimits: true},
		{name: "unavailable", reqEnv: map[string]string{FakeAccountEnv: "unavailable"}, wantID: FakeAccountID, wantLogin: LoginAPIKey},
		{name: "legacy unavailable", processEnv: map[string]string{FakeLimitsEnv: "unavailable"}, wantID: FakeAccountID, wantLogin: LoginAPIKey},
		{name: "nothing", wantErr: ErrUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(FakeAccountEnv, tc.processEnv[FakeAccountEnv])
			t.Setenv(FakeLimitsEnv, tc.processEnv[FakeLimitsEnv])
			check := func(where string, got Account, err error) {
				t.Helper()
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("%s: error = %v, want %v", where, err, tc.wantErr)
				}
				if tc.wantErr != nil {
					return
				}
				if got.ID != tc.wantID || got.Login != tc.wantLogin || got.Plan != tc.wantPlan || got.Harness != Fake || got.ReadAt.IsZero() {
					t.Fatalf("%s: account = %+v", where, got)
				}
				if (got.Limits != nil) != tc.wantLimits {
					t.Fatalf("%s: limits = %+v, want limits %v", where, got.Limits, tc.wantLimits)
				}
			}
			rt := New(Options{})
			rt.SetDriver(Fake, FakeDriver{Account: tc.field, Limits: tc.limits})
			got, err := rt.Account(context.Background(), Fake, ModelQuery{Env: tc.reqEnv})
			check("driver", got, err)

			sess, err := rt.Start(context.Background(), StartRequest{Harness: Fake, WorkingDir: t.TempDir(), Env: tc.reqEnv})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = sess.Close(context.Background()) })
			sa, ok := sess.(SessionAccount)
			if !ok {
				t.Fatalf("fake session %T is not a SessionAccount", sess)
			}
			got, err = sa.ReadAccount(context.Background())
			check("session", got, err)
		})
	}
}

func TestFeaturesAccount(t *testing.T) {
	t.Parallel()
	cases := []struct {
		h                       Harness
		account, sessionAccount bool
	}{
		{Claude, true, true},
		{Codex, true, true},
		{Grok, true, true},
		{Fake, true, true},
		{OMP, true, false},
		{Cursor, false, false},
		{Pi, false, false},
		{OpenCode, false, false},
		{Gemini, false, false},
		{Copilot, false, false},
		{Native, false, false},
	}
	for _, tc := range cases {
		f := featuresFor(tc.h)
		if f.Account != tc.account || f.SessionAccount != tc.sessionAccount {
			t.Fatalf("%s: Account %v SessionAccount %v, want %v %v", tc.h, f.Account, f.SessionAccount, tc.account, tc.sessionAccount)
		}
	}
}
