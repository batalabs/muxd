# muxd unified CLI guide

This guide covers the unified CLI built from this checkout. Build the executable from the Go checkout with `go build -o muxd.exe .` on Windows or `go build -o muxd .` on Linux. If it is outside your PATH, run it by its full path. To include the React dashboard, run `bun install --frozen-lockfile` and `bun run build` in `web` before building the executable. Without that step the Hub serves a server-rendered dashboard with the same sections.

One executable has three roles, plus a browser dashboard:

- **Terminal client** (`muxd`): send prompts and resume sessions. On a shared Hub, pick a worker and one of its available models.
- **Hub**: sign-in, access, model configuration, and session routing. `muxd hub` runs a shared Hub for a team. `muxd start` runs the built-in Hub and a worker together on one computer.
- **Worker**: where tools run and project files live. A shared worker pairs with a one-time code (`muxd worker join <hub-url>`). A session stays with its selected worker and workspace.
- **Dashboard**: served by the Hub. The owner and admins configure models and worker access. Members see the sessions they own.

Configure model providers in the dashboard, not in the terminal.

## Use muxd on one computer

In PowerShell:

1. Run `muxd setup localhost` to use the built-in Hub on this computer.
2. In your project folder, run `muxd start`. It stays in the foreground and prints startup output. On a fresh profile the Hub starts before a model is configured and waits.
3. In a second window, run `muxd dashboard`. Under **Models**, add an Ollama model or a provider model with its API key. The first model you add becomes the default, and the worker starts.
4. Run `muxd` in the second window to open the terminal.

You can also skip `muxd start` and run `muxd` directly. It starts the built-in Hub on demand. On a clean profile, `muxd` first asks how to start: **On this computer only** sets up a model right in the terminal (the same questions as `muxd worker config`), and **Connect to a Hub** takes a shared Hub's address or connect code. A profile that still needs a model without that choice, such as after `muxd setup localhost`, opens **Models** in your browser and waits while you add one. Run `muxd stop` to stop the built-in Hub and worker for this profile.

Run `muxd setup` whenever you want to change your terminal's Hub. Enter a URL, IP address, or `localhost`. Remote Hubs use HTTPS. Open **Models** in the dashboard to add more models and choose which one is the default. Changing the default applies right away; open terminals use it from their next message. In the terminal, `/model` lists the same saved models, and choosing one makes it the default too. Removing the default promotes the next saved model. API keys are kept in the operating system credential store, or in a private `credentials.json` when there is none, and the dashboard only shows whether a key is saved. To switch projects, stop muxd and reopen it from the next project.

For a first test, open a project with a README and ask muxd to read `README.md` and summarize it. Then run `muxd dashboard` in a second terminal to confirm the dashboard opens.

| Command | What it does |
|---|---|
| `muxd` | Open the terminal client and start the built-in Hub if needed |
| `muxd setup [<hub-address> or <connect-code>]` | Choose a Hub by URL, IP address, connect code, or localhost (`--fingerprint`, `--repin`) |
| `muxd start` | Run the built-in Hub and worker in the foreground |
| `muxd dashboard` | Open the built-in Hub's dashboard in your browser, starting the Hub if needed (set `BROWSER` to choose the program) |
| `muxd stop` | Stop the built-in Hub and worker for this profile |
| `muxd login [--headless] <hub-url>` | Sign in to a shared Hub (`muxd setup` does this for you) |
| `muxd logout [<hub-url>]` | Revoke this terminal's Hub sign-in |
| `muxd hub` | Run a shared Hub in the foreground (`muxd hub --help` lists its settings) |
| `muxd hub setup` | Choose the shared Hub's address, TLS mode and same-machine worker (`--service` to install the background service without asking) |
| `muxd hub service` | Run the shared Hub in the background with systemd (Linux): `install`, `uninstall`, `restart`, `status`, `logs` |
| `muxd worker join <hub-url>` | Pair this computer as a worker with a one-time code (`--fingerprint` for a Hub with its own certificate) |
| `muxd worker` | Run a paired worker from its project directory |
| `muxd worker config` | Configure the worker's own model |
| `muxd worker forget` | Remove the saved worker credential |
| `muxd run --help` | Separate Codex integration; see the README |
| `muxd --version` | Print the installed version |

