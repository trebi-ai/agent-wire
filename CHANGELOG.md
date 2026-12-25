# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [native/v0.2.13] - 2026-12-25

### Fixed

- `LoadSkills` reads a description of more than one line (`>` and `|`). Before, the skill had the description `>` or `|`.
- A nested key no longer replaces a top key of the skill frontmatter.

## [v0.32.0] - 2026-12-25

### Added

- `SkillFrontmatter` reads the frontmatter of a `SKILL.md` file: flat keys, quoted values, and `>` and `|` block text. It skips a nested mapping.

## [v0.31.2] - 2026-12-24

### Fixed

- An ACP session gets `args`, `env` and `headers` of each MCP server, also when they are empty. Grok 1.0.70 refused the session without them.

## [v0.31.1] - 2026-12-24

### Added

- `MCPServer.Disabled`: `UserMCPServers` sets it for `enabled = false`, `"enabled": false` and `"disabled": true`.
- `UserMCPServers` gives the Codex keys `bearer_token_env_var` and `env_http_headers` as headers with `${NAME}`.
- `PlainJSON` removes the comments and the trailing commas of a JSONC file, so that `UserMCPServers` can read it.

### Fixed

- `UserMCPServers` reads TOML with a full parser: lists on more than one line, comments after a value and quoted names.
- One entry that is not an object no longer hides the other servers. It gives a server with only a name.

## [v0.31.0] - 2026-12-24

### Added

- `StartRequest.OwnSetup` gives a session no skills, MCP servers or global instructions of the user, except those of the request. The files of the work folder stay. It needs `Home` for each harness except omp.
- `OwnSetupSupport` tells which of the three parts a harness can hold back. Grok still loads the user skills. Cursor holds nothing back.
- `HomeFiles(OpenCode2)`: the plugins, the skills, `opencode.json`, `opencode.jsonc` and `AGENTS.md`. The login stays shared through `SharedLoginEnv`.
- `HomeFiles(Pi)` has `mcp`: the `mcp.json` of the user.
- `SkillFolders`: pi reads `~/.agents/skills`, `.pi/skills` and `.agents/skills`. OpenCode and OpenCode 2 read `~/.agents/skills` and `.agents/skills`.

### Changed

- The skills of a request go to one session. The library no longer links them into `<Home>/skills`. Codex gets a session folder with `skills/extraRoots/set`, also with no `Home`. When Codex refuses the method, the skill index goes into the instructions. OpenCode gets a folder in the user cache through `skills.paths`; equal skill sets share the folder and the server. Remove the links that an earlier version left in `<Home>/skills`.
- The MCP servers of pi go to one session, through a file of `--extension`. The library no longer writes `<Home>/mcp.json`, and the servers need no `Home`.
- The config content of an OpenCode session merges into `OPENCODE_CONFIG_CONTENT` of `StartRequest.Env`. Before, it replaced the value.
- `OpenCodeConfigContent` takes an `OpenCodeContent`: `Servers`, `SkillPaths`, `Off` and `OffSkills` (breaking).
- `SharesUserHome` is true only for omp. Codex and OpenCode 2 have a home of their own with a shared login.
- With `Home`, OpenCode 2 reads its default model from the `opencode.json` of the home.

### Removed

- `SkillOverlay`: Codex, OpenCode and OpenCode 2 report `SkillNative` (breaking).

## [native/v0.2.10] - 2026-12-22

### Added

- Native: with `PermissionPolicy.Only`, a session has only the tools of its MCP servers. It drops the built-in tools, the consumer tool sets, and the skills. It needs the root module `v0.30.0`.

## [v0.30.0] - 2026-12-22

### Added

- `PermissionPolicy.Only` turns off the built-in tools of the harness. The session can use only the tools of its MCP servers. The policy mode is then `ask`. Claude gets `--tools ""` and `--strict-mcp-config`. `SupportsOnly` names the harnesses that can do this: Claude and native. Native needs `native/v0.2.10`. A start on another harness, or with `BaseCommand`, returns `ErrOnlyUnsupported`.

## [v0.29.0] - 2026-12-20

### Added

- Tool call facts: `ToolEvent` has `ServerTool`, `Command`, `Dir`, `Skill` and `File`. Each live driver and each stored session reader fills them for each tool call. `ServerTool` is the tool on the MCP server. `Command` is the shell text of a shell call, and `Dir` is its work folder. `Skill` is the name of the skill that a skill tool call loads. `File` is the file of a read.
- `SplitMCPTool` splits an MCP tool name into the server and the tool.
- The package `shellcmd` finds the commands of a shell script. `Script.Uses` gives one `Use` for each command, with the subcommand. `Script.Unwrap` takes the text out of a shell wrapper. Only the packages that need it import the shell parser.
- The package `sessionuse` folds the tool events of one session into the skills, the MCP servers and the commands that the session used. `Fold.Report` gives one `Report`. Each entry has a count, the time of its first use, the IDs of its tool calls, and a match: `exact` or `found`.

### Changed

- The tool names of an injected MCP server have `Kind` `mcp` in OpenCode and in ACP.
- The module needs Go 1.26.0, because the shell parser needs it.

### Deprecated

- `TranscriptEvent.Command` and `TranscriptEvent.Dir`. Each is a copy of `Event.Tool.Command` and `Event.Tool.Dir`. A later release removes the two fields.

## [v0.28.0] - 2026-12-19

### Added

- Global instruction file facts: `UserMemoryFile` gives the file where a harness reads the instructions of the user, and `UserMemoryPath` gives its path below the config folder of the harness, with its env override. The facts cover Claude (`CLAUDE.md`) and Codex, Grok, OpenCode, OpenCode 2, pi, and omp (`AGENTS.md`). `UserMemory` is the type of the facts.

### Changed

- The home files of pi have a `user_memory` entry: a harness home of pi links `AGENTS.md` to the user file `~/.pi/agent/AGENTS.md`.

## [v0.27.0] - 2026-12-19

### Fixed

