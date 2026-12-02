# Architecture

This document covers muxd's internal architecture for contributors.

### Role names in code

User-facing text uses the product role names. Older package and type names differ:

| Product name | Meaning | Names in code |
|---|---|---|
| Terminal client | `muxd` TUI | `tui`, `app` |
| Hub | `muxd hub`, or the built-in Hub in `muxd start` | `hub` |
| Worker | Machine where tools run and project files live | `daemon`, hub "node" (`/nodes`, `nodes` table) |
| Agent | Autonomous Slack assistant on the Hub (email and SMS planned) | hub "worker" (`/workers`, `workers` table) |

## Project Structure

muxd uses `internal/` sub-packages organized by domain. `main.go` is pure wiring; all logic lives in packages. The dashboard's React source is in `web/src` and is bundled into `internal/hub/static/react/app.js`.

| Package | Purpose |
|---|---|
| `app` | Runs the terminal and the `muxd` subcommands that need it |
| `roles` | CLI role wiring: `muxd start`, `muxd hub` (its startup summary and the `muxd hub service` systemd unit), `muxd worker`, setup, sign-in, autostart of the built-in Hub and worker |
| `tui` | Bubble Tea terminal: transcript, input, slash commands, help, pickers, status line |
| `cliui` | Shared colors for plain (non-TUI) command output |
| `hub` | Hub server: accounts (passwords or OIDC), worker access, model settings, session routing, agents, dashboard |
| `daemon` | Worker server: sessions, the SSE event stream, file endpoints, lockfile, `DaemonClient` |
| `agent` | Multi-turn agent loop, independent of any UI: submit, retry, compaction, tool execution |
| `provider` | LLM provider clients, model aliases, pricing, classified `ProviderError` |
| `tools` | Tool definitions and execution, workspace path checks, scheduled tool jobs |
| `mcp` | MCP server manager and tool discovery |
| `lsp` | Minimal language-server client used by the LSP tool |
| `store` | SQLite persistence for sessions, messages, compactions and scheduled jobs |
| `config` | Config and data directories, preferences, credentials, logging |
| `domain` | Shared types and the slash-command catalog (no internal imports) |
| `checkpoint` | Git-based undo and redo |
| `permissions` | Tool approval policies |
| `sse` | Shared SSE parsing |
| `codex` | Runs an installed Codex CLI |
| `docread` | Reads PDF, Word, PowerPoint, Excel and HTML documents as text |
| `machine` | The worker's machine for its Hub page: host facts and live processor, memory, disk, network, GPU, drive and process figures (gopsutil; process names only, never arguments). Served by the worker at `GET /api/system` and relayed to admins by the Hub at `GET /api/hub/nodes/{id}/system` |
| `diff` | Line diffs for edit previews |
| `repomap` | Repository symbol map for the system prompt |
| `projectrules` | Loads AGENTS.md, CLAUDE.md and MUXD.md |
| `prompts` | Versioned prompt library |
| `skills` | Discovers local Agent Skills |
| `netutil` | Small network helpers |
| `hubtrust` | Which Hub certificates terminals and workers trust: fingerprints, per-Hub pins, connect codes |

Each source file stays under 500 lines, tests included.

### Dependency Graph (no cycles)

Internal imports only, as reported by `go list`. Packages with no internal imports (`domain`, `permissions`, `cliui`, `codex`, `diff`, `docread`, `lsp`, `netutil`, `projectrules`, `prompts`, `repomap`, `skills`) are leaves.

```
main      -> app, cliui, roles
roles     -> agent, checkpoint, cliui, config, daemon, domain, hub, hubtrust, netutil, provider, repomap, store, tools
app       -> codex, config, daemon, provider, roles, tools, tui
tui       -> config, daemon, diff, docread, domain, hub, mcp, permissions, prompts, provider, skills, store, tools
hub       -> config, domain, hubtrust, provider, sse, store
daemon    -> agent, codex, config, docread, domain, hubtrust, mcp, netutil, provider, sse, store, tools
agent     -> checkpoint, config, domain, mcp, permissions, projectrules, provider, store, tools
mcp       -> provider, tools
tools     -> config, diff, docread, lsp, provider
sse       -> provider
hubtrust  -> config
store     -> config, domain
config    -> domain, permissions
provider  -> domain
checkpoint-> permissions
```

## Bubble Tea Model

muxd's TUI is built with [Bubble Tea](https://github.com/charmbracelet/bubbletea). The core pattern:

- **`tui.Model` struct**: single source of truth for all UI state (messages, input buffer, streaming state, etc.).
- **`Update(msg)`**: dispatches on message types. Keys are handled by `handleKey()`, slash commands by `handleSlashCommand()`, stream events by dedicated handlers.
- **`View()`**: pure render function, no side effects. Renders the input prompt, status footer, completion menu, and any in-progress streaming content.
- **Full-screen layout**: the terminal runs in the alternate screen with mouse tracking. Finished content is appended to its own scrollable transcript (`ChatViewport`) with `PrintToScrollback`; `layout()` sizes the transcript, working line, input and status rows for both `Update` and `View`. When you scroll up, a "Back to bottom" pill appears (click it, or press Esc or End).

