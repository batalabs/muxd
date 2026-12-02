# Security for muxd users

Keep API keys in environment variables or in the operating system credential store, keep the muxd config and data directories private, and never commit your config to Git.

## API keys

Environment variables keep keys out of files on disk:

```bash
# macOS / Linux
export ANTHROPIC_API_KEY="sk-ant-..."
export OPENAI_API_KEY="sk-..."
export BRAVE_SEARCH_API_KEY="..."
muxd
```

```powershell
# Windows PowerShell
$env:ANTHROPIC_API_KEY = "sk-ant-..."
$env:OPENAI_API_KEY = "sk-..."
$env:BRAVE_SEARCH_API_KEY = "..."
muxd
```

On a shared Hub, the owner or an admin adds provider keys on the **Models** page. The Hub checks each key with the provider (by listing its models) before saving it, and does not save a key the provider refuses. It stores the keys in its operating system credential store under the service `muxd Hub hosted models`, or in `~/.config/muxd/credentials.json` (mode 0600) when there is none, such as a headless Linux server running the Hub as a service. Terminal users and workers never see them. A worker uses a hosted model only through a grant the Hub issues for one turn. Each call renews it for 20 minutes, never past 4 hours from issue, and a closed or expired grant is never revived. When a hosted request fails, the Hub logs the provider's error and tells the member only the cause (rejected key, unknown model, quota, provider outage, network), never the provider's response.

Keys you set with `/config set <provider>.api_key`, the worker's `daemon.auth_token`, and the Hub's Slack tokens live in the operating system credential store under the service `muxd provider keys`, one entry per key name. Where there is no credential store they go to `~/.config/muxd/credentials.json` (mode 0600), described below. `config.json` never holds them: a key that an older muxd left there moves to the credential store at the next start, and `config.json` is rewritten atomically without it. Only if the credential store refuses the key does muxd keep it in `config.json` and print a warning, so no key is lost. An environment variable always wins over a saved key.

A worker's settings API returns API keys and tokens masked to their last four characters, so the built-in Hub's dashboard and other clients can show that a key is saved without reading it. A worker enrolled with a shared Hub gives that Hub its own credential, and refuses it on the settings and pairing routes: a shared Hub can run sessions on the worker, but cannot read or change its settings and keys or read its pairing token.

### Agent channel secrets

An agent's Slack bot and app tokens and its GitHub webhook secret are stored in the Hub's credential store (service `muxd agent secrets`, one entry per agent and secret), not in the agent database. The database keeps the agent's other channel settings, such as the Slack channel, and a marker that a token is saved. The dashboard and the agents API (`/api/workers`) show each secret only as "saved" or "not set" and never return it; the webhook secret is returned once, when the API creates the agent. A webhook whose secret is missing or cannot be read is refused. Editing an agent keeps a saved token unless you enter a new one; deleting an agent deletes its secrets. When the Hub starts, it moves secrets that earlier releases kept in the agent database into the credential store and clears them from the database; a secret it cannot save stays where it was, keeps working, and is moved at the next start or edit. Email settings stored by earlier releases are kept but unused, and their password is moved the same way.

### Worker settings on a shared Hub

A paired worker belongs to whoever runs it, so a shared Hub does not offer its settings page: the owner and admins cannot read or change its API keys, model or bind address from the dashboard. The worker page shows its status, platform, provider and model from its heartbeats. The worker's owner changes its settings with `muxd worker config` on that computer. The built-in Hub keeps the settings page for its own worker.

### Sign-in and pairing credentials

Provider keys, a terminal's Hub sign-in and a worker's pairing credential are saved in the operating system credential store (Keychain, Credential Manager, or a Secret Service such as gnome-keyring). When none is available, muxd saves them to `~/.config/muxd/credentials.json` instead, written atomically with mode 0600, and prints where it saved them. Keep that directory private. `muxd logout` and `muxd worker forget` remove the credential from both places. Set `MUXD_CREDENTIAL_STORE=file` to skip the operating system store entirely and keep every credential in that file (useful for test profiles and containers). Every call to the operating system store gives up after 3 seconds; after one times out, muxd treats the store as unavailable for the rest of the run and uses the file, so a keyring that never answers (common on headless Linux) cannot hang it. The `muxd-hub` systemd service sets `MUXD_CREDENTIAL_STORE=file` itself, since a background service has no logged-in user to unlock a desktop keyring.