- `HomeKeysFor` gives the keys that a home file entry copies from the user file. For Codex, `model` and `models.default` stay out when `model_provider` names a service other than `openai`. A separate Codex home then no longer asks OpenAI for a model of another service.

## [v0.26.1] - 2026-12-18

### Fixed

- `SkillDedup(OMP)` returns true. omp v19.7.1 shows one entry when a skill name sits in two folders that it reads.

## [v0.26.0] - 2026-12-18

### Added

- Harness folder facts: `SkillFolders` gives the skill folders of each harness (own, shared user, and project folders) with `Shared`, `Vendor`, and `VendorOnly` marks. `SkillDedup` reports whether a harness shows one entry for a skill name that two folders hold. `UserConfigDir` gives the config folder of a harness and its env override.
- User MCP file facts: `UserMCPFile`, `AppMCPFile`, `UserMCPPath`, `AppConfigDir`, `UserMCPServers`, `SetUserMCP`, `DropUserMCP`, and `MCPTables`. `SetUserMCP` and `DropUserMCP` edit only the server members of a JSON file and keep the other bytes and their order. The facts cover Claude, Claude Desktop, Codex, OpenCode, Grok, Cursor, and omp.
- Stored transcript facts: `TranscriptInfo.Origin` names the program that started the session. `TranscriptEvent.Command` and `TranscriptEvent.Dir` give the shell text and the work folder of a `ToolExec` call. `TranscriptOptions.Only` reads only `EventTool` events of the named kinds.

### Changed

- OpenCode session skills use the `skills` folder name, the same as the user home.

## [v0.25.0] - 2026-12-17

### Added

- Stored Claude Code transcripts: `FindTranscript`, `ListTranscripts`, `TranscriptAt` and `ReadTranscript` accept `Claude` and read `projects/*/<id>.jsonl` and `projects/*/<parent>/subagents/agent-<id>.jsonl` under the Claude home (`~/.claude`). The reader returns prompts, answers, tool intervals with vendor names and MCP servers, one usage event for each message id with the cache lifetime split and reasoning, model call start times, background task waits and sub-agent metadata. `TranscriptEvent.Refused` marks a tool call that the user refused.

## [v0.24.0] - 2026-12-17

### Added

- Stored OpenCode sessions: `FindTranscript`, `ListTranscripts` and `ReadTranscript` accept `OpenCode` and `OpenCode2` and read the SQLite database at `<home>/opencode/opencode.db`. The reader opens the database read-only with a busy timeout and reads committed WAL rows while OpenCode writes. It reads both the 2.x layout (`session_v2`, `session_message`, `session_part`) and the 1.x layout (`session`, `message`, `part`), gives one usage event for each assistant message, the tools (shell, subagent, MCP) and turn results, and holds an open assistant row or running tool part until a later read or `Final`. A database that does not exist gives `ErrNoTranscript` from `FindTranscript` and an empty list from `ListTranscripts`; an unknown layout or column gives `ErrTranscriptFormat` that names the table, the column and the last migration. The reader never reads the account and credential tables.
- The root module links the pure-Go SQLite driver `modernc.org/sqlite` v1.59.0 for the stored OpenCode reader.

### Changed

- `TranscriptAt` returns `ErrUnsupported` for OpenCode and OpenCode2: a database path names no session.

## [v0.23.0] - 2026-12-17

### Added

- Stored session readers: `Transcript`, `TranscriptCursor`, `TranscriptOptions`, `TranscriptInfo`, `TranscriptEvent`, `TranscriptRead`, `FindTranscript`, `TranscriptAt`, `ListTranscripts` and `ReadTranscript`, with `ErrNoTranscript` and `ErrTranscriptFormat`. They read Codex rollout files and omp session files, main sessions and sub-agents, and give one normalized event stream with prompts, answers, tools, one usage event for each model call and turn results. The caller keeps the cursor; the library keeps no state.
- `ToolEvent.Server` holds the MCP server of a `ToolMCP` call when the vendor reports it. The live Codex driver fills it.

## [v0.22.0] - 2026-12-14

### Added

- `Usage.CacheCreation5m` and `Usage.CacheCreation1h` split the cache writes by cache lifetime when the harness reports it. Their sum is at most `CacheCreation`. A cache write with no known lifetime stays only in `CacheCreation`. Claude reports the split.
- `Usage.Reasoning` is the part of `Output` that the model used for reasoning. It is not in addition to `Output`. Claude, Codex, OpenCode, and ACP agents that send it report it.
- `Usage.MessageID` names the model call of a usage event. Claude sends three or more usage events for one call. Keep the last event of each `MessageID`.
- `Usage.ParentToolUseID` names the tool call of the sub-agent that made the model call. It is empty for the main agent. Claude reports it.
- `Result.Models` gives the usage of the turn for each model. Claude reads it from `model_usage_since_last_result`, else from the change of `modelUsage`. grok reads it from `_meta.usage.modelUsage`.
- The fake harness reads a `usage` frame and the new usage keys.

### Changed

- Claude: `Result.Usage` is the sum of `Result.Models`. It counts all model calls of the turn, also the calls that the stream does not show. Before, it was `result.usage`, which counts fewer tokens. A result with no `modelUsage` keeps the old value.
- `Result` has a slice field. A `==` on two `Result` values does not compile. `Usage` stays comparable.

### Fixed

- Claude: `Usage.Model` of a usage event was empty. It is the model of the message now.
- Claude: the first turn after a resume in a new process had the cost of all earlier turns too, because Claude restores `total_cost_usd`. When the CLI sends `model_usage_since_last_result`, the cost of that turn is the sum of its models.
- pi: `Usage.Model` of a usage event was empty. It is `message.model` now.
- Codex: `Usage.Input` included the cached input, which is also in `CacheRead`. Now `Input` does not include it, as in the other harnesses.

## [v0.21.0] - 2026-12-13

### Added