Custom message types are defined in `tui/messages.go`:

- `StreamDeltaMsg`: a text chunk from the streaming response
- `StreamDoneMsg`: stream completed (carries token counts, stop reason)
- `ToolStatusMsg`: tool started executing on the server
- `ToolResultMsg`: tool finished executing
- `TurnDoneMsg`: full agent turn complete (server-driven)
- `AskUserMsg`: agent's ask_user tool needs user input
- `PasteMsg`: clipboard paste result
- `ClipboardWriteMsg`: clipboard copy result

## Client/Server Architecture

muxd uses one executable. `muxd` opens the Bubble Tea terminal, `muxd hub` starts a shared coordinator, and `muxd worker` runs sessions and tools on a worker host. On one machine, `muxd start` runs the Hub and its built-in worker in the same process. The Hub serves the browser dashboard. See the [user guide](unified-guide.md) for setup.

### Hub Architecture

```
Terminal / browser --> Hub --> Worker A (project A)
                            --> Worker B (project B)
```

- A shared Hub authenticates members with built-in username/password accounts (argon2id) or, when configured, through OpenID Connect; never both. Workers enroll with a one-time pairing code and heartbeat under their own identity.
- The Hub records session ownership and checks access before forwarding session requests to the selected worker.
- A worker runs tools in its own project. For a hosted model, it streams inference through the Hub, where the provider key is stored. The Hub checks a key with the provider before saving it (`internal/hub/hosted_model_check.go`), and turns a provider failure into a plain cause for the member while logging the provider's error (`internal/hub/hosted_failure.go`).
- **Session permission overrides.** On a shared Hub, the terminal's `/permissions` posts to `/api/sessions/{id}/permissions`. The Hub refuses `full-auto` unless the member is the owner or an admin (`internal/hub/account_session_permissions.go`), and the worker's `agent.Service` keeps the override for that session only, without touching the saved mode.
- **Hosted model grants.** Each turn on a hosted model gets an execution grant. A call that passes the grant check renews it for 20 minutes, capped at 4 hours from issue (`hostedExecutionCap` in `internal/hub/hosted_inference.go`); a closed or expired grant is never revived.
- **Sessions on the dashboard.** Your sessions (`/access/sessions`) and the admin Sessions page (`/sessions`) share one list and detail layout (`web/src/session-list.tsx`). The Hub reads details and conversations from the worker on demand, and `internal/hub/session_live.go` relays a running turn's event stream to the browser, filtered to status, "changed", reply text and tool starts (never thinking or tool output). Rename and delete go to the worker (`internal/hub/session_manage.go`): members at `/access/sessions/{worker}/{id}/rename|delete`, admins at `/sessions/{worker}/{id}/rename|delete`; the Hub then updates or drops its `hub_auth_sessions` row.
- **Worker machine view.** The worker page polls `GET /api/hub/nodes/{id}/system`, which the Hub relays from the worker's `GET /api/system` (package `machine`).
- The built-in Hub's worker registration and proxy endpoints accept only its private loopback credential and are refused on a shared Hub.
- **Hub dispatch.** An enrolled worker calls `GET /api/worker/peers?session=<id>` and `POST /api/worker/dispatch` with its pairing credential. The Hub looks up the session's owner, checks the target is granted to them and online, creates a session on the target owned by that person (with `dispatch_depth` and `dispatched_from` recorded in `hub_auth_sessions`), issues a hosted inference grant if needed, submits the prompt, and returns the collected reply in one JSON response. The worker role wires these into the `hub_discovery` and `hub_dispatch` tools only when enrolled with a shared Hub (`internal/roles/hub_dispatch.go`); otherwise the tools are not offered to the model. See [security](security.md#hub-dispatch) for the checks and limits.

### Lockfile Discovery

For localhost, the terminal uses the profile's discovery files to find the built-in Hub and worker. If needed, it starts them in a background process. The Hub can start before the worker so the owner can configure the first model in the dashboard.

### SSE Event Flow

```
TUI -> POST /api/sessions/{id}/submit -> daemon
daemon -> agent.Service.Submit() -> runs agent loop
agent loop -> emits agent.Event callbacks -> daemon converts to SSE
SSE events -> DaemonClient.Submit() parses -> sends tea.Msg to TUI
```