```mermaid
flowchart LR
    Terminal["Terminal client"] --> Worker
    Browser["Dashboard in your browser"] --> Hub
    subgraph Runtime["One local muxd process"]
      Hub["Hub"] --> Worker["Built-in worker"]
    end
    Worker --> Project["Your project"]
    Worker --> Model["Configured model"]
```

## Use the terminal

Type a task and press Enter. `/help` lists the commands and the main keys, and `/help keys` lists every shortcut. A few worth knowing:

| Keys | What they do |
|---|---|
| Shift+Tab | Switch the permission mode: ask, then accept-edits, then full-auto. The footer shows the mode. In a completion list it moves back instead |
| Esc or Ctrl+C | Stop the agent. Esc on a prompt you are typing clears it |
| Drag | Select text in the conversation. Letting go copies it. Drag to the top or bottom edge to scroll while you select |
| Ctrl+S | Let your terminal program select text instead of muxd (Esc to finish) |
| Ctrl+Y / Ctrl+K | Copy the last reply / the whole conversation |
| Ctrl+R | Open a past session |
| F4 | Open the dashboard in your browser |

**Stop, then send again.** After Esc you can send your next message right away. The worker waits up to 8 seconds for the stopped turn to end, and the terminal waits up to 20 seconds for the session to be free. If the turn is still stopping after that, the terminal says so; send the message again in a moment.

**A turn cut off.** If the worker restarts or the connection drops while a turn runs, the terminal says the turn ended before it finished, instead of showing it as running forever. Send the message again to continue. Workers send a keepalive every 15 seconds while a turn runs; once the terminal has seen one, a stream that stays silent for a minute counts as dropped.

**Parallel sub-tasks.** The agent can split work into up to 8 sub-tasks with the `parallel` tool. The terminal shows each sub-task's state, elapsed time and current activity while they run, through a shared Hub too. Each sub-task may run for 10 minutes and the whole set for 30 minutes. A sub-task that fails or times out skips only the sub-tasks that depend on it, and the results that did finish are kept.

**Pasting.** Large pastes are quick on Windows too, where a paste arrives one character at a time.

## Join a shared Hub

1. Ask the Hub owner or an admin for an invite link (or, on an OpenID Connect Hub, to grant your identity provider account), and for access to a worker.
2. Run `muxd` and choose **Connect to a Hub**, then paste the connect code from your invite page or the Hub's **Settings → Network**, or enter its address. You can also run `muxd setup https://your-hub.example`, or the command the Hub shows. If the Hub uses its own certificate, muxd checks its fingerprint first (see [Connect a terminal](#connect-a-terminal)). Approve the terminal in your browser.
3. Run `muxd`. In the worker picker, select the machine and project where tools should run. In the model picker, choose from the models available from the Hub. The next time you open muxd, it uses your saved Hub and sign-in.

Use `muxd login --headless https://your-hub.example` when you need to approve the terminal from another computer. Use `muxd logout` to revoke this terminal's sign-in. To switch to the built-in Hub, run `muxd setup localhost`. The browser's Signed-in devices page lets you revoke a device remotely.

Use `/workers` to choose a different worker, `/model` to choose another model on the current worker, and `/sessions` to find your sessions on that worker. Selecting a different worker or model starts a new session. You can also start one from **Your sessions** in the dashboard (**New session**, then a worker and model) and resume it from the terminal.

### Your sessions in the dashboard

**Your sessions** lists every session you opened, on all your workers, newest first, with its worker, model, tokens, cost and last activity. Filter by worker and model, or search by title, ID or folder. Click a row to open its details: the stats, a `/resume <id>` line to copy, and the last messages. The panel updates live while a turn runs, and the reply streams in under "writing…", with the tool the agent is running. **View all messages** opens the whole conversation, with tool calls as short entries you can expand. Each session also has its own page with the same details and actions.

**Rename** and **Delete** sit on the details panel and the session page. Members change their own sessions; the owner and admins change any session from **Sessions**. Both need the session's worker online, since the worker holds the session. Deleting a session that is running a turn stops the turn first.

Your sessions shows only your own sessions, for admins too.

```mermaid
flowchart LR
    User["Browser and terminal"] --> Hub["Hub · Sign-in, worker access, model catalog"]
    Hub -->|Route session| One["Worker A · Project A"]
    Hub -->|Route session| Two["Worker B · Project B"]
    One -->|Hosted inference request| Hub
    Hub -->|Hosted inference| Hosted["Hosted provider"]
    Two -->|Local inference| Local["Worker B's local model"]
```