- `Account` is the vendor account behind a harness login: `ID`, `Harness`, `Login`, `Plan`, `Limits` and `ReadAt`. The ID is a hash of the vendor account id, in the form `<harness>-<20 hex chars>`. It never contains the email or the token. `Limits` is nil when the login gets no limit numbers.
- `LoginKind` tells the login type: `LoginSubscription`, `LoginAPIKey`, `LoginToken` or `LoginUnknown`.
- `Runtime.Account` reads the account of a harness login. Claude reads `oauthAccount` in `.claude.json`. Codex sends `account/read` and reads `tokens.account_id` in `auth.json`. grok reads `team_id` and `user_id` in `auth.json`. omp gives no ID. A token in the env gives the ID.
- `AccountReader` is the driver capability and `SessionAccount` is the session capability. Claude, Codex and grok sessions implement `SessionAccount`.
- `TokenAccount` gives the account of a login token or a key in an env. A product gets the same ID from the same token.
- `Features.Account` and `Features.SessionAccount` report the account readers.
- `FakeDriver.Account`, `FakeAccountEnv` and `FakeAccountID` set the account of the fake driver.

### Changed

- A Claude, grok or omp limits read now also gives the plan with `ErrLimitsUnavailable`. The omp reader gives the plan from `metadata.planType`.

### Deprecated

- `Runtime.Limits`, `LimitsReader` and `SessionLimits`. Use `Runtime.Account`, `AccountReader` and `SessionAccount`. Their behavior does not change.
- `Features.Limits` and `Features.SessionLimits`. Use `Features.Account` and `Features.SessionAccount`.
- `Limits.Plan`. `Account.Plan` holds the plan. Drivers fill `Limits.Plan` until the field goes away. The field has no `Deprecated:` mark, so a lint check does not stop on each use.

## [v0.20.0] - 2026-12-11

### Added

- `Runtime.LatestVersionFor` gives the newest release of an installed copy. An npm copy (the program is inside `node_modules/<Package>/`, also through a symlink) reads the npm `latest` tag. The vendor update of that copy can reach this version. Other copies read the source of the recipe, as `Runtime.LatestVersion` does.
- `InstallRecipe.ReleaseSource` names the source that holds the newest version of a copy.

### Fixed

- The comment of `Detection.Path` said that the path is resolved. It is the path that PATH finds, with no symlink resolution.

## [v0.19.0] - 2026-12-07

### Added

- `Event.Background` is the number of open background tasks of a session: shell commands and sub-agents that can outlive a turn. An event sets it when the count changes. `Snapshot.Background` holds the last count, and the exit sets it to 0. A consumer keeps the session while the count is above 0, because the vendor stops the tasks when its process ends.
- Claude: a `background_tasks_changed` frame gives a status event with the count of its task list. An `ambient` task does not count.
- Codex: a `commandExecution` item with a `processId` counts from its `item/started` to its `item/completed`. When it is still open after `turn/completed`, it runs in the background. Codex sends its `item/completed` when the process ends.

## [v0.18.0] - 2026-12-04

### Added

- `Runtime.Limits` reads the plan limits of Claude. It sends the control request `get_usage` to a short-lived child. The request needs no prompt and uses no quota.
- `Runtime.Limits` reads the credit window of grok with the extension request `_x.ai/billing`, and the limits of the default provider of omp with `omp usage --json`.
- `ErrLimitsUnavailable` tells that a login has no limit data, for example a Claude saved key or a Codex API-key login.
- `SessionLimits` reads the plan limits through a live session with no second process. Claude, Codex and grok sessions implement it. A Claude session needs the capability `get_usage_detached_v1`.
- `Features.Limits` and `Features.SessionLimits` report these readers.
- `LimitWindow.Below` is an upper bound. When it is above 0, the use is below that percent.
- `FakeDriver.Limits` and `FakeLimitsEnv` set the limits of the fake driver.

### Changed

- A bare Claude `rate_limit_event` frame with the status `allowed` now gives `EventLimits` with two `Below` windows: the five-hour window below 90 and the weekly window below 75. Before, it gave `EventStatus` with the text `rate_limit:allowed`, and the data was lost.
- The error text of a limits probe says "limits" and no longer says "models".

## [v0.17.0] - 2026-12-01

### Added

- `OpenCodeLogins` lists the OpenCode providers with a saved login, with their names and counts. It reads `auth list --format json`.

### Fixed

- The OpenCode login probe runs `auth list --standalone`. Without it, OpenCode 2.x starts its shared background service on a fixed port, and that service stays after the probe. A service that a probe starts with another home then blocks each later `auth list` on the machine, so the probe gave no answer.

## [v0.16.0] - 2026-12-01

### Added

- `CheckToken` asks the vendor whether a login token works. For Claude, it lists the models, which costs nothing. A login can now find a token that the vendor rejects, for example a token that the screen cut short, before it reports the login as done.

## [v0.15.3] - 2026-11-30

### Fixed

- `tui.ParseLogin` reads a Claude `setup-token` token that is broken over lines in raw terminal output. It removes the terminal escape codes first. Before, a login that read the raw output after Claude exited kept only the first line of the token.

## [v0.15.2] - 2026-11-30

### Fixed

- `tui.ParseLogin` reads a Claude `setup-token` token that the screen breaks over lines. Before, it gave only the first line of the token, and Claude then rejected the token.

## [v0.15.1] - 2026-11-30

### Fixed

- `tui.ParseLogin` gives the Claude `OAuth error` text as `Login.Error`. Before, a rejected code left the login with no error until it timed out.

## [v0.15.0] - 2026-11-20

### Added

- `CodeEventsDropped`, the code of the `EventError` that marks dropped content events.
- `HookRecipe`, `HookEvent`, `Hooks`, `HookHarnesses`, and the `Hook*` event name and payload constants. The facts cover Claude Code and Codex.
- `StartRequest` has JSON tags. The JSON form leaves out `Credentials`, `FS`, and `OnStderr`.

### Changed

- An OpenCode session queues at most 16384 content events for a slow consumer. Past the limit, it drops content events and emits one `EventError` with code `events_dropped`. It never drops control events.
- The events of one stdout frame share one `Raw` slice. Do not change it.
- Less allocation on the stdio read path.