### Config file

`config.json` holds preferences, not keys. Keep the muxd directories readable only by you anyway, since `credentials.json` may live there:

```bash
chmod 700 ~/.config/muxd/ ~/.local/share/muxd/
```

muxd writes `config.json` with mode 0600 and prints a warning at startup when it is readable by other users.

`config.json` lives outside your projects, so it is not committed by accident. Do not copy it into a repository.

### Leaked keys

1. Revoke the key with the provider (Anthropic console, OpenAI platform, Brave Search dashboard).
2. Create a new key and set it with `/config set anthropic.api_key <new-key>` or the environment variable.
3. Restart muxd so the old key is no longer in memory.
4. Check the provider's usage logs for activity you do not recognise.

If the key was committed to Git, rotate it first. Rewriting history is not enough once the commit has been pushed or cloned.

## Multi-user machines

Other accounts on a shared computer can read files you leave readable, and administrators can read everything. On such machines, prefer environment variables or the operating system credential store to the `credentials.json` fallback, use full-disk encryption (FileVault, BitLocker, LUKS), and do not store production keys.

## Shared Hub accounts

A shared Hub uses its own username and password accounts unless it is configured for an OpenID Connect provider; it never uses both.

- **Roles.** Each account is the **owner**, an **admin** or a **member**. There is exactly one owner: the account created with the setup code, or the configured OpenID Connect owner subject.
  - The owner and admins see every worker, session, agent, log, memory entry and setting; pair and revoke workers and grant them in Worker access; manage hosted models; and invite, remove, readmit and reset the passwords of members. Their sessions may use every worker, including through Hub dispatch and hosted models.
  - Only the owner makes a member an admin or an admin a member, and only the owner removes, readmits or resets an admin. An admin cannot act on the owner or another admin, so one admin cannot lock out the rest.
  - Nobody can remove, demote or reset the owner through the dashboard; the owner's recovery path is `muxd hub reset-password` on the Hub's computer, which works for any password account.
  - Members use only the workers granted to them and see only their own sessions.
  - `/permissions` on a shared Hub sets an override for the current session only, never the worker's saved mode, and can only loosen it. Anyone may choose `accept-edits`; the Hub refuses `full-auto` (403) unless the account is the owner or an admin.
  - Every rule is enforced by the Hub, which answers 403 with the reason; the dashboard only hides actions the Hub would refuse. A role change applies to the account's next request, without signing it out.
- **Password storage.** Passwords are hashed with argon2id (64 MiB, 3 passes, 2 threads, a random 16-byte salt per password) and stored as a PHC string in `hub.db`. The parameters are stored with each hash so they can be raised later. Passwords must be 12 to 256 characters and differ from the username; there are no other composition rules.
- **Sign-in limits.** After 5 failed sign-ins for a username within 15 minutes, that username is refused for 15 minutes. A successful sign-in clears the count. Past 60 failures a minute across the Hub, every attempt is slowed down. An unknown username costs the same work as a wrong password and gets the same message. Limits are per username, not per address, because a Hub behind a reverse proxy only sees the proxy. They are kept in memory and reset when the Hub restarts.
- **Setup code.** While the Hub has no owner, each start prints a new one-time setup code (60 random bits). Only its digest is kept, in memory. It is used once, guesses are rate limited like sign-ins, and `/setup` closes once an owner exists.
- **Invite and reset links.** Invite links work once and expire after 7 days; password reset links work once and expire after 24 hours. Only a SHA-256 digest of each link is stored, and the link is shown once, on the page that creates it. Using a reset link signs the member out of every browser and terminal; changing a password signs out every other browser and terminal. `muxd hub reset-password <username>` issues the same kind of link from the Hub's computer, for an owner who forgot their password (it works for admins and members too); it needs access to the Hub's database.
- **Request log.** Invite and reset secrets in URL paths are replaced with `[redacted]` before the Hub logs a request.
- **Terminal sign-in limits.** At most 128 terminal sign-ins can be pending on the Hub at once, and at most 8 from one client address, so one client cannot fill the Hub-wide limit. A sign-in stops counting once the terminal receives its credential or after 5 minutes. The client address is the last `X-Forwarded-For` entry set by the Hub's reverse proxy (IPv6 addresses are grouped by /64); the header is trusted only from the loopback proxy, and without it every request counts as the proxy's own address. A Hub that terminates TLS itself, or serves plain HTTP on a private network, ignores the header and uses the client's own address. Only a digest of the address is stored, with the pending sign-in.
- **Session requests.** A request body the Hub forwards to a worker, such as a submitted message, is limited to 20 MiB on both shared and built-in Hubs (room for a few large images); larger requests get 413 and never reach the worker.
- Sign-in forms check that requests come from the Hub's own address, and the session cookie is `__Host-`, `Secure`, `HttpOnly` and `SameSite=Lax` (in plain-HTTP mode, without `__Host-` and `Secure`; see [Hub network and certificates](#hub-network-and-certificates)). Passwords, setup codes and link secrets are never logged.