A worker runs tools in its configured project under its operating system account and muxd tool permissions. Each session stays on its chosen worker and workspace. If that worker goes offline, resume after it reconnects or create a separate session on another worker.

### Permission modes on a shared Hub

A shared worker's saved permission mode belongs to whoever runs it. On a shared Hub, `/permissions` changes only your current session:

- `/permissions accept-edits` works for anyone.
- `/permissions full-auto` works only for the Hub owner and admins; for others the Hub refuses and says why.
- `/permissions ask` clears the override, so the session uses the worker's own mode again.

The worker's saved mode does not change, and an override can only loosen it. The override lasts while the worker keeps the session; nothing is saved in your terminal's preferences.

**Shift+Tab** switches the mode without typing a command: ask, then accept-edits, then full-auto, then ask again. The footer shows the current mode. If the Hub refuses full-auto for your account, Shift+Tab skips it from then on. In a completion list, Shift+Tab still moves back through the list.

### When a hosted model fails

If a hosted model's request fails, you see a plain cause: the provider rejected the Hub's key, the provider does not offer that model ID, a rate limit or quota was reached, the provider is having problems, or the Hub could not reach it. The provider's own response is not shown to members; the Hub writes it to its log for the owner.

Each turn gets a grant to use a hosted model. Every call renews it for another 20 minutes, so long turns keep working, but never past 4 hours from when the turn started. After that the Hub refuses the call and asks you to send the message again.

### Hand off work to another worker

On a shared Hub, the agent in your session can hand a task to another worker you have access to, for example to run a build on a Linux machine while you work on Windows. It uses two tools: `hub_discovery` lists your other workers with their status, platform, models and tools, and `hub_dispatch` sends one of them a prompt.

**Requirements**

- The worker is enrolled with a shared Hub (`muxd worker join`). On the built-in Hub, or on a worker that is not enrolled, the agent is not offered these tools.
- The session was started through the Hub (the terminal signed in to the Hub, or Your sessions). The Hub acts for the person who owns that session.
- The target worker is granted to that person and online. You can't dispatch to the worker you are on.
- The model is the target worker's own model or a hosted model that worker supports. Hosted models get a per-turn inference grant, just as when you send a prompt yourself.

**What happens**

The Hub starts a new session on the target worker in its own workspace, owned by you, and sends it the prompt. That session appears in Your sessions as "Dispatched from *worker*: *prompt*", so you can open it from the dashboard or resume it in the terminal. The Hub waits for the remote turn to finish and returns the reply to your agent.

**Permissions**

`hub_dispatch` starts an agent that can edit files and run commands on another machine, so it is treated like `bash`. In `ask` and `accept-edits` mode muxd asks first, showing the target worker and the prompt. In `full-auto` mode it runs without asking. `hub_discovery` is read-only and never asks.

The target worker applies its own permission mode. If the remote agent needs an approval, the dispatch returns early with the pending request, and the session stays open on the target, waiting. Resume it to approve or deny.

**Limits**

| Limit | Value |
|---|---|
| Dispatch depth | A dispatched session cannot dispatch again |
| Running dispatches | 2 per person at a time |
| Remote turn | 10 minutes; after that the Hub cancels the remote turn and returns the partial reply |
| Prompt | 32 KB |
| Reply | 48 KB; longer replies are cut and marked as truncated. The full transcript stays in the remote session |

## Run a Hub on your LAN or VPN

A shared Hub does not need a public domain, Cloudflare or a reverse proxy. It can serve HTTPS itself on a LAN IP address or a VPN name, such as a Tailscale address or MagicDNS name, so only devices on that network reach it. Run the setup wizard on the Hub's computer:

```bash
muxd hub setup
```

It asks for the address people will use, the address to listen on, the TLS mode, and whether to run a worker on the same machine, then saves the answers in `~/.config/muxd/hub-network.json`. Run it again to change them. Then start the Hub with `muxd hub`. For scripts, pass the answers as flags with `--non-interactive` (see `muxd hub setup --help`).

When it starts, `muxd hub` prints a summary: the address people use, the security mode, the certificate's names and expiry date, the fingerprint (built-in certificate), the listen address, the same-machine worker, the connect code for devices and, on first start, the one-time setup code for the owner account. The last line says how to stop the Hub: Ctrl+C in a terminal, or `muxd hub service uninstall` when it runs as a service.