### Fixed

- An OpenCode session open fails when the event stream does not connect. Before, the session could lose its first events.
- A repeated reply with one request id no longer blocks the read loop of a Claude or pi session. The driver drops it.

### Removed

- Breaking: `Session.InterruptTurn`. Call `Interrupt`. A consumer type that implements `Session` can keep the method. It is no longer part of the interface.

## [v0.14.0] - 2026-11-14

### Changed

- Codex and OpenCode download from the npm package of their platform, read over HTTPS from `registry.npmjs.org`. The install needs no npm program. The registry gives the latest version, the tarball URL, and a sha512 digest. The GitHub API allowed only 60 calls per hour for each address with no token, so a shared address could not install.
- `Asset.Digest` is `sha256:<hex>` or `sha512:<hex>`. A caller must check both forms.
- `InstallRecipe.ProgramPath` gives the path for the platform of this machine.

### Added

- `SourceNPM` download source. `Download.Asset` is the platform package as `name@version`, with the `{version}` and `{platform}` placeholders.
- `Download.Programs` overrides `Download.Program` for each platform. The Codex program is at `package/vendor/<target>/bin/codex`.

### Removed

- `SourceGitHub` and `Download.Tag`. No recipe uses a GitHub release now.

## [v0.13.0] - 2026-11-14

### Added

- Binary install method. The recipes of Claude, Codex, and OpenCode use `InstallBinary` in place of npm. `InstallRecipe.Download` holds the vendor facts: the source (a vendor manifest or a GitHub release), the platform names, the archive format, and the program path. `InstallRecipe.ProgramPath` gives the path of the program in the install folder. The library still downloads nothing.
- `Runtime.Asset` resolves the download URL, the sha256 digest, the size, and the archive format of one version for a goos and goarch. It reads metadata only, through `Options.HTTPClient`. A platform without a binary gives `ErrUnsupported`.
- Types `Download`, `Asset`, `ArchiveKind`, and `DownloadSource`.

### Changed

- `Runtime.LatestVersion` also reads the latest version of a binary recipe: the version file of the vendor, or the latest GitHub release.
- `Recipe` of Claude, Codex, and OpenCode has method `InstallBinary`, no `Requires`, and a nil `Command`.

## [v0.12.5] - 2026-11-12

### Fixed

- Claude: a result that closes a task notification of the CLI no longer ends a turn that waits for its answer. The session reports a running status in its place, and the cost of that result becomes the base of the next result.
- Claude: a success result carries its `result` text. Only an error result falls back to the error picker.

## [v0.12.4] - 2026-11-07

### Fixed

- OpenCode 2.x: the turn `Result.Usage` carries the token usage of the turn: the sum of the `session.step.ended` steps. One usage event with the same value comes before the result. Before, the result had no usage, and the driver sent one usage event per step and one more for each `session.usage.updated`, which is the running total of the session.
- OpenCode 1.x: the turn `Result.Usage` carries the sum of the newest totals of each assistant message of the turn, also for a model that costs nothing. `tokens.cache.read` and `tokens.cache.write` map to `CacheRead` and `CacheCreation`. Before, the driver sent usage only when the cost was above zero, read no cache tokens, and the result had no usage.
- OpenCode 1.x and 2.x: `Usage.Output` includes the reasoning tokens.
- OpenCode 2.x: a text block streams as deltas, and `session.text.ended` then sends the full block once. Before, a block that streamed as deltas never came as one complete event.
- OpenCode 1.x: a text part streams as deltas. The full block goes out once, when the part ends, before a tool call, or at the end of the turn. Before, the first update of a part was a complete event and the rest were deltas.

### Added

- `EventThought` from more drivers. Each streams thought deltas, then one complete thought per block. OpenCode 2.x: `session.reasoning.delta` and `session.reasoning.ended`. OpenCode 1.x: `reasoning` parts. ACP: `agent_thought_chunk`. Claude: `thinking` blocks and `thinking_delta`; a redacted block sends nothing. Codex: a completed `reasoning` item, from its summary, else its content, with no deltas. pi: `thinking` blocks and `thinking_delta`.
- `Tracker` counts a thought as progress.
- `FakeDriver`: a `thought` line sends an `EventThought`. With `"delta":true`, it is a delta.

## [v0.12.3] - 2026-11-06

### Fixed

- ACP drivers (Copilot, Cursor, Gemini, omp, grok) send each `agent_message_chunk` as an assistant delta (`Delta: true`). The complete message block comes as one assistant event before the next update, the permission request, the turn result, or the exit. Before, each chunk was a complete message, so an agent that sends one token per chunk gave one turn per token.
- ACP: the turn `Result.Usage` carries the token usage of the turn, as the Codex result does. The driver reads the ACP `usage` field of the prompt response, then the grok `_meta.usage`, then the flat `_meta` counters. `Input` does not include the cache reads: when the total is input plus output (grok), the cache reads come off the input. `cacheCreationTokens` maps to `CacheCreation`, and `_meta.modelId` gives `Model`. Before, only the usage event had the tokens, and the result had none.
- ACP: `usage_update` sends no usage event. Its `used` and `size` are the context fill and the context window, not turn tokens. Before, the driver sent them as input and output tokens.
- ACP: `Usage.CostUSD` is the cost of the turn: grok `costUsdTicks` (10^10 ticks per USD), else the change of the `usage_update` session cost in the turn. A cost in a currency other than USD does not count.
- Claude: `Result.Usage.CostUSD` is the cost of the turn. `total_cost_usd` counts all turns of the process, so the driver sends the change since the previous result. Before, each result had the process total.

### Added

- `FakeDriver` takes `"delta":true` on an assistant line and sends it as a delta.
- `FakeDriver`: the `usage` of a `result` line also takes `cache_read` and `cost_usd`.

## [v0.12.0] - 2026-11-01

### Added

