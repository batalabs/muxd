<p align="center">
  <img src="assets/muxd_logo_512.png" alt="muxd logo" width="160">
</p>

<h1 align="center">muxd</h1>

<p align="center">
  <b>An open source AI coding agent for your terminal, on one computer or across a team.</b>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/status-early%20release-orange" alt="Early release">
  <a href="https://github.com/batalabs/muxd/releases"><img src="https://img.shields.io/github/v/release/batalabs/muxd?include_prereleases&label=version" alt="Version"></a>
  <a href="https://github.com/batalabs/muxd/commits/main"><img src="https://img.shields.io/github/last-commit/batalabs/muxd" alt="Last commit"></a>
  <a href="#build-from-source"><img src="https://img.shields.io/badge/Go-1.26.11+-00ADD8?logo=go&logoColor=white" alt="Go 1.26.11+"></a>
  <img src="https://img.shields.io/badge/platform-windows%20%7C%20linux%20%7C%20macos-8A2BE2" alt="Windows | Linux | macOS">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license"></a>
</p>

<p align="center">
  <img src="assets/screenshots/terminal-session.png" alt="A muxd session: grouped tool output, an inline diff, a formatted answer and a suggested next prompt" width="900">
</p>

muxd reads your code, edits files, runs commands and answers in rich text, all from the terminal. It is one program with three roles:

- **Terminal** (`muxd`): where you chat with the agent.
- **Hub**: sign-in, models, worker access and the browser dashboard.
- **Worker**: runs the agent and its tools next to your project files.

On one computer, `muxd` starts a built-in Hub and worker for you. A team can run a shared Hub instead: members sign in from their terminals and use the workers and models the owner or an admin grants them.

## Quick start

Install the latest release:

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/batalabs/muxd/main/install.ps1 | iex
```

```bash
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/batalabs/muxd/main/install.sh | sh
```

Then, from your project folder:

```bash
muxd
```

The first time, muxd asks how to start. Choose **On this computer only** and pick a model right in the terminal (an Ollama model, or a provider and its API key), and the terminal opens. To join a team instead, choose **Connect to a Hub** and paste its address or connect code. Keys are kept in the operating system credential store.

Type a task and press Enter. `/help` lists every command and `/help keys` every shortcut, F4 (or `muxd dashboard`) opens the dashboard in your browser, and `muxd stop` stops the background Hub and worker. Undo and redo need the project to be a Git repository.

## Screenshots

<picture>
  <source media="(prefers-color-scheme: light)" srcset="assets/screenshots/dashboard-light.png">
  <source media="(prefers-color-scheme: dark)" srcset="assets/screenshots/dashboard-dark.png">
  <img src="assets/screenshots/dashboard-dark.png" alt="The Hub dashboard with workers, agents, recent sessions and cost">
</picture>

<table>
  <tr>
    <td width="50%"><img src="assets/screenshots/terminal-permission.png" alt="The permission dialog asking before a shell command runs"></td>
    <td width="50%"><img src="assets/screenshots/terminal-start.png" alt="The terminal start screen"></td>
  </tr>
  <tr>
    <td width="50%"><img src="assets/screenshots/dashboard-models.png" alt="The Models page with an Ollama, an Anthropic and a Z.ai Coding Plan model"></td>
    <td width="50%"><img src="assets/screenshots/dashboard-logs.png" alt="The Logs page"></td>
  </tr>
</table>

## Features

| | |
|---|---|
| **Tools** | Read, write and patch files, search, shell and background jobs, Git status, web search and fetch, document reading (PDF, Word, Excel, PowerPoint), language servers |
| **Agent** | Parallel tool calls, sub-agents (a `parallel` pipeline with live progress and time limits), a plan mode, a repo map, project memory, and `/consult` for a second opinion from another model |
| **Models** | Anthropic, OpenAI, Mistral, xAI Grok, Z.ai (pay as you go or the GLM Coding Plan), Fireworks, DeepInfra and local Ollama models |
| **Terminal** | Grouped tool summaries, inline diffs, Markdown with tables and code, suggested next prompts, file attachments with `@path`, drag to select and copy, Shift+Tab to switch the permission mode |
| **Safety** | Permission modes (`ask`, `accept-edits`, `full-auto`), chat modes (`code`, `ask`, `architect`), `/undo` / `/redo` for the agent's file changes, read tools that refuse credential files, and shell commands that run without your API keys in their environment |
| **Sessions** | Saved on the worker; resume with `/sessions`, branch with `/branch`, and automatic compaction as the context fills. On the dashboard, follow a running turn live, read the full conversation, rename or delete |
| **Project rules** | Loads `AGENTS.md`, `CLAUDE.md` and `MUXD.md`, plus Agent Skills and a versioned prompt library |
| **MCP** | Your servers from `~/.config/muxd/mcp.json`; a project's `.mcp.json` runs only after you allow it, and again after it changes. MCP tool calls ask first unless the mode is `full-auto` |
| **Team Hub** | Password or OpenID Connect accounts, invite links, worker pairing codes, hosted models whose keys stay on the Hub, a live machine view of each worker, and hand-off of tasks to another worker |
| **Agents** | Autonomous Slack agents run from the Hub, with an activity feed for review |
| **Codex** | `muxd run --engine codex` runs a single read-only prompt through your installed Codex CLI (`muxd run --help`) |
| **Mobile** | [iOS app](https://apps.apple.com/us/app/muxd/id6759869997) that pairs with a worker by QR code (`/qr`) |

## For teams

A shared Hub runs on a server behind an HTTPS reverse proxy that forwards to `127.0.0.1:4097`:

```bash
export MUXD_HUB_PUBLIC_ORIGIN=https://hub.example.com
muxd hub
```

On first start it prints a one-time setup code. Open `https://hub.example.com/setup`, enter the code and create the owner account. Then, from the dashboard:

1. **Members**: create invite links for your team (or use OpenID Connect with the `MUXD_HUB_OIDC_*` settings).
2. **Worker access**: create a pairing code. On the worker machine, run `muxd worker join https://hub.example.com`, then `muxd worker` from the project folder. Grant the worker to members.
3. **Models**: add provider models. The Hub checks each key with the provider before saving it, and the keys stay on the Hub.

Members run `muxd setup https://hub.example.com`, approve the sign-in in the browser, and pick a worker and model.

To try a Hub in Docker, run `docker compose up -d` and read the setup code with `docker compose logs hub`. The compose file serves the Hub through Caddy at `https://localhost:8443`.

No domain or reverse proxy? `muxd hub setup` runs the Hub on a LAN IP or a VPN name such as a Tailscale address, with HTTPS from its own certificate authority, your `tailscale cert` files, or (opt-in) plain HTTP on a private network. It can run a worker on the same machine too, and on Linux with systemd it offers to run the Hub as a background service (`muxd hub service`). Devices connect with `muxd`, choosing Connect to a Hub, and paste the connect code the Hub shows; muxd checks the Hub's certificate fingerprint before it signs in. See [Run a Hub on your LAN or VPN](docs/unified-guide.md#run-a-hub-on-your-lan-or-vpn).

See the [user guide](docs/unified-guide.md#host-a-hub-and-enroll-workers) for the reverse proxy, OpenID Connect and password resets.

## Documentation

- [User guide](docs/unified-guide.md): one computer, joining a Hub, hosting a Hub, hand-off between workers
- [Architecture](docs/architecture.md): packages, the agent loop, streaming and storage
- [Security](docs/security.md): API keys, credentials and what a shared Hub can see
- [muxd.sh/docs](https://muxd.sh/docs): the website docs

## Build from source

You need [Go 1.26.11+](https://go.dev/dl/) and, for the React dashboard, [Bun](https://bun.com/docs/installation). Without the Bun step the Hub serves a simpler server-rendered dashboard.

On Linux, the `golang` package from Ubuntu's apt is too old; `sudo snap install go --classic` installs a current Go. Install Bun with `curl -fsSL https://bun.sh/install | bash`.

```bash
git clone https://github.com/batalabs/muxd.git
cd muxd
(cd web && bun install --frozen-lockfile && bun run build)
go build -o muxd .
```

Before sending a change:

```bash
go vet ./...
go test ./...
```

## License

[MIT](LICENSE)