On Linux with systemd the wizard's last question offers to run the Hub in the background as the `muxd-hub` user service, so it starts with the computer, restarts if it stops, and keeps running after you log out. It prints the Hub's startup summary, including the setup code on first start. Later, `muxd hub service status` shows it again, `muxd hub service logs` follows the output, and `muxd hub service uninstall` removes the service (settings and data are kept). Running `muxd hub setup` again rewrites the service and restarts it to apply the new answers. `muxd hub setup --service` installs it without asking, for scripts. To keep it running while nobody is logged in, muxd enables lingering for your user, or prints the one command to run when the system does not allow that:

```bash
sudo loginctl enable-linger <user>
```

`muxd hub service restart` restarts it, for example after an update. Restarting stops any turn the Hub's own worker is running, so when sessions are working it lists them and asks first; add `--yes` to skip the question. `uninstall` and `install` ask the same way. A terminal whose turn was stopped says so; send the message again to continue. While the service runs, starting `muxd hub` by hand stops with a message that a Hub is already running; stop the service first. The service writes to the systemd journal, so `journalctl --user -u muxd-hub` shows the Hub's log too. A background service has no logged-in user to unlock a desktop keyring, so the service keeps its credentials in `~/.config/muxd/credentials.json` (it sets `MUXD_CREDENTIAL_STORE=file`).

| TLS mode | What it does | Devices need |
|---|---|---|
| Built-in certificate (default) | HTTPS with the Hub's own certificate authority, created on first start. The server certificate covers the public address and any extra names you list, and renews itself before it expires | To confirm the certificate fingerprint once, or the connect code |
| My certificate files | HTTPS with a certificate and key you supply, such as from `tailscale cert` or Let's Encrypt. Renewed files are picked up within a minute, without a restart | Nothing, when the certificate is publicly trusted |
| Plain HTTP on a private network | No encryption of its own. Refused unless the Hub listens on a loopback, private (10/8, 172.16/12, 192.168/16), Tailscale (100.64/10), IPv6 unique-local or link-local address | A VPN that encrypts the traffic |
| Behind my own reverse proxy | Plain HTTP on 127.0.0.1, HTTPS at your proxy. This is what happens when only `MUXD_HUB_PUBLIC_ORIGIN` is set, so existing setups keep working | Whatever your proxy's certificate needs |

Every setting can also come from an environment variable, which wins over the file: `MUXD_HUB_PUBLIC_ORIGIN`, `MUXD_HUB_TLS` (`builtin`, `files`, `proxy` or `http-private`), `MUXD_HUB_LISTEN`, `MUXD_HUB_ADDRESSES` (extra certificate names, comma separated), `MUXD_HUB_TLS_CERT`, `MUXD_HUB_TLS_KEY` and `MUXD_HUB_PORT`. A listen address without a mode selects the built-in certificate.

### Connect a terminal

On each computer, run `muxd`. On a terminal with no Hub yet it asks how to start:

1. **On this computer only** uses the built-in Hub and sets up a model in the terminal.
2. **Connect to a Hub** takes the Hub's address or its connect code, checks the Hub's certificate, and opens the browser to sign in.

The Hub shows a ready-to-run command and a connect code under **Settings → Network**, and on the page an invite link opens. For a Hub with the built-in certificate they look like this:

```bash
muxd setup https://192.168.1.10:4097 --fingerprint sha256:3A5F...
```

```text
muxd1:aHR0cHM6Ly8xOTIuMTY4LjEuMTA6NDA5NwA6X...
```

The connect code holds the Hub's address and its certificate fingerprint, and no secret. It ends with a checksum, so a mistyped code is refused instead of connecting somewhere else. When the terminal gets a fingerprint this way, it checks the Hub's certificate against it without asking and refuses a mismatch. Without one, muxd shows the fingerprint and asks you to compare it with the one `muxd hub` printed at start, or with **Settings → Network**. `muxd setup <address>`, `muxd setup <connect-code>` and `muxd login --fingerprint <sha256> <address>` work without prompts, for scripts.