- `HomeTrustFile(h)` and `SetHomeTrust(h, data, dirs)` mark folders as trusted in a harness home. For Claude they set `projects.<dir>.hasTrustDialogAccepted` in `.claude.json`, so a session in a separate home shows no folder trust dialog.

## [v0.11.0] - 2026-11-01

### Added

- `SessionFiles(h, home, id)` lists the files and folders that a harness keeps in its home for one vendor session: for Claude the transcript, the subagent folder, the session env, the file history, the tasks, and the todos; for Cursor the chat folder. A caller removes them to forget the session.

## [v0.10.0] - 2026-11-01

### Changed

- The frame log (`StartRequest.LogPath`) leaves out the stream fragments that a later complete frame repeats: Claude content block deltas and `thinking_tokens`, Codex delta notifications, and pi `message_update`. A recorded Claude session drops from 43 MB to 1.5 MB.
- An error event or a failed exit writes an error line (`"dir":"error"`) to the frame log.

### Added

- `StartRequest.FragmentLogPath` gets the held fragments of the open message when the stream fails or ends inside a message.
- `StartRequest.LogFragments` writes every fragment to the frame log, as before.

## [v0.9.0] - 2026-10-31

### Added

- `HomeFiles(h)` gives the file map of a harness home: the settings, plugins, skills, hooks, MCP, memory, and login files that a home can share with the user's own setup, with the default share of each. `HomeFileKind` tells how a file is shared: a link, a link for each entry of a folder, a copy of some keys, or a file that the vendor reads itself.
- `MergeKeys`, `DropKeys`, and `SetKeys` change the keys of a JSON or TOML home file. `SetKeys` folds a repeated TOML table into the first.
- `HomeDefaults(h)` gives the values that a home needs to start with no first-run dialog and no self-update.
- `HomeMCPFile(h)` and `SetHomeMCP(h, data, servers)` write MCP servers into the home file of Claude and grok.
- `SharesUserHome(h)`, `LoginDir(h)`, and `SharedLoginEnv(h)` tell how a home uses the user's own login.
- `LoginCommandFor(h, opts)` gives the login command for a provider or a separate login, and `LoginTokenEnv(h)` gives the env key of a token login.

## [v0.8.0] - 2026-10-30

### Added

- Package `tui` reads the screen of a vendor TUI that runs in a terminal. `Classify(h, screen)` gives the state (working, idle, dialog, waiting), the keys that answer a known startup dialog, a login or limit blocker, and the open question with its choices. `ParseForm` and `ParsePrompt` read the Claude question forms and permission prompts. `NewStarter` steps through the startup dialogs. `ParseLogin` reads the login URL, the device code, and a pasted token from a login screen. `TurnQuestion` finds a question at the end of an agent message. Recorded frames in `tui/testdata` cover every rule.
- `StaticModels(h)`, `Efforts(h, model)`, and `DefaultEffort(h)` give the static model list and the effort levels of each harness. The effort levels agree with `ModelArgs`.
- `Recipe(h)` gives the install facts of each harness: the method (npm, brew, script, binary), the package, the binary, the self-update command, and the env or args that stop the vendor auto-update. `InstallRecipe.Command` and `InstallRecipe.UpdateCommand` give the command lines. The library runs none of them.
- `Runtime.LatestVersion(ctx, h)` reads the newest release of a harness from the npm registry. `Options.HTTPClient` sets the HTTP client.
- `LoginCommand(h)`, `LogoutCommand(h)`, and `LoginEnv(h, home)` give the vendor login and logout command lines and their env for a login home.
- `CredentialFiles(h)`, `DefaultHome(h)`, and `TokenEnvKeys(h)` give the credential files, the default login home, and the token env keys of each harness.
- `AuthStatus(ctx, h, home)` tells the login state of a harness in a login home. It asks the vendor first and then reads the credential files. `AuthExpired` marks a login on file that the vendor rejects.

### Changed

- `Detect`: the cursor login probe reads `cursor-agent status`.
- `Detect`: the OpenCode login probe counts the credentials of `auth list`. Before, any output was a login, also "0 credentials".
- `Detect`: Copilot also reads `COPILOT_GITHUB_TOKEN`, cursor reads `CURSOR_API_KEY`, and pi reads the API keys of its providers.

## [v0.7.2] - 2026-10-25

### Added

- `ModelArgs(h, model, effort)` returns the CLI flags that set the model and the reasoning effort of a harness, for a consumer that starts the interactive CLI in a terminal. The launch builder uses the same table.
- Cursor: `ModelArgs` gives `--model`.

### Fixed

- Codex: the effort `max` becomes `model_reasoning_effort=xhigh`, the highest level of Codex. Before, Codex got the level `max`, which it does not know.

## [v0.7.1] - 2026-10-25

### Fixed

- ACP: the pane session flags that the driver removes keep the next flag when `--resume` or `-r` has no value. Before, `--resume --model x` lost `--model`.
- ACP: the effort status names the level that the driver sent. When the session does not offer the level, the status says "not offered" instead of a false "effort <level>".
- grok: the login probe also reads "not logged in" as a missing login.

### Tests

- The recorded omp and grok fixtures all replay: grok cancel, resume, load, skill and model change (with the plain string value and the `error.data` reason), and omp handshake, load and steering.

## [v0.7.0] - 2026-10-24

### Added

- `OMP` (`agentwire.OMP`, binary `omp`) drives `omp acp` as a new ACP kind. It takes the model and thinking level at launch, instructions through `--append-system-prompt`, skills through `--plugin-dir`, and the standard session config options for a live model or thinking change.
- `Grok` (`agentwire.Grok`, binary `grok`) drives `grok agent --no-leader stdio` as a new ACP kind. Instructions travel in `session/new` `_meta.rules`; the model and reasoning effort start as `-m` and `--reasoning-effort`, and a live change uses the session config options.
- ACP: the model list comes from the standard `configOptions` list (`category: "model"`), not only the older `models` block. grok also lists its models in the `initialize` `_meta.modelState`, so its model probe needs no session and no login.
- ACP: `SetModel` sends `session/set_config_option` when the session offers a model option, and keeps `session/set_model` otherwise.
- ACP: `StartRequest.Effort` reaches the session `thought_level` config option (grok `reasoning_effort`); `max` maps to the highest offered level.
- ACP: steering through `_session/steering` when `initialize` advertises `_meta.steering.supported`. A refusal returns `ErrUnsupported`, so `Send` holds the prompt.
- ACP: per-kind `session/new`, `session/resume` and `session/load` `_meta` blocks. grok sends `rules`, `yoloMode` and the opt-in `autoMode`.
- ACP: grok turn usage from the prompt result `_meta`.