### Sessions in the dashboard

- **Who sees what.** Members see only their own sessions, under Your sessions and on their own session pages; the Hub checks ownership before it contacts the worker. The owner and admins see every session under Sessions. Your sessions stays personal for admins too.
- **What the Hub relays.** Session details and the full conversation are read from the worker when you open them, with the same checks. While a turn runs, the Hub relays the reply's text as it streams and the name of each tool the agent starts, with a one-line summary of its input. It never relays thinking or tool output; those appear only once stored, through the same access checks.
- **Rename and delete.** Members rename and delete their own sessions; the owner and admins any session, including terminal sessions the Hub has no record of. Both go to the worker, which must be online. A delete stops a running turn first and removes the Hub's record too.
- **Worker machine view.** The worker page's machine figures go only to the owner and admins. Processes are listed by name only, never with their arguments.

### Hub dispatch

A worker enrolled with a shared Hub can hand a task to another worker (`hub_dispatch`). The Hub decides what that worker may do, based on who owns the session that asks:

- The calling worker authenticates with its own pairing credential. A member's terminal credential or the built-in Hub's credential is refused.
- The session must be one the Hub recorded for that worker, which means a person started it through the Hub. The Hub acts for that session's owner: it lists and accepts only workers that person may use (every worker for the owner or an admin, otherwise those granted to them), never the calling worker itself, and only while the owner is an active member who still has access to the calling worker.
- The target must be online. The model must be the target worker's own model or a ready hosted model the target supports, and a hosted model gets a per-turn inference grant bound to the new session, as for any submit.
- The new session on the target is recorded as owned by the same person, so only they can open it, through the same checks as any session.
- **Loop limit.** Each session records its dispatch depth: a session a person starts has depth 0, and a dispatched session has depth 1 and cannot dispatch again. A branch keeps its parent's depth.
- **Limits.** Each person can have 2 dispatches running at once. A remote turn may run for 10 minutes, after which the Hub cancels it. Requests are capped at 64 KB, prompts at 32 KB and returned text at 48 KB.
- The dispatching agent asks before each dispatch unless the permission mode is `full-auto`. The target worker applies its own permission mode, and nothing on the dispatch path can approve on the owner's behalf: a remote approval request ends the dispatch and leaves the session waiting for its owner.

## Hub network and certificates