Once confirmed, the terminal keeps that certificate for that Hub address in `~/.config/muxd/hub-pins.json`, and trusts only it, plus the certificates the computer already trusts, for every connection to the Hub: sign-in, the worker list, sessions and their event streams. If the Hub's certificate changes, muxd refuses to connect and says how to confirm the new one: `muxd setup <address> --fingerprint <new>`, `muxd setup <address> --repin` to be asked again, or `muxd setup <connect-code> --repin` with the Hub's current connect code. Nothing is added to the operating system's trust store. To trust the Hub in a browser too, download its CA certificate from **Settings → Network** and install it on the device, or accept the browser's warning after comparing the fingerprint.

### Recipe: Tailscale with `tailscale cert`

1. On the Hub machine, enable HTTPS certificates for your tailnet, then run `sudo tailscale cert box.tail1234.ts.net` with your machine's MagicDNS name. It writes `box.tail1234.ts.net.crt` and `box.tail1234.ts.net.key`.
2. Run `muxd hub setup`, enter `https://box.tail1234.ts.net` as the address, choose **My certificate files**, give both paths, and listen on the machine's Tailscale IP, for example `100.101.102.103:443`, so only the tailnet can reach it.
3. Start `muxd hub`. Renew the certificate with `tailscale cert`, for example from a weekly cron job; the Hub reloads the files by itself.
4. Devices on the tailnet run `muxd setup https://box.tail1234.ts.net`. The certificate is publicly trusted, so there is no fingerprint to confirm.

### Recipe: a LAN IP with the built-in certificate

1. Run `muxd hub setup`, enter the Hub's LAN address, for example `192.168.1.10`, and keep **Built-in certificate**. Add other names devices may use, such as `box.lan` or a VPN address. The wizard prints the certificate fingerprint and the command for devices.
2. Start `muxd hub` and create the owner with the setup code it prints.
3. On each device, run `muxd` and paste the connect code from **Settings → Network**, or run the command shown there.

Changing the extra names later reissues the server certificate from the same CA, so devices are not asked again. Changing the address or the TLS mode makes them confirm again; the Settings page says so when you save.

### Recipe: plain HTTP on a VPN (opt-in)

Use this only when every device reaches the Hub over a VPN that encrypts traffic, such as Tailscale or WireGuard. The Hub refuses to start on a public or "every interface" address, prints a warning at each start, and uses a session cookie without the `Secure` flag and `__Host-` prefix, because browsers drop such cookies over plain HTTP. Sign-in forms still check the request's origin.

```bash
muxd hub setup --non-interactive --address 100.101.102.103:4097 --tls http-private --worker=false
```

Terminals connect with `muxd setup http://100.101.102.103:4097`; muxd allows plain HTTP only when every address of the Hub is private. Anyone who can reach that address on the VPN can read and change the traffic, so prefer the built-in certificate. OpenID Connect needs HTTPS and is not available in this mode.

### A worker on the Hub's machine

When the wizard's "Run a worker on this machine too?" is yes, `muxd hub` also runs a worker for the chosen project directory, in the same process. The Hub reaches it over loopback (`http://127.0.0.1`), so its traffic never leaves the machine and it needs no certificate. It has its own worker credential, replaced at each Hub start, and appears in **Worker access** as a normal worker marked "this computer", which you grant to members like any other. Its model is the one `muxd worker config` sets on that machine, or a hosted model. Revoking it stops it; it is enrolled again, as a new worker without the old grants, at the next Hub start unless you turn it off with `muxd hub setup`.

### Workers on other machines

With the built-in certificate, a worker that pairs (`muxd worker join https://192.168.1.10:4097`) first confirms the Hub's fingerprint, like a terminal; `--fingerprint` works here too. It then asks for a certificate: the Hub signs one with its CA for the worker HTTPS address in the pairing code, for a key that never leaves the worker. `muxd worker` serves HTTPS on that address's port (set `MUXD_WORKER_LISTEN` to choose the interface) next to its usual loopback listener, and renews the certificate before it expires. The Hub trusts its own CA for worker connections in addition to the system's roots, so workers with their own publicly trusted certificate or reverse proxy keep working as before.

### Troubleshooting