### Fixed

- ACP: a fresh `Start` ignores `StartRequest.SessionID` and opens `session/new`. Only Cursor uses a client-chosen id. Before, a session id minted for the pane made grok send `session/resume` before any session existed.
- Version parsing accepts a name prefix (`omp/18.12.6`, `grok 1.0.70 (…)`, `codex-cli 0.155.1`), so the version floors work for every vendor line.
- JSON-RPC errors append the reason in `error.data`, including a string and the `message`, `details`, `detail` and `reason` fields, so `ClassifyFor` sees the vendor text.
- ACP: a failed session open keeps the login classification (`not_logged_in`) instead of a generic protocol failure. grok never runs `authenticate` from the library, because that method can start a browser or device login.

### Notes

- grok 1.0.70 does not send `session/request_permission` on stdio, so `Features.Permissions` is false for it.
- omp and grok homes isolate auth as well as sessions: a fresh `PI_CODING_AGENT_DIR` or `GROK_HOME` has no login. Use an empty `StartRequest.Home` for "use existing login".

## [v0.6.2] - 2026-10-18

### Fixed

- OpenCode 2: the session instructions use `PUT /api/experimental/session/<id>/instructions/entries/<key>`. OpenCode 2.0.26 moved the route, so every launch with instructions failed with HTTP 404.
- `ClassifyError`: "authentication required" is `FailAuth` with the code `not_logged_in`. Cursor sends this text when its login expires.

## [native/v0.2.5] - 2026-10-14

### Fixed

- Native: `Prompt` sends `Prompt.Attachments`. Each image becomes a file part before the text part of the user message, and the ledger keeps it, so a resume replays the image. `Data` wins over `Path`. A non-image attachment returns `ErrUnsupported`. Before, the native runtime dropped all attachments.
- OpenAI provider (`native/provider/openai/v0.2.3`): a user image renders as an `image_url` part with a data URL. Before, the provider sent the text only.

## [v0.6.1] - 2026-10-12

### Fixed

- OpenCode 2: the readiness check uses `GET /api/info`. OpenCode 2.0.26 removed `/api/health`, so every `opencode2` launch failed with `opencode serve: health timeout`.
- OpenCode: the `opencode` harness reads the binary version. A 2.x binary runs on the OpenCode 2 wire for sessions and models. Before, it used the 1.x routes, which 2.x does not serve.
- OpenCode: a server that answers the readiness path with 404 or an HTML page fails at once with a wrong wire error. Before, the launch waited 30 seconds three times.

## [v0.6.0] - 2026-10-08

### Added

- `EventLimits` carries the plan limits of the account in `Event.Limits` (`*Limits`: `Plan`, `Rejected`, `Windows []LimitWindow`). A `LimitWindow` has `Key`, `Scope`, `Minutes`, `UsedPercent` (0–100), and `ResetsAt`. `WindowKey(minutes)` maps a window length to `five_hour`, `daily`, `weekly`, `monthly`, or `custom` (constants `WindowFiveHour` … `WindowCustom`).
- Claude: each `rate_limit_event` emits `EventLimits` with one window per entry of `unifiedWindows`. `seven_day_<model>` becomes a `weekly` window with that scope.
- Codex: the session sends `account/rateLimits/read` after the handshake and maps the reply and each `account/rateLimits/updated` notification to `EventLimits`. An error reply emits nothing.
- `Runtime.Limits(ctx, harness, ModelQuery) (Limits, error)` reads the limits without a live session. `LimitsReader` is the optional driver interface behind it. Codex implements it.

### Fixed

- Claude: `rate_limit_event` read the top-level `status`, but the CLI nests it in `rate_limit_info`. A rejected limit now emits `EventError`.

## [v0.5.0] - 2026-10-07

### Added

- `Send(ctx, session, prompt) (Delivery, error)` delivers a prompt in one call. It steers the running turn, else prompts, else holds the prompt until the turn ends. `Delivery` is `steered`, `prompted`, or `held`.
- `Sender` is the session capability behind `Send`. Every wire session (Claude, Codex, pi, ACP, fake) and both OpenCode sessions implement it.
- A held prompt goes out at the result of the turn. The session joins all held prompts with a blank line into one prompt with `Kind: "followup"`. When the process exits first, the session emits one `EventError` with code `held_prompt_dropped` (`CodeHeldPromptDropped`), and `Text` holds the dropped prompts.
- `FakeDriver.NoSteer` refuses every steer, so a test can run the held path.

### Changed

- `Prompt` during a turn returns `ErrTurnActive` on Codex, ACP (Copilot, Cursor, Gemini), pi, fake, and native. Claude still takes a second prompt during a turn, because the CLI queues it.
- Codex: `Prompt` during a turn no longer steers, and no longer interrupts the turn when the steer fails. Before, a failed steer lost the running turn. Use `Send`.
- ACP: a second prompt during a turn no longer overwrites the id of the first, so the first response is no longer dropped.

## [v0.4.1] - 2026-10-02

### Fixed

- Codex: the `Result` of a turn now carries the token usage of that turn. Codex reports `last` for one model call and `total` for the thread. The turn usage is the thread total at the end of the turn minus the total before its first model call. `EventUsage` still carries the thread total. Before, the `Result` had no usage, so a Codex run recorded 0 tokens.

### Added