A shared Hub is reached in one of four TLS modes, set with `muxd hub setup` (saved in `~/.config/muxd/hub-network.json`, mode 0600) or the `MUXD_HUB_*` environment variables. See [Run a Hub on your LAN or VPN](unified-guide.md#run-a-hub-on-your-lan-or-vpn).

- **Behind a reverse proxy** (`proxy`, the default when only `MUXD_HUB_PUBLIC_ORIGIN` is set): the Hub listens on 127.0.0.1 only and accepts a request only when it comes from loopback with `X-Forwarded-Proto: https` and the public Host header.
- **Built-in certificate** (`builtin`) and **certificate files** (`files`): the Hub terminates TLS itself on its listen address. A request counts as HTTPS only because it arrived on that TLS listener; `X-Forwarded-Proto` and `X-Forwarded-For` are ignored, and per-client limits use the client's own address.
- **Plain HTTP on a private network** (`http-private`, opt-in): no encryption of its own. The Hub refuses to start unless its listen address, and its public address when that is an IP, is loopback, RFC 1918, CGNAT 100.64.0.0/10 (Tailscale), IPv6 unique-local fc00::/7 or link-local; "every interface" (0.0.0.0, ::) is refused. It prints a warning at each start. The session cookie drops the `__Host-` prefix and `Secure`, which browsers require for plain HTTP; it stays `HttpOnly` and `SameSite=Lax`, and sign-in forms still check the `Origin` header. Passwords, cookies, terminal credentials and session content cross the network in the clear, so the VPN's encryption is the only protection: anyone who can reach the Hub's address on that network can read and change the traffic. Terminals allow an `http://` Hub only when every address its name resolves to is private. OpenID Connect is not available in this mode.

In every mode the Hub checks the Host header against its public address, and forms check `Origin` against it. The listen address and the public address are separate settings.

### The built-in certificate authority

On first start in `builtin` mode the Hub creates an ECDSA P-256 certificate authority in `~/.local/share/muxd/hub-tls/`: `ca.pem` (the CA certificate, valid for 10 years) and `ca-key.pem` (its private key, written with mode 0600). The key never leaves that directory and the Hub process; it is not sent to clients, not shown in the dashboard and not logged. The Hub's server certificate (`server.pem`, `server-key.pem`, 0600) covers the public address and the extra names the owner lists, lasts 90 days, and is replaced on the next connection once less than 30 days remain, or when the names change. Back up `hub-tls/` with the Hub's database: a lost or replaced CA makes every device confirm a new fingerprint. A damaged CA key stops the Hub with an error instead of silently creating a new CA.

The dashboard's **Settings → Network** (owner and admins) shows the certificate and its SHA-256 fingerprint, offers the CA certificate for download (the public certificate only, at `/network/ca.pem`, which needs no sign-in because it is not a secret), renews the server certificate, and saves address or mode changes for the next restart.

In `files` mode the Hub reads the owner's certificate and key at start and again whenever either file changes (checked at most every 30 seconds), so `tailscale cert` or certbot renewals need no restart. A pair that fails to load, for example while half written, is ignored and the working certificate stays in use.

### Trusting a Hub from a terminal (pinning)

A terminal trusts a Hub's certificate when the operating system's roots verify it. Otherwise it shows the certificate's SHA-256 fingerprint (of the Hub's CA, or of the top certificate the Hub sends) with the Hub address and asks the user to compare it with what the Hub printed or shows on its Settings page. `--fingerprint` and a connect code supply the expected fingerprint instead, and a mismatch is refused. Nothing is sent to the Hub, credentials included, until its certificate is trusted.

The confirmed certificate is saved per Hub origin in `~/.config/muxd/hub-pins.json` (mode 0600; pins are not secrets). Every connection the terminal makes to that origin, sign-in, worker list, sessions, event streams and worker traffic proxied through the Hub, trusts only the system's roots plus that one certificate, and still checks the host name. A different certificate is refused with an explanation of how to confirm the new one (`muxd setup <address> --fingerprint <new>` or `--repin`); it is never accepted silently. Pinning replaces adding the Hub's CA to the operating system trust store, which muxd never does.

A connect code (`muxd1:...`) carries only the Hub's public address and, for the built-in CA, its fingerprint, with a checksum so a mistyped code fails. It holds no credential; anyone may see it.

### Workers and the Hub's certificates

A worker joining a Hub confirms the Hub's certificate the same way and saves the pin, which its connections to the Hub then use. With the built-in CA, the worker sends a certificate request at pairing; the Hub signs a 90-day certificate for the host of the worker address the owner approved in the pairing code, never one the worker names, and the worker renews it with its own credential before it expires. The worker's key is created on the worker, saved in `~/.local/share/muxd/worker-tls/` with mode 0600, and never sent anywhere. The Hub connects to workers trusting the system's roots plus its own CA.

