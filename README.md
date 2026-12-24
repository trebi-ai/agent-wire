# agentwire

Drive vendor coding-agent CLIs as child processes over their structured protocols, behind one Go event model.

agentwire spawns the vendor binary that is already on the machine and speaks the vendor's own wire protocol to it. It normalizes the conversation into one event stream: text, tool calls, permission requests, usage, results and exit. Five protocols are covered:

- Claude `stream-json` over stdin and stdout.
- Codex `app-server` JSON-RPC over stdin and stdout.
- OpenCode `serve` REST plus an SSE event stream, for 1.x and for the 2.x beta.
- ACP over stdin and stdout, for Copilot, Cursor, Gemini, omp and grok.
- pi RPC (NDJSON) over stdin and stdout.

The wire is Go-native. The official vendor SDKs are the reference implementation and the fixture oracle at build and test time only. They are never a runtime dependency. There is no Node, no sidecar and no vendored SDK.

The library knows vendors. It does not know consumers. Vendor flags, environment variables, config formats, protocol quirks and version floors live here. Homes such as `~/.trebi/harness`, lifecycle hooks, memory, secret environment, job semantics and UI text belong to the caller.

## No global state

Every cache, server pool, version record and crash ledger hangs off one `Runtime` value that the caller creates. Two runtimes in one process share nothing. No package-level mutable state exists.

## Harnesses

| Harness | Constant | Binary | Protocol |
|---|---|---|---|
| Claude Code | `agentwire.Claude` | `claude` | stream-json (NDJSON) over stdin and stdout |
| Codex | `agentwire.Codex` | `codex` | app-server JSON-RPC over stdin and stdout |
| OpenCode | `agentwire.OpenCode` | `opencode` | `serve` REST plus SSE; a 2.x binary uses the `/api` wire |
| OpenCode 2 (beta) | `agentwire.OpenCode2` | `opencode2` | `/api` REST plus SSE |
| pi | `agentwire.Pi` | `pi` | pi RPC (NDJSON) over stdin and stdout |
| Copilot | `agentwire.Copilot` | `copilot` | ACP over stdin and stdout |
| Cursor | `agentwire.Cursor` | `cursor-agent` | ACP over stdin and stdout |
| Gemini | `agentwire.Gemini` | `gemini` | ACP over stdin and stdout |
| omp | `agentwire.OMP` | `omp` | ACP over stdin and stdout (`omp acp`) |
| Grok | `agentwire.Grok` | `grok` | ACP over stdin and stdout (`grok agent --no-leader stdio`) |
| fake | `agentwire.Fake` | shell script | agentwire NDJSON, for tests |
| native | `agentwire.Native` | none (in process) | the `native` module: one provider stream per turn, registered with `Runtime.SetDriver` |

`Runtime.Detect` reports whether a binary is installed, its version, whether the version floor is met, and a best-effort login state. `native` has no binary: its driver implements `agentwire.Detector`, and the detection reports the credential state.

## The native module

`native` is a separate Go module (`github.com/trebi-ai/agent-wire/native`). It holds an in-process loop: it folds one provider stream per turn into message parts, runs tools, approvals, skills, an MCP session, and a summary compactor, and keeps one message log per session in a `FileStore`. Two provider modules give it a model: `native/provider/anthropic` and `native/provider/openai` (OpenAI-compatible endpoints, so Ollama, OpenRouter, vLLM, Groq, and LM Studio work through `base_url`). The root module stays provider-free. It links a pure-Go SQLite driver (`modernc.org/sqlite`) for the stored OpenCode session reader.

A consumer builds a `native.Config`, gets a driver with `native.NewDriver`, and registers it with `Runtime.SetDriver(agentwire.Native, drv)`. `Config.Credentials` resolves the key per session, `Config.ToolSetFuncs` opens consumer tools per session, and `Config.BeforeCall`/`AfterCall` carry quota bookkeeping.

## Getting started

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/trebi-ai/agent-wire"
)