- `FakeDriver`: a `result` script line takes an optional `session_id` and `usage` (`input`, `output`, `model`).
- `live/resume_test.go`: a live test that starts a session, resumes it by id, and checks that the harness recalls a code word from turn 1.

## [v0.4.0] - 2026-09-27

### Added

- `Runtime.Models(ctx, harness, ModelQuery) ([]ModelInfo, error)` lists the models of one harness. A short-lived vendor child answers the first call, and the runtime caches the list by harness, binary, version and home. `Options.ModelCacheTTL` sets the lifetime (zero means 10 minutes, a negative value turns the cache off). A failed probe stays cached for 30 seconds. `Runtime.InvalidateModels(harness)` drops the cache.
- `ModelLister` is the optional driver interface behind `Runtime.Models`. Claude, Codex, OpenCode, OpenCode 2, pi, Copilot, Cursor, Gemini and fake implement it. A driver from `Runtime.SetDriver` can implement it too.
- `ModelSetter` changes the model of a live session without an interrupt. `SessionModels` returns the models the handshake offered (Claude, ACP).
- `Steerer` adds input to the running turn. It returns `ErrNoActiveTurn` when no turn runs, and `ErrUnsupported` when the vendor refuses the input. Claude, Codex and pi sessions implement it.
- `Features.Models`, `Features.SetModel` and `Features.Steer`.
- `FakeDriver.ModelList` and `FakeModelsEnv` (`AGENTWIRE_FAKE_MODELS`) give the fake a model list. The fake session writes `steer` and `set_model` lines to its script. The field is `ModelList`, not `Models`, because `Models` is the method.

### Changed

- OpenCode and OpenCode 2: `Prompt` during a running turn returns `ErrTurnActive`. Before, the second prompt went to the server and the turn state was lost.
- Codex: a refused `turn/steer` from `Steer` wraps `ErrUnsupported`. `Prompt` during a turn still falls back to an interrupt and a new turn.

### Fixed

- Codex: `turn/start` reads the session model under the lock.

### Features

The new `Features` fields, as verified on 2026-09-27 (`docs/compat.md`, "Models and mid-turn input"):

| Harness | `Models` | `SetModel` | `Steer` |
|---|---|---|---|
| Claude | yes | yes | yes |
| Codex | yes | yes | yes |
| OpenCode | yes | yes | no (`ErrTurnActive`) |
| OpenCode 2 | yes | yes | no (`ErrTurnActive`) |
| pi | yes | yes | no: the session implements `Steerer`, but no live pi turn has proved it |
| Copilot, Cursor, Gemini | yes | yes, when the agent offers a model list | no |
| fake | yes | yes | yes |
| native | no | no | no |

## [v0.3.2] - 2026-09-27

### Added

- `CodexMCPEnv(servers) (map[string]string, error)` returns the env that the codex process must carry for injected MCP servers. It returns an error when two servers set one key to different values.

### Changed

- `CodexMCPArgs` does not render secret values. A stdio server lists its env keys in `env_vars`. A url server maps each header to an `AGENTWIRE_MCP_<SERVER>_<HEADER>` env var in `env_http_headers`. The codex driver puts those values in the process env. A caller that starts codex itself must also merge `CodexMCPEnv`.

### Fixed

- Codex no longer drops the headers of an injected url server.

## [v0.3.1] - 2026-09-27

### Added

- `ClaudeMCPConfig`, `CodexMCPArgs`, and `OpenCodeConfigContent` render injected MCP servers outside a launch, so a consumer that starts the harness itself (the trebi pane runtime) writes the same config as the CLI runtime.

## [native/v0.2.3] - 2026-09-27

### Fixed

- The native driver tracks its open tool sets by id, so a session that opens and closes several sets never compares `ToolSet` values.

## [v0.3.0] - 2026-09-26

### Added

- The `native` harness constant and the `agentwire.Credentials` type. A consumer registers an in-process driver with `Runtime.SetDriver(agentwire.Native, drv)`; the root module ships no loop.
- `agentwire.Detector` lets a driver answer `Detect` without a binary. The `native` driver uses it.
- `Detection.Ready` folds `Supported && Auth == AuthOK` into one field for pickers.
- The `native` module (`github.com/trebi-ai/agent-wire/native`): an in-process loop that folds one provider stream per turn into message parts, and runs tools, approvals, skills, an MCP session, and a summary compactor. It keeps one message log per session in a `FileStore` that also reads the legacy trebi llm.Message lines.
- The provider modules `native/provider/anthropic` (official SDK, thinking and web search) and `native/provider/openai` (chat completions over any OpenAI-compatible endpoint).
- `StartRequest.Credentials` carries the provider credentials of a native session.

## [v0.2.2] - 2026-09-26

### Fixed

- Claude: the phantom tool start keyed by the control `request_id` no longer produces a tool event with no result. A tool start without a matching result settles as cancelled at turn end.
- Claude: `Permission.ToolUseID` carries the tool-use id, so one UI answer matches one tool call.
- Claude: a result or exit cancels the open permission requests.
- Detect: the auth probe caches, and `Runtime.InvalidateDetect` drops the cache after a login or logout.

## [v0.2.1] - 2026-09-26

### Fixed

- The operator default model resolves for OpenCode 2 sessions.