- **Keepalive.** The worker writes `: keepalive` every 15 seconds on a turn's stream. Once the client has seen one, a stream silent for a minute counts as dead (`internal/daemon/client_stream_watch.go`). A stream that ends without the worker's `done` event returns `ErrTurnInterrupted`, so the terminal says the turn was cut off instead of showing it as running. Workers that never send keepalives are never timed out.
- **Cancel, then submit.** `POST /api/sessions/{id}/cancel` waits up to 8 seconds (`cancelWaitLimit`) for the turn to stop and answers `stopping` if it has not. The client's submit retries a busy session for up to 20 seconds (`busyWaitLimit`) before it reports that the previous turn is still stopping.
- **Pipeline progress.** While the `parallel` tool runs, the worker sends `pipeline_progress` events (each task's state, elapsed time and activity, never its output). They pass through the Hub and drive the terminal's pipeline view (`internal/tui/pipeline.go`).

## Agent Loop

The `agent.Service` (in `internal/agent/`) handles multi-turn tool use independently of any UI:

```
Submit -> persist user message -> compact if needed -> stream from the provider
  stop_reason end_turn -> done
  stop_reason tool_use -> git checkpoint -> run tools -> persist results -> stream again
```

Key details:
- Tools are executed **in parallel** by default, **sequentially** when `ask_user`, `plan_enter`, `plan_exit`, or `task` is present.
- The agent loop is capped at **60 iterations** (`LoopLimit`) to prevent runaway behavior.
- Cancellation via `Cancel()` stops at the next safe point.
- Checkpoints are created before each tool-use turn.
- **Plan mode**: When active, write tools (`file_write`, `file_edit`, `bash`, `patch_apply`) are excluded from the tool list sent to the provider. The agent can only read and search.
- **Sub-agents**: The `task` tool spawns a fresh `agent.Service` with no store (no persistence), no git, and `isSubAgent=true`. Sub-agents have all tools except `task` (prevents recursion). They run synchronously and return their output.
- **Parallel pipeline**: The `parallel` tool runs up to 8 sub-agent tasks as a dependency graph (at most 4 layers). Each task runs under its own deadline (`DefaultPipelineTaskTimeout`, 10 minutes) inside an overall one (`DefaultPipelineTimeout`, 30 minutes) in `internal/agent/pipeline.go`. A failed or timed-out task skips only its dependents, and finished tasks keep their results (up to 8 KB each).
- **ToolContext**: Each tool execution receives a `*ToolContext` providing access to shared agent state: the working directory, the todo list, plan mode flag, and the sub-agent spawn callback.

## Streaming

muxd supports streaming from all providers (Anthropic, OpenAI, Ollama, and OpenAI-compatible providers like Fireworks, Grok, Mistral, ZAI):

### Anthropic SSE Streaming

1. POST request with `stream: true` to `/v1/messages`.
2. Line-by-line parsing with `bufio.Scanner`.
3. Events: `content_block_start`, `content_block_delta`, `content_block_stop`, `message_delta`, `message_stop`.
4. Text deltas emitted via `EventDelta` callback.
5. Tool use blocks accumulate JSON incrementally, parsed on `content_block_stop`.

### OpenAI SSE Streaming

1. POST request with `stream: true` to `/v1/chat/completions`.
2. Same line-by-line SSE parsing.
3. Handles `tool_calls` in delta format, accumulating JSON arguments.

### Ollama Streaming

1. POST request to `/api/chat` with `stream: true`.
2. Newline-delimited JSON responses.
3. Converts Ollama's message format to the internal ContentBlock representation.

### Progressive Flush (TUI)

During streaming, long responses are progressively flushed into the transcript:

1. Text deltas accumulate in `streamBuf`.
2. `flushStreamContent()` checks for safe flush points (paragraph boundaries).
3. `FindSafeFlushPoint()` verifies the point isn't inside a code fence.
4. Safe content is rendered and appended to the transcript.

## Session Persistence

### SQLite Schema

**sessions** table:
- `id` (UUID), `project_path`, `title`, `model`
- `total_tokens`, `input_tokens`, `output_tokens`, `message_count`
- `created_at`, `updated_at`

**messages** table:
- `id` (UUID), `session_id` (FK), `role`, `content`, `content_type`
- `tokens`, `created_at`, `sequence`

`content_type` is either `text` (plain string) or `blocks` (JSON array of content blocks, used for tool_use/tool_result messages).

The database uses **WAL mode** for concurrent read performance and has **foreign keys** enabled. Schema migrations run on startup with `IF NOT EXISTS` guards and `ALTER TABLE ADD COLUMN` with ignored errors for forward compatibility.

### Auto-titling

After the first assistant response, the session title is set to the first user message, truncated to 50 characters.

## Context Compaction

Compaction is tiered and measured against the model's context window (`compactionThresholds` in `internal/agent/compact.go`). It runs before each API call (`compactIfNeeded`).

1. **Tier 1**, above `tier1_percent` of the window (default 65%): tool results in older messages are shortened. No model call.
2. **Tier 3**, above `tier3_percent` (default 85%): the head (first user and assistant exchange) and a tail of roughly `tail_token_percent` of the window (default 30%, starting on a user message) are kept, and the dropped middle is summarized by the model (topics, files modified, tools used, key decisions, current task). On a model error, a placeholder notice replaces the middle.

The summary is persisted via `SaveCompaction` so resumed sessions restore the LLM-generated context. The `compactIfNeeded` method handles this flow and runs automatically before each API call in the agent loop.