func main() {
	ctx := context.Background()

	rt := agentwire.New(agentwire.Options{
		ClientName:    "myapp",
		ClientVersion: "1.0.0",
	})
	defer rt.Close(ctx)

	sess, err := rt.Start(ctx, agentwire.StartRequest{
		Harness:      agentwire.Claude,
		WorkingDir:   "/path/to/project",
		Instructions: "Read AGENTS.md before you edit anything.",
		Permissions:  agentwire.PermissionPolicy{Mode: agentwire.PermissionAsk},
		MCPServers: []agentwire.MCPServer{{
			Name:    "myapp",
			Command: "myapp",
			Args:    []string{"mcp"},
		}},
	})
	if err != nil {
		log.Fatalf("start: %v", err)
	}
	defer sess.Close(ctx)

	if err := sess.Prompt(ctx, agentwire.Prompt{Text: "Summarize this project."}); err != nil {
		log.Fatalf("prompt: %v", err)
	}

	for ev := range sess.Events() {
		switch ev.Type {
		case agentwire.EventAssistant:
			fmt.Print(ev.Text)
		case agentwire.EventPermission:
			// The policy answered everything it could. A human answers the rest.
			if err := sess.AnswerPermission(ctx, ev.Permission.ID, agentwire.Decision{Allow: true}); err != nil {
				log.Printf("answer: %v", err)
			}
		case agentwire.EventExit:
			fmt.Printf("\nsession ended: %s\n", ev.Error)
		}
	}
}
```

`Runtime.Resume` reopens a known session. `Runtime.Reconcile` kills children that a previous process left behind. `Runtime.Close` stops every session and shared server.

## Session rule

A consumer MUST drain `Session.Events()` until the channel closes, or call `Session.Close`. `EventExit` is always the last event, and it is delivered even after `Close`. A consumer that stops reading without closing leaks the framing goroutine.

## Token usage

`Result.Usage` is the exact usage of one turn. Add the `Result.Usage` of each turn for a session total. `Result.Models` gives the usage of the turn for each model, when the harness reports it. Each item has `Model` set, and the counters of the items add up to `Result.Usage`.

`EventUsage` is a live count. It is not in addition to `Result.Usage`. Its shape changes with the harness:

| Harness | `EventUsage` | `Result.Models` |
|---|---|---|
| Claude | three or more events for one model call. Keep the last event of each `MessageID` | from `model_usage_since_last_result`, else from the change of `modelUsage` |
| Codex | the thread total, with no `MessageID` | none |
| OpenCode, ACP | one copy of the turn usage | grok only, from `_meta.usage.modelUsage` |
| pi | one event for each message | none |

The fields of `Usage`:

- `Input`: the input that is not a cache read or a cache write, when the harness tells them apart.
- `Output`: all output, with the reasoning.
- `CacheRead` and `CacheCreation`: the cache reads and the cache writes.
- `CacheCreation5m` and `CacheCreation1h`: the part of `CacheCreation` with a 5-minute and a 1-hour cache lifetime. Their sum is at most `CacheCreation`. A cache write with no known lifetime stays only in `CacheCreation`. Claude reports the split.
- `Reasoning`: the part of `Output` that the model used for reasoning. It is not in addition to `Output`.
- `MessageID`: the vendor id of one model call. Events with the same `MessageID` are newer counts of the same call.
- `ParentToolUseID`: the `ToolEvent.ID` of the sub-agent tool call that made the model call. It is empty for the main agent. Claude shows the model calls of a sub-agent only when the sub-agent runs in the background.
- `CostUSD`: the cost as the harness reports it. The library computes no cost.

A Claude turn counts all model calls of the turn, also the calls that the stream does not show. A task notification result does not end the turn, and its tokens go into the next result.

## Stored sessions

`agentwire` also reads stored vendor session files, with one normalized event stream for sessions that ran outside the library:

```go
t, err := agentwire.FindTranscript(agentwire.Codex, "", sessionID)
// or: t, err := agentwire.TranscriptAt(agentwire.Codex, path)
// list: ts, err := agentwire.ListTranscripts(agentwire.Codex, "", since)

