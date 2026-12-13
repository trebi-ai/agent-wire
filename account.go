package agentwire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"time"

	"github.com/trebi-ai/agent-wire/internal/wire"
)

// limitsProbeTimeout bounds a limits probe without a live session.
const limitsProbeTimeout = 15 * time.Second

// ErrLimitsUnavailable reports that the harness can read plan limits, but
// this login gets no numbers on request, for example a saved key.
var ErrLimitsUnavailable = wire.ErrLimitsUnavailable

// LoginKind is the type of login that an account uses.
type LoginKind string

const (
	// LoginSubscription is a vendor login with a plan, for example a browser login.
	LoginSubscription LoginKind = "subscription"
	// LoginAPIKey is an API key.
	LoginAPIKey LoginKind = "api_key"
	// LoginToken is a saved login token, for example CLAUDE_CODE_OAUTH_TOKEN.
	LoginToken LoginKind = "token"
	// LoginUnknown means that the library cannot tell the login type.
	LoginUnknown LoginKind = "unknown"
)

// Account is the vendor account behind a harness login, with its plan and
// limits.
type Account struct {
	// ID is a hash of the vendor account id or of the login token:
	// "<harness>-<20 hex>". It never contains the email or the token. It is
	// empty when not known.
	ID string
	// Harness is the harness that the caller asked for.
	Harness Harness
	Login   LoginKind
	// Plan is the vendor plan name, for example "pro". Empty when not known.
	Plan string
	// Limits is nil when the login gets no limit numbers.
	Limits *Limits
	// ReadAt is the UTC time of the read.
	ReadAt time.Time
}

// SessionAccount is the optional session capability that reads the account
// through the live session. It starts no second process. It returns
// ErrUnsupported or a transport error.
type SessionAccount interface {
	ReadAccount(ctx context.Context) (Account, error)
}

// AccountReader is the optional driver capability that reads the account
// without a live session.
type AccountReader interface {
	ReadAccount(ctx context.Context, q ModelQuery) (Account, error)
}

// Account reads the account of one harness login. It starts a short-lived
// child and never caches. Claude, Codex, grok and omp read an account. A
// driver with only the deprecated LimitsReader gives an account with an
// unknown login. Other harnesses return ErrUnsupported. A login with no limit
// numbers gives nil Limits, not an error.
func (rt *Runtime) Account(ctx context.Context, h Harness, q ModelQuery) (Account, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	d, ok := rt.Driver(h)
	if !ok {
		return Account{}, fmt.Errorf("agentwire: no driver for harness %q", h)
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limitsProbeTimeout)
		defer cancel()
	}
	var (
		a   Account
		err error
	)
	switch r := d.(type) {
	case AccountReader:
		a, err = r.ReadAccount(ctx, q)
	case LimitsReader:
		a = newLoginFacts(h, q.launchEnv(h)).tokenAccount()
		err = a.setLimits(r.ReadLimits(ctx, q))
	default:
		return Account{}, fmt.Errorf("%w: %s reads no account", ErrUnsupported, h)
	}
	if errors.Is(err, ErrLimitsUnavailable) {
		a.Limits, err = nil, nil
	}
	if err != nil {
		return Account{}, err
	}
	a.Harness = h
	if a.ReadAt.IsZero() {
		a.ReadAt = time.Now().UTC()
	}
	return a, nil
}

// setLimits takes the result of a limits read and sets the read time. A
// login with no limit numbers keeps nil Limits and gives no error. The plan
// of the read fills an empty Plan in both cases.
func (a *Account) setLimits(l Limits, err error) error {
	a.ReadAt = time.Now().UTC()
	if a.Plan == "" {
		a.Plan = l.Plan
	}
	switch {
	case err == nil:
		a.Limits = &l
	case errors.Is(err, ErrLimitsUnavailable):
		a.Limits = nil
	default:
		return err
	}
	return nil
}

// accountEnvKey is one env key that holds a login token or a key.
type accountEnvKey struct {
	key   string
	login LoginKind
}

// accountEnvKeys are the token keys of each harness, in the order of the
// vendor: the first key with a value is the login.
var accountEnvKeys = map[Harness][]accountEnvKey{
	Claude: {
		{"ANTHROPIC_AUTH_TOKEN", LoginAPIKey},
		{"ANTHROPIC_API_KEY", LoginAPIKey},
		{"CLAUDE_CODE_OAUTH_TOKEN", LoginToken},
	},
	Codex: {{"OPENAI_API_KEY", LoginAPIKey}},
	Grok:  {{"XAI_API_KEY", LoginAPIKey}},
}