The Hub accepts a plain-HTTP worker address only for the worker it runs in its own process: that worker is enrolled by the Hub itself, registers only through a separate listener on 127.0.0.1 that serves nothing but the worker routes, and is reached only on a loopback IP. A pairing code for a plain-HTTP address is refused, and a remote worker's registration on that loopback listener is refused because its enrollment is not the local one. The same-machine worker still authenticates with its own credential, replaced at each Hub start.

## Built-in local Hub

`muxd start` runs a Hub that listens only on 127.0.0.1. It authenticates its own worker and the CLI on the same computer with a random credential created at each start. The credential is written to the Hub's discovery file in `~/.local/share/muxd/`, never shown or typed, and accepted only by the built-in Hub, never by a shared Hub. `muxd dashboard` opens the browser with a one-time link instead.

## What the agent can access

muxd runs with your user's permissions. In the project directory it can read, create, edit, and delete files and run shell commands, subject to the permission mode (`/permissions`).

Some things stay out of reach even so:

- **Credential files.** The read tools (`file_read`, `grep`, `glob`, `list_files`) refuse, and directory listings skip, `.env` and `.env.*` (except `.example` and `.sample` files), SSH and GPG keys, `.netrc`, `.git-credentials`, `.pypirc`, your home `.npmrc`, and the AWS, Azure, gcloud, kube, Docker and GitHub CLI credential files. Shell commands that name them need approval in every mode.
- **Internal addresses for `web_fetch`.** It refuses loopback, link-local (including cloud metadata at 169.254.169.254), private and carrier-grade NAT addresses, checked on the address actually connected to, so DNS tricks and redirects cannot get around it. `http_request` can reach them, since it asks before it runs.
- **Keys in the environment.** Shell commands, background commands, custom tools and `git_status` run without variables whose names end in `_API_KEY`, `_TOKEN`, `_SECRET`, `_PASSWORD`, `_PRIVATE_KEY` or `_SECRET_ACCESS_KEY`, or start with `MUXD_`, `ANTHROPIC_` or `OPENAI_`. A command that needs a token, such as `gh` with `GH_TOKEN`, has to get it another way, for example `gh auth login`.

File tools refuse paths inside muxd's own config and data directories (`~/.config/muxd/`, `~/.local/share/muxd/`) and Codex's state directory.

To keep secrets out of the model's context, do not ask muxd to read `.env`. Give it a `.env.example` with placeholder values instead.

## MCP servers

MCP servers in your own `~/.config/muxd/mcp.json` are trusted and start with the worker. A project's `.mcp.json` comes with the repository, so a cloned project could list any command, or send environment secrets such as `${ANTHROPIC_API_KEY}` to a URL of its choosing. The worker therefore starts none of a project's servers, and expands none of its `${VAR}` references, until you allow that file. When you open a session on a local worker, the terminal shows each server's command or URL and the names (never the values) of the environment variables it reads, and asks "Allow this project's MCP servers?". Allow starts them for your next message; Don't allow is remembered, so muxd stops asking; Esc decides later and the question returns next launch. You can also review and decide on the worker's computer with `muxd worker mcp` (`list`, `allow`, `deny`), which is also how you decide later after a Don't allow. The decision is stored in `~/.config/muxd/mcp_trust.json` (mode 0600) against the file's absolute path and SHA-256, so any change to `.mcp.json` asks again. Servers allowed earlier keep running until the worker restarts. Through a shared Hub, a member's terminal only shows that approval is waiting: the servers would run under the worker owner's account, so only `muxd worker mcp` on that computer can approve them.

Starting a server does not approve its tools. muxd cannot tell what an MCP tool does, so every MCP tool call asks first in `ask` and `accept-edits` modes, showing the server, the tool and its input; only `full-auto` runs them without asking. Custom tools (scripts registered with `tool_register` or in `~/.config/muxd/tools/`) are treated the same way.

## Undo checkpoints

Undo and redo checkpoints are Git objects stored under `refs/muxd/` in your project's repository. They contain file contents as they were when muxd edited them. They are local refs and are not pushed unless you push them explicitly, but anyone with access to the repository directory can read them.

## Session data

`~/.local/share/muxd/muxd.db` holds your full session history, including tool output. Keep the directory private and treat backups of it as sensitive.