read, err := agentwire.ReadTranscript(ctx, t, cursor, agentwire.TranscriptOptions{Final: true, Text: false})
// keep read.Cursor as JSON and give it back on the next read
```

`FindTranscript` finds the session file of a vendor session id. `TranscriptAt` gives the transcript of a known file path, for example the transcript path of a hook. `ListTranscripts` lists the session files modified at or after `since`, main and sub-agent files, sorted by path. `ReadTranscript` reads from the caller's cursor and returns events in file order. The library keeps no state: the caller stores `TranscriptCursor` and gives it back unchanged. A cursor that the reader cannot use (an unknown state version or a file shorter than `Offset`) makes `Reset` true and reads from the start; the earlier events come again with the same IDs. `TranscriptAt` returns `ErrUnsupported` for OpenCode: a database path names no session.

The event model is the live one:

| Event | When | Fields |
|---|---|---|
| `EventInit` | once, at the session record | `SessionID` |
| `EventUser` | one for each human prompt; it starts turn n | `Turn`, `Text` with `Text` on |
| `EventAssistant` | one for each complete answer block, `Delta` false | `Text` with `Text` on |
| `EventTool` | one for each closed tool call | `Tool.ID`, `Name`, `Input`, `Kind`, `Command`, `Dir`, `Skill`, `File`, `Server` for MCP, `ServerTool`, `Status` (`completed`, `failed`, `cancelled`), `Paths` for edits, `ExitCode`; `Start` |
| `EventUsage` | one for each model call | `Usage` with the live rules (`Input` without the cache read, `Reasoning` a part of `Output`), `Model` set, `MessageID` unique across sessions; `Start` when known |
| `EventResult` | one for each ended turn | `Result.Usage` is the sum of the usage events of the turn, `Result.Subtype` is `success` or `interrupted` |

No `EventStatus`, `EventPermission` or `EventLimits` comes from a transcript. A tool has the live name and input form where the live driver has a rule; elsewhere it has the vendor tool name and the JSON arguments as `Input`. `TranscriptEvent.Start` is the start of a tool or model call and `Event.At` is the end.

Stored Codex usage differs from live Codex usage in one point: the reader gives one `EventUsage` for each model call with a `MessageID`, not the thread total.

A home of `""` uses `DefaultHome(h)`. The vendor home env overrides (`CODEX_HOME`, `PI_CODING_AGENT_DIR`) are not read; a caller with another home gives it as `home`. Codex rollouts (`~/.codex/sessions`), omp session files (`~/.omp/agent/sessions`), the OpenCode SQLite database and Claude transcripts (`~/.claude/projects`) have readers. Claude transcripts are `projects/*/<id>.jsonl`; a sub-agent is `projects/*/<parent>/subagents/agent-<id>.jsonl`, with `agent-<id>.meta.json` giving its agent type, task and model. A background task notification gives a second `EventTool` whose `Start` is the end of the preceding model answer and whose `SubAgent` marks a wait on a sub-agent. `TranscriptEvent.Refused` marks a tool call that the user refused.

OpenCode (`OpenCode`, `OpenCode2`) reads `<home>/opencode/opencode.db`, where the home is the XDG data folder: a home of `""` gives `~/.local/share`, and `XDG_DATA_HOME` is not read. The database is opened read-only (`mode=ro`, `query_only`) with a 5-second busy timeout, and without `immutable=1`, so the reader sees committed WAL rows while OpenCode writes. Both table layouts are read: the 1.x layout (`session`, `message`, `part`) and the 2.x layout (`session_v2`, `session_message`, `session_part`). Every session of the database has `Path` set to the database file, `Size` 0 and `ModTime` equal to the `time_updated` of its session row; a 2.x row has harness `OpenCode2` and a 1.x row has `OpenCode`. An unknown table layout or a missing required column gives `ErrTranscriptFormat`. The reader never reads the OpenCode account and credential tables, and it does not read the old 1.x JSON session files.

## Session use

Each tool call of each harness gives the same facts. `ToolEvent.Command` is the shell text of a shell call, and `ToolEvent.Dir` is its work folder. `ToolEvent.Skill` is the name of the skill that a skill tool call loads. `ToolEvent.File` is the file of a read. `ToolEvent.Server` and `ToolEvent.ServerTool` name the MCP server and its tool.

The harnesses do not report each fact in the same way:

| Harness | Skill | MCP server | Command |
| --- | --- | --- | --- |
| Claude | skill tool (exact) | from the tool name (exact) | shell tool text |
| Codex | `SKILL.md` read in a command (found) | given by the harness (exact) | command item text |
| OpenCode | skill tool (exact) | split from the tool name with the known server names (exact) | shell tool text |
| ACP | `SKILL.md` read with the read tool (found) | from the tool name where it has a known form (exact) | shell tool text |
| pi | `SKILL.md` read (found) | from the tool name where it has a known form (exact) | shell tool text |

`TranscriptEvent.Command` and `TranscriptEvent.Dir` are deprecated copies of `Event.Tool.Command` and `Event.Tool.Dir`. A later release removes them.

`exact` means that the harness reports the fact itself. `found` means that the library sees a sign of the fact. The signs are a `SKILL.md` read and a command name in shell text.

`SplitMCPTool(name, servers)` splits an MCP tool name into the server and the tool. It reads the Claude form `mcp__<server>__<tool>` with no help. With the names of the session servers, it also reads `<server>_<tool>` and `mcp_<server>_<tool>`. `ok` is false when no rule fits.

The package `shellcmd` finds the commands of a shell script. `shellcmd.Script(text).Uses(dir)` gives one `Use` for each command, in order, with duplicates. A `Use` has `Name`, `Path` (the word as typed, when it has a slash), `Dir`, and `Sub` (the word after the command, for example `state` in `acme state set`). `Script(text).Unwrap()` takes the text out of a shell wrapper, for example `/bin/zsh -lc "..."`. The root package imports neither `shellcmd` nor the shell parser.

The package `sessionuse` folds the events of one session into what the session used: the skills, the MCP servers and the commands. The events come from a live session or from a stored session.

```go
o := sessionuse.Options{
	UserHome:   home,
	Dir:        cwd,
	Skills:     []agentwire.Skill{{Name: "acme", Dir: "/path/to/acme"}},
	MCPServers: []string{"acme"},
}
f := sessionuse.NewFold(o)
for ev := range sess.Events() {
	f.Add(ev)
}
r := f.Report()
```

For a stored session, pass each `TranscriptEvent` of `ReadTranscript` to `f.AddTranscript`. `Report` gives three lists: `Skills`, `Servers` and `Commands`. Each entry has a count, the time of its first use, and the IDs of its tool calls. `Match` tells how the fold found the entry. `MatchExact` marks a skill tool call or an MCP tool call. `MatchFound` marks a `SKILL.md` read or a command name in shell text. Each list is in the order of the first use, then the name.

The fold applies these rules:

- A skill tool call adds a call to that skill. A call with the status `failed` or `cancelled` does not count.
- A read of a `SKILL.md` adds a read. The path must be below a skill folder of a harness (`SkillFolders`), below a folder of `Options.SkillFolders`, below a folder with the name `skills`, or in the `Dir` of an item of `Options.Skills`. The fold compares paths only. It reads no file.
- An MCP call adds a call to its server and to its tool. A failed call also counts.
- A shell call adds one use for each command that `shellcmd` finds in its text. A failed call also counts.

The fold has these limits:

- The fold does not see a command that a script starts: a Python subprocess, or a shell script file. It reads only the shell text of the tool call.
- A `SKILL.md` read is a strong sign, not proof, that the agent followed the skill.

## Harness folders

`SkillFolders(h)` gives the folders where a harness reads skills: the own folder, the shared user folders, and the project folders. `SkillDedup(h)` reports whether the harness shows one entry when two of its folders hold the same skill name. `UserConfigDir(h, userHome, getenv)` gives the config folder of a harness, with its env override (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `GROK_HOME`, `PI_CODING_AGENT_DIR`, `XDG_CONFIG_HOME`, `CURSOR_CONFIG_DIR`).

`UserMCPFile(h)` gives the user MCP file of a harness: its path is `UserMCPPath(f, userHome, goos, getenv)`, its content is read with `UserMCPServers` or written with `SetUserMCP` and `DropUserMCP`, and a TOML file is rendered with `MCPTables`. `AppMCPFile` and `AppConfigDir` give the same facts for Claude Desktop. `SetUserMCP` edits only the server members of the file and keeps the other bytes and their order. `UserMCPPath` reads `CLAUDE_CONFIG_DIR` for Claude.

`UserMemoryFile(h)` gives the global instruction file of a harness: the file that the vendor reads for the instructions of the user. `UserMemoryPath(h, userHome, getenv)` gives its path below the config folder of the harness, with its env override.

## Accounts and plan limits

`Runtime.Account(ctx, harness, ModelQuery)` reads the vendor account of a harness login. It gives an `Account`:

- `ID`: a hash of the vendor account id, in the form `<harness>-<20 hex chars>`. It never contains the email or the token. It is empty when the library cannot find the account. Two machines with the same login give the same ID.
- `Harness`: the harness that the caller asked for.
- `Login`: a `LoginKind`: `subscription`, `api_key`, `token` or `unknown`.
- `Plan`: the vendor plan name, for example `pro`. Empty when not known.
- `Limits`: the plan limits (see below). Nil when the login gets no limit numbers, for example a saved key. This is not an error.
- `ReadAt`: the UTC time of the read.

The ID comes from these sources:

| Harness | Source of the ID | Login |
|---|---|---|
| Claude | `organizationUuid` and `accountUuid` of `oauthAccount` in `.claude.json` | subscription |
| Codex | the ChatGPT account id: `workspaceRouting.chatgptAccountId` of `account/read`, else `tokens.account_id` of `auth.json` | subscription, or api_key from `account/read` |
| grok | `team_id` and `user_id` of the active account in `auth.json` | subscription when `auth_mode` is `oidc` |
| omp | none: the ID is empty | unknown |
| A token in the env | a hash of the token | token or api_key |

The config dir follows the launch: `ModelQuery.Home`, then the home key in `ModelQuery.Env` (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `GROK_HOME`), then the same key in the process env, then the vendor default. A Claude config dir holds `.claude.json`. With no Claude config dir, the file is `~/.claude.json`.

A token in the env wins over the login files. `TokenAccount(harness, env)` gives the account of the first token key of the harness with a value: Claude `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY` (api_key) and `CLAUDE_CODE_OAUTH_TOKEN` (token), Codex `OPENAI_API_KEY`, grok `XAI_API_KEY`. The ID is a hash of the token, so a product that puts a token into a session env can find the account of that session with the same call. The library never returns or keeps the token. A vendor id and a token never give the same ID.

`Runtime.Account` starts a short-lived child, never caches, and times out after 15 seconds. Claude, Codex, grok and omp implement the optional driver interface `AccountReader`. A driver with only the old `LimitsReader` gives an account with an unknown login. Other harnesses return `ErrUnsupported`. A live session that implements the optional interface `SessionAccount` reads its account with `ReadAccount(ctx)` and starts no second process. It uses the login of its start. Claude, Codex and grok sessions implement it. A Claude CLI must list `get_usage_detached_v1`. `Features.Account` and `Features.SessionAccount` tell what a harness can do.

The fake driver reads `FakeDriver.Account`, then `FakeAccountEnv` (`AGENTWIRE_FAKE_ACCOUNT`, a JSON `Account` or the word `unavailable`) in `ModelQuery.Env` or in the session env, then in the process env. Then it reads the old `FakeDriver.Limits` and `FakeLimitsEnv`, with the ID `FakeAccountID`.

Deprecated since v0.21.0: `Runtime.Limits`, `LimitsReader`, `SessionLimits`, `Features.Limits` and `Features.SessionLimits`. Use `Runtime.Account`, `AccountReader`, `SessionAccount`, `Features.Account` and `Features.SessionAccount`. `Limits.Plan` is an old field: `Account.Plan` holds the plan. The old API keeps its behavior until a later minor release removes it.

### Plan limits

A session emits `EventLimits` when the harness reports the plan limits of the account. `Event.Limits` is a `*Limits`: `Plan`, `Rejected`, and `Windows`. Each `LimitWindow` has `Key` (`five_hour`, `daily`, `weekly`, `monthly`, or `custom`), `Scope` (for example `opus` or a Codex limit id), `Minutes`, `UsedPercent` (0–100), `Below`, and `ResetsAt` (zero when not known). When `Below` is above 0, the window is an upper bound: the use is below `Below` percent, and `UsedPercent` is 0. `WindowKey(minutes)` maps a window length to its key. A window is identified by its length, not by its position in the vendor frame.

- Claude: each `rate_limit_event` frame on a stream-json run. A rejected frame also emits `EventError` with a `limit` end reason. A bare `allowed` frame has no windows. It gives a five-hour window with `Below` 90 and a weekly window with `Below` 75, the levels where Claude starts to warn.
- Codex: `account/rateLimits/read` after the handshake, and each `account/rateLimits/updated` notification. An error reply (an API-key login) emits nothing.

`Runtime.Limits(ctx, harness, ModelQuery)` reads the limits without a live session. It starts a short-lived child, never caches, and times out after 15 seconds. Claude, Codex, grok and omp implement it through the optional driver interface `LimitsReader`. Claude sends the control request `get_usage` after `initialize`. grok sends the extension request `_x.ai/billing` after `initialize`, with no session; the reply gives one credit window. omp runs `omp config get modelRoles --json` and `omp usage --json`, and keeps the reports of the provider of the default model role. For each window length, it keeps the most used limit. These requests need no prompt and use no quota. Other harnesses return `ErrUnsupported`.

`ErrLimitsUnavailable` means that the harness can read limits, but this login gets no numbers on request. A Claude saved key (`CLAUDE_CODE_OAUTH_TOKEN`), a Codex API-key login, a grok reply with no credit use, and an omp provider with no usage report give it.

A live session can read the limits with no second process. A session that implements the optional interface `SessionLimits` has `ReadLimits(ctx)`. It returns `ErrUnsupported` when the CLI is too old. A Claude CLI must list `get_usage_detached_v1` in the capabilities of its `initialize` reply. `Features.Limits` and `Features.SessionLimits` tell what a harness can do. A grok session implements it with the same billing request. Cursor, Pi, Gemini, and OpenCode have no limit read.

## Models

`Runtime.Models(ctx, harness, ModelQuery)` lists the models of one harness as `[]ModelInfo` (`ID`, `Name`, `Description`, `Default`). `ID` is the value that `StartRequest.Model` and `SetModel` take. The first call can start a short-lived vendor child (Claude `initialize`, Codex `model/list`, the OpenCode server, ACP `session/new`, pi `get_available_models`). The child sends no prompt and uses no model turn.

The runtime caches each list by harness, binary, version and home. `Options.ModelCacheTTL` sets the lifetime: zero means 10 minutes, and a negative value turns the cache off. A failed probe stays in the cache for 30 seconds only. Call `Runtime.InvalidateModels(harness)` after a login or a config change. A harness without a lister returns `ErrUnsupported`. A driver from `Runtime.SetDriver` that implements `ModelLister` is used the same way.

`ModelArgs(harness, model, effort)` returns the CLI flags that set the model and the effort, for a consumer that starts the interactive CLI itself (for example in a terminal). An empty value adds no flag. `max` becomes `xhigh` for Codex and grok. OpenCode has no flag.

A live session can do more through two optional interfaces. Use a type assertion to find them:

```go
if sm, ok := sess.(agentwire.SessionModels); ok {
	models := sm.Models() // the list the handshake offered, or nil
}
if ms, ok := sess.(agentwire.ModelSetter); ok {
	err := ms.SetModel(ctx, "sonnet") // the next model call uses it
}
```

`SetModel` never interrupts the running turn. Claude applies the model from its next API call. Codex and OpenCode apply it from the next prompt. `Features.Models` and `Features.SetModel` tell a picker what to show before a session exists.

## Mid-turn input

`Send` delivers a prompt in one call, whatever the turn state:

```go
d, err := agentwire.Send(ctx, sess, agentwire.Prompt{Text: "Also run the tests."})
switch d {
case agentwire.DeliverySteered:
	// The input joined the running turn.
case agentwire.DeliveryPrompted:
	// A new turn starts now, or the vendor queues it.
case agentwire.DeliveryHeld:
	// The session sends it as a new turn when the running turn ends.
}
```

`Send` tries `Steer` first. When no turn runs, it calls `Prompt`. When the vendor refuses the steer, or the session cannot steer, it holds the prompt. At the result of the turn, the session joins all held prompts with a blank line and sends them as one turn with `Kind: "followup"`. When the process exits first, the session emits one `EventError` with code `held_prompt_dropped`, and `Text` holds the dropped prompts.

`Prompt` during a turn returns `ErrTurnActive`, except on Claude, which queues the second prompt itself.

`Steerer` is the low-level call behind `Send`. It returns `ErrNoActiveTurn` when no turn runs, and `ErrUnsupported` when the vendor refuses the input. omp steers through `_session/steering`; grok advertises no steering, so its input is held.

## Extension points

`StartRequest` carries everything the caller wants for one session. The library builds the command.

| Field | Effect |
|---|---|
| `MCPServers` | Injects MCP servers for this session only. stdio (`Command`, `Args`, `Env`) or HTTP (`URL`, `Headers`). Injection adds to the user's own servers. |
| `Skills` | Makes extra skill directories visible for this session only: natively, or as an index in the instructions. |
| `OwnSetup` | Holds back the skills, MCP servers and global instructions of the user. The session gets those of the request, and the files of `WorkingDir` stay. `OwnSetupSupport(h)` tells which of the three parts a harness can hold back. Each harness except omp needs `Home`. |
| `Instructions` | Adds per-session system instructions. The rendering is per harness. |
| `Permissions` | One policy (`ask`, `auto_edit`, `auto`) mapped onto each vendor's own mechanism. Unanswered requests arrive as `EventPermission`. `Only` turns off the built-in tools of the harness, so the session has only its MCP tools. Claude and native do this; other harnesses give `ErrOnlyUnsupported` (`SupportsOnly`). |
| `Home` | Isolates the harness config home. Empty uses the user's own configuration and login. |
| `Raw` | Per-harness overrides the typed fields do not cover, for example `strict_mcp` (Claude) or `approvalPolicy` and `sandbox` (Codex). |

Other escape hatches: `ExtraArgs` appends consumer flags verbatim, `BaseCommand` skips the launch builder, `LogPath` writes the frames in and out as NDJSON (see "Frame log" below), and `FS` routes ACP file reads and writes to the caller so it can see every edit.

### Frame log

`StartRequest.LogPath` keeps a debug trail of the frames in and out. Claude, Codex, and pi stream each message in small fragments and then send the complete message again. The log leaves out these fragments. It holds the fragments of the open message in memory. When an error event or a failed exit occurs, the log writes an error line (`"dir":"error"`). When the stream fails or ends inside a message, the library also writes the held fragments to `FragmentLogPath`. Set `LogFragments` to write every fragment to the log. ACP sends no complete message, so its chunks stay in the log.

## Vendor binaries and logins

The library spawns the vendor binary that is on the machine and uses the machine's own login. It never reads, copies or stores vendor tokens. It does not install or update vendor binaries, and it does not require vendor SDKs at run time. `Recipe` gives the vendor facts to install a binary: an npm package or, for some harnesses, a binary download. `Runtime.Asset` resolves the URL, the sha256 digest, and the size of a binary download, and `Runtime.LatestVersion` finds the newest version. `Runtime.LatestVersionFor` finds the newest version for an installed copy: an npm copy reads npm. The caller does the download, the check, and the unpack.

## Development

```sh
go test ./...
scripts/test.live.sh claude          # real binaries and real logins
```

The live tier needs the build tag `live`, a named harness in `AGENTWIRE_LIVE`, and a shared login. See `docs/compat.md` for the vendor versions this library was verified against.

`go.mod` pins Go with the line `toolchain go1.26.5`. `mise.toml` sets `GOTOOLCHAIN` to the same version, so a shell with mise always runs that Go and downloads it when it is missing. Run `mise trust` once in each new clone or worktree. Without mise, an older local Go downloads and runs the pin, but a newer local Go wins over the line. CI reads the same line (`actions/setup-go@v6`, `go-version-file: go.mod`). To change the version, change the `toolchain` line and `mise.toml` together.