// TokenAccount gives the account of the login token in env: the first token
// key of h with a value. The ID is a hash of the token. A product that puts a
// token into a session env gets the same ID. It returns false when env has
// no token for h. It never returns or keeps the token.
func TokenAccount(h Harness, env map[string]string) (Account, bool) {
	for _, k := range accountEnvKeys[h] {
		if v := env[k.key]; v != "" {
			return Account{ID: tokenAccountID(h, v), Harness: h, Login: k.login}, true
		}
	}
	return Account{}, false
}

// The hash domains keep a vendor id and a token apart.
const (
	accountVendorDomain = "agentwire/account/v1/vendor"
	accountTokenDomain  = "agentwire/account/v1/token"
)

// vendorAccountID is the ID of a vendor account id, made of parts.
func vendorAccountID(h Harness, parts ...string) string {
	return accountID(accountVendorDomain, h, parts...)
}

// tokenAccountID is the ID of a login token or a key.
func tokenAccountID(h Harness, value string) string {
	return accountID(accountTokenDomain, h, value)
}

// accountID hashes the domain, the harness and the parts, each ended by a
// zero byte, and keeps the first 20 hex chars.
func accountID(domain string, h Harness, parts ...string) string {
	sum := sha256.New()
	for _, p := range append([]string{domain, string(h)}, parts...) {
		sum.Write([]byte(p))
		sum.Write([]byte{0})
	}
	return string(h) + "-" + hex.EncodeToString(sum.Sum(nil))[:20]
}

// loginFacts are the login facts of one launch: the vendor config dir and
// the token account of the env. They never hold a token value.
type loginFacts struct {
	harness Harness
	// dir is the config dir that the env sets. Empty means the vendor default.
	dir      string
	token    Account
	hasToken bool
}

// newLoginFacts reads the facts of a launch env. A key in env wins over the
// process env, as in the child.
func newLoginFacts(h Harness, env map[string]string) loginFacts {
	lookup := func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		return os.Getenv(k)
	}
	f := loginFacts{harness: h}
	if keys := authTable[h].homeEnv; len(keys) > 0 {
		f.dir = lookup(keys[0])
	}
	tokens := map[string]string{}
	for _, k := range accountEnvKeys[h] {
		tokens[k.key] = lookup(k.key)
	}
	f.token, f.hasToken = TokenAccount(h, tokens)
	return f
}

// home is the config dir: the dir of the env, else the vendor default.
func (f loginFacts) home() string {
	if f.dir != "" {
		return f.dir
	}
	return DefaultHome(f.harness)
}

// tokenAccount is the account of the env token. With no token, the ID is
// empty and the login is unknown.
func (f loginFacts) tokenAccount() Account {
	if f.hasToken {
		return f.token
	}
	return Account{Harness: f.harness, Login: LoginUnknown}
}

// launchEnv is the env of a launch for q: q.Env, then the config dir of
// q.Home on top, in the order of Runtime.prepare.
func (q ModelQuery) launchEnv(h Harness) map[string]string {
	env := maps.Clone(q.Env)
	if env == nil {
		env = map[string]string{}
	}
	maps.Copy(env, homeEnv(h, q.Home))
	return env
}

// SessionLimits is the optional session capability that reads the plan
// limits through the live session. It uses the same account and starts no
// second process. It returns ErrUnsupported, ErrLimitsUnavailable, or a
// transport error.
//
// Deprecated: use SessionAccount.
type SessionLimits interface {
	ReadLimits(ctx context.Context) (Limits, error)
}

// LimitsReader is the optional driver capability that reads the plan limits
// of the account without a live session.
//
// Deprecated: use AccountReader.
type LimitsReader interface {
	ReadLimits(ctx context.Context, q ModelQuery) (Limits, error)
}

// Limits reads the plan limits of one harness account. It starts a
// short-lived child and never caches. Claude, Codex, grok and omp read
// limits. Other harnesses return ErrUnsupported. A login with no limit data returns
// ErrLimitsUnavailable.
//
// Deprecated: use Runtime.Account.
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