- Initial extraction of the harness subprocess runtime from trebi `internal/runtime/cli` into a public library.
- One event model over five vendor protocols: Claude stream-json, Codex app-server, OpenCode serve, ACP (Copilot, Cursor, Gemini) and pi RPC. Every harness emits the same event vocabulary and the same terminal `EventExit`.
- Launch builder. The caller describes the session in `StartRequest`; the library builds the vendor command for new and resumed sessions, and maps model, effort, home, permissions, MCP servers, skills and instructions per harness.
- `PermissionPolicy`: one policy (`ask`, `auto_edit`, `auto`, `inherit`) for every harness, mapped onto the vendor's own mechanism. A request the policy does not answer becomes an `EventPermission`.
- `docs/compat.md` records the Phase 0 vendor spike: the exact binary versions, the command behind every verdict, and the surfaces that were confirmed, refuted, or could not be run without a live model turn.
- MCP injection per session (`StartRequest.MCPServers`), rendered per harness. Injection adds to the user's own servers.
- Skill injection per session (`StartRequest.Skills`), with three strategies: native load, overlay config dir, and an index in the instructions.
- Per-session instructions (`StartRequest.Instructions`), rendered per harness.
- Harness detection (`Runtime.Detect`): binary resolution, version floor, and best-effort login state.
- Crash ledger. `Runtime.Reconcile` kills positively matched leftover children from a previous process and never touches a reused pid.
- Shared JSON-RPC client in `internal/jsonrpc`, used by the Codex and ACP drivers, with number and string ids, and with waiter cleanup on timeout, cancel and send error.
- Go-native wire with no runtime SDK dependency. The vendor SDKs are a test-time fixture oracle only.
- `OpenCode2`: the OpenCode 2.x HTTP surface, spoken by the `opencode2` beta binary. Every route lives under `/api` behind the server's basic auth, responses carry a `{data: …}` envelope, events carry their payload under `data`, and a turn ends with `session.execution.succeeded` instead of `session.idle`. Sessions, prompts, per-session model pins, per-session instructions, permissions, attachments and interrupts all work. `OpenCode` (1.x) is unchanged, and both harnesses are selectable side by side.
- OpenCode 2.x classifies a failure from the vendor's structured error type (`provider.auth`, `provider.quota`, `provider.rate-limit`, `provider.internal`, …) before falling back to the shared text and status rules.

### Fixed

- Claude: an auto-answered `can_use_tool` control request emitted a second tool `started` event keyed by the control `request_id` (a UUID). Nothing completed that id, so every auto-allowed tool left a phantom chip in a transcript, a duplicate of the real one, and one leaked id disabled stall detection for the rest of the session. The driver no longer emits a tool event on the auto-answer path: the `tool_use` block already announced the start, and the `tool_result` completes the same id. On `result` and on process exit the driver closes every tool still open as `cancelled`, and the tracker clears its in-flight table on `result` and `exit`.
- `Permission` events carry `ToolUseID` when the vendor supplies it, so a consumer can join an approval card to its tool chip.
- `Detect` caches the vendor login probe per harness and binary behind a TTL (`Options.AuthCacheTTL`, default 5 min, negative disables) with single-flight on a miss. A consumer calls `Runtime.InvalidateDetect(harness)` after a login or a logout. Repeated `Detect` calls no longer spawn a process.
- Wire framing. A frame larger than `MaxFrameBytes` emits `EventError` with code `frame_too_large` and parsing continues instead of stalling the child on a full pipe.
- OpenCode 2: a session created without a model inherited a provider default that could point at an unusable credential. An expired Anthropic OAuth token answered every prompt with "OAuth access token is invalid", while the vendor CLI, which resolves the operator's own default, ran the same prompt. The driver now resolves that default from `~/.config/opencode/opencode.json` (a `provider/model` string, or the 2.x `{providerID, model}` object) when the caller pins no model.
- `EventExit` is delivered after `Close`, instead of being dropped by the emit select.
- A failed handshake is returned as an error from `Runtime.Start`, not just as an `EventError`.
- Driver defects carried over from the trebi copy: request waiter leaks, the reused ACP prompt id, the Codex interrupt id, user text parsed as assistant text on OpenCode, model and variant lost on OpenCode prompts, the ACP turn-result flag not reset per turn, and the tracker entry for a tool with no id.
- Classification. A bare HTTP status number (`401`, `429`, `503`) matches only in error context, so ordinary prose such as "I read 429 files" no longer classifies as a limit error.
- Claude never received `--permission-prompt-tool stdio`, so the CLI answered prompts itself and never sent `can_use_tool`. The flag is now part of the permission policy, and it is kept in every mode, including `inherit`.
- OpenCode: the session's done channel was never created, so every finished session panicked while closing it.
- OpenCode: the `/event` stream was opened once per server with no directory, but OpenCode scopes its event bus by directory. A session whose working directory differed from the server's received no events at all and hung until the caller gave up. The stream is now opened per session directory, before the session is created.
- OpenCode: the event stream is now awaited before the session is created, and OpenCode 2 reports the session itself instead of waiting for the bus. The stream connection was started in a goroutine, and the session was routable only after the create answered, so `session.created` could be published before the stream was live, or before the session was subscribed. Either way the caller saw no init event. Affects both wires; OpenCode 1 keeps its bus-driven init, and OpenCode 2 emits it from the driver.
- The live tier takes `AGENTWIRE_LIVE_MODEL_<HARNESS>` (or `AGENTWIRE_LIVE_MODEL`) to pin a model, so the gate measures the library and not an unavailable account default.
- Codex: an app-server request for a method the library cannot answer is refused with `-32601` instead of being turned into a permission event the peer cannot use.
- `Runtime.Detect` reports the fake harness as always supported. It has no vendor binary and no login, so it can never be "not installed".
- The `.cmd`/`.bat` shim refusal moved into portable code, so the message is the same on every platform and the check is compiled everywhere.
- `go.sum` was missing the `/go.mod` hashes of `golang.org/x/sys` and of the test-only dependencies. A build with `-mod=readonly` on Windows failed to load the module graph, because only the Windows build tag imports `golang.org/x/sys`. The Windows job is out of the CI matrix; the Windows build is checked with `GOOS=windows go vet ./...`.

### Changed

- `Runtime.SetDriver(h, nil)` now restores the built-in driver for that harness instead of removing it. A caller that injects a driver for a test can always get back to the default table.
- `PermissionInherit` adds no permission-mode flag, so the operator's own harness configuration decides, while the host prompt callback stays installed.
- `internal/proc.Proc.Wait` returns `(exitCode int, err error)`.
- The OpenCode server pool is keyed by wire as well as binary, environment and extra arguments, so an `opencode` and an `opencode2` session never share a server.