- **The browser or terminal says the connection was refused.** The Hub is not running, or not listening on that address. On the Hub's computer, check `muxd hub service status` (or the terminal running `muxd hub`), and `ss -ltnp` to see which address and port it listens on.
- **The browser warns about the certificate.** With the built-in certificate, browsers do not know the Hub's own certificate authority. Download the CA certificate from **Settings → Network** and install it on the device to remove the warning, or compare the fingerprint and accept it.
- **"The provider rejected the Hub's key".** The Hub logs the provider's own error; on a service, find it with `journalctl --user -u muxd-hub`. Replace the key on the **Models** page. A Z.ai GLM Coding Plan key needs the **Z.ai GLM Coding Plan** provider, not **Z.ai**.

## Host a Hub and enroll workers

A shared Hub has its own username and password accounts by default. To sign in through an OpenID Connect provider instead, see [Use an OpenID Connect provider](#use-an-openid-connect-provider). A Hub uses one or the other, never both.

1. Set up a reverse proxy on the Hub host that serves the Hub's public HTTPS address, forwards it to `127.0.0.1:4097` (set `MUXD_HUB_PORT` to use another port), preserves the public Host header, sets `X-Forwarded-Proto` to `https`, and sets or appends the client address in `X-Forwarded-For`. The Hub uses the last `X-Forwarded-For` entry to limit pending terminal sign-ins per client; Caddy does all of this by default. If users connect by IP address, the proxy certificate needs to cover that address. The `docker-compose.yml` in the repository runs the Hub behind Caddy this way.
2. Start the Hub with its public address:

   ```powershell
   $env:MUXD_HUB_PUBLIC_ORIGIN = "https://your-hub.example"
   muxd hub
   ```

   On first start it prints a one-time setup code:

   ```text
   First start: create the owner account
   Open https://your-hub.example/setup and enter this setup code: ABCD-EFGH-JKLM
   ```

   Open that address, enter the code, and choose the owner's username and password. Each start prints a new code until the owner exists. Use `muxd hub --help` to see the settings from the terminal.
3. Invite members from **Members**: **Create invite link** shows a link once. Send it to the person; it works once and expires in 7 days. They choose their own username and password. Revoke an unused link from the same page.
4. On the worker machine, pick a project and set up an HTTPS reverse proxy that the Hub can reach. Forward it to the worker's loopback listener. The worker keeps its pairing credential in the operating system credential store. On hosts without one, such as headless Linux or containers, it saves the credential to `~/.config/muxd/credentials.json` with owner-only permissions and prints a notice. A credential store that does not answer within 3 seconds counts as missing for the rest of the run, so muxd never hangs on it.
5. From Worker access, create a pairing code for that worker's HTTPS origin. On the worker, run `muxd worker join https://your-hub.example` and enter the code within ten minutes. Run `muxd worker` from the project directory, or set `MUXD_WORKER_WORKSPACE` before starting it as a service. Confirm that the worker appears online in the Hub.
6. In Worker access, enter a member's username to grant that worker. New members see no workers until you grant one. Use Members to remove or readmit an account. Readmitted members sign in again and need a new worker assignment.
7. In **Models**, choose **Add model** and enter the provider, the model ID and its API key. Before saving, the Hub checks the key by listing the provider's models. A key the provider refuses is not saved. If the model ID is not in the provider's list, or the Hub cannot reach the provider, the model is saved with a warning. Each row has **Replace key** and **Remove**. The Hub keeps the key in its operating system credential store, or in `~/.config/muxd/credentials.json` (mode 0600) when there is none, such as a headless Linux server running the service. The key never leaves the Hub. A paired worker can use a hosted model or the model configured locally on that worker with `muxd worker config`.

Members change their own password under **Change password**; that signs out their other browsers and terminals. The sign-in page tells anyone who forgot their password to ask a Hub admin. When a member forgets their password, use **Reset password** on their row in Members: it shows a link once that works for 24 hours, and using it signs the member out of every device. Admins reset members' passwords; only the owner resets an admin's. If the owner forgets their own password, run `muxd hub reset-password <username>` on the Hub's computer with `MUXD_HUB_PUBLIC_ORIGIN` set; it prints a one-time reset link. It works for any account, admins and members included.

### Run the Hub with Docker

```bash
docker compose up -d
docker compose logs hub
```

The logs show the setup code. Open `https://localhost:8443/setup` and create the owner. Caddy issues the certificate from its own local authority (`tls internal`), so trust its root certificate or accept the browser warning for a local trial. To serve other machines, set `MUXD_HUB_PUBLIC_ORIGIN` in a `.env` file next to `docker-compose.yml`. Workers run on their own machines and pair with `muxd worker join` as in step 5.

### Use an OpenID Connect provider

1. Create an OpenID Connect client for the Hub. Register `https://your-hub.example/auth/oidc/callback` as its redirect URI, using the Hub's real HTTPS address. Set up the reverse proxy as in step 1 above.
2. Start the Hub in the same PowerShell window where you set its account configuration. Use the identity provider's `sub` claim for the owner subject. Set `MUXD_HUB_OIDC_CLIENT_SECRET` through your usual secret configuration when the identity provider requires it.

   ```powershell
   $env:MUXD_HUB_PUBLIC_ORIGIN = "https://your-hub.example"
   $env:MUXD_HUB_OIDC_ISSUER = "https://your-identity-provider.example"
   $env:MUXD_HUB_OIDC_CLIENT_ID = "your-client-id"
   $env:MUXD_HUB_OIDC_OWNER_SUBJECT = "owner-subject"
   muxd hub
   ```

   Open the public HTTPS address in your browser and sign in as the owner. When any `MUXD_HUB_OIDC_*` setting is present, `muxd hub` uses OpenID Connect and exits with an error that lists any missing ones.
3. Pair workers as above. In Worker access, enter a member's identity provider subject to grant a worker; that also admits the member.

A Hub whose owner signs in with OpenID Connect keeps its OpenID Connect settings: started without them, `muxd hub` exits with a message saying so.

### Dashboard sections

Every signed-in page opens inside the dashboard, with the sidebar. Sign-in, owner setup, invite links, password reset links and terminal approval are separate pages, since nobody is signed in to the dashboard there.

| Section | Who sees it | Purpose |
|---|---|---|
| Models | Built-in Hub (in the sidebar under Hub) | Saved models for the built-in worker, and the default |
| Models | Shared Hub owner and admins (in the sidebar under Access) | Provider models whose keys stay on the Hub: add, replace a key, remove |
| Sessions | Owner and admins, or anyone on the built-in Hub | Every session on every worker, with filters for worker, model and **Started by**, the same details panel as Your sessions, and Rename and Delete. Offline workers' sessions come from the Hub's records |
| Worker access | Shared Hub owner and admins | Pairing codes, paired workers, and member grants. Granting a worker suggests members as you type |
| Members | Shared Hub owner and admins | Each account's role (Owner, Admin, Member), with your own row marked "(you)", invite links, password reset links, and removing or readmitting accounts. Only the owner makes or removes admins |
| Workers | Owner and admins, or anyone on the built-in Hub | Connected workers, status, model and sessions. Click anywhere on a row to open the worker's page (see below). Only the built-in Hub can change its worker's settings here; a paired worker's owner uses `muxd worker config` on that computer |
| Agents | Owner and admins, or anyone on the built-in Hub | Autonomous Slack agents (separate from workers; email and SMS are planned). Click a row to open the agent. Slack tokens are kept in the Hub's credential store and shown only as saved or not set |
| Your sessions | Shared Hub accounts | Sessions you own (see [Your sessions in the dashboard](#your-sessions-in-the-dashboard)) |
| Signed-in devices | Shared Hub accounts | Browsers and terminals you signed in, with the browser and operating system, when each signed in and when it expires. **Sign out** revokes one |
| Change password | Password Hubs | Your password |

### Worker page

A worker's page shows its machine live while you look at it, refreshed every few seconds: processor use overall and per core, load, memory and swap, each disk, network traffic, NVIDIA GPUs, the busiest processes (by name only, never their arguments), and the sessions running a turn, next to recent sessions. An offline worker shows that it is offline. **Remove** takes the worker off the list; a worker that is still connected comes back with its next heartbeat. To cut a paired worker off for good, revoke it in **Worker access**. The **Workers** link at the top goes back to the list.

### Admins

The owner can make any member an admin with **Make admin** on Members, and turn them back into a member with **Remove admin**. An admin sees the same dashboard as the owner: every worker, session, agent, log, memory entry and setting, Worker access (pairing and grants), Models and Members. Admins invite, remove, readmit and reset the passwords of members, but cannot change roles or touch the owner or other admins. Nobody can remove, demote or reset the owner from the dashboard. On an OpenID Connect Hub the configured owner subject stays the owner, and admins are members the owner promotes. **Your sessions** stays personal for everyone.
