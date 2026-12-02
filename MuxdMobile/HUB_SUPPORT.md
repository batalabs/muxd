# MuxdMobile: Hub support needs updating

The iOS app was written against the old muxd, where a Hub was protected by one shared **Hub token**. That token system has been removed. A shared Hub now has **user accounts** (username and password, or OpenID Connect), and terminals sign in through the browser. This file lists what the app has to change to work through a Hub again.

Use the product names in all user-facing text: **worker** (a machine that runs tools in a project), **Hub**, and **agent** (an autonomous Slack bot). Never show "node" or "daemon". The API paths still say `nodes` for historical reasons; that's fine internally.

## Worker QR pairing is gone

The app no longer connects to a worker directly. The old pairing scanned the code from a terminal's `/qr` command (the worker's host, port and master token) and called the worker with `Authorization: Bearer <worker token>`. That is retired: it handed out an all-powerful worker token with no per-device sign-out, and workers now sit behind a Hub (often on `127.0.0.1`) where a phone can't reach them. The `/qr` and `/api/qrcode` routes are being removed from muxd.

The app connects only through a Hub, signed in with a user account (below). The only QR code it scans is the Hub's **connect code** (`muxd1:…`, see "Hubs on a LAN or VPN"), which holds the Hub's address and certificate fingerprint and no secret. On launch, saved worker connections from older versions are deleted with their tokens, and the app says once: "Direct worker connections were removed. Connect to your Hub instead: scan its QR code or enter its address."

Still true for session traffic through the Hub:

- A submitted message (text plus inline images) is limited to **20 MiB**; larger bodies get `413` with a reason. Show that message.
- Tool and model text is untrusted. If the app renders markdown or links, allow only `http`/`https` links.
- A worker's settings (`/api/config`, `/api/mobile/config`) are managed only on that worker; the Hub doesn't forward them.

## What is broken

**Connecting through a Hub.** The app currently does:

- `GET /api/hub/nodes` with the old Hub token to list machines (`Models/HubNode.swift`, `Views/Hub/NodePickerView.swift`).
- `/api/hub/proxy/{nodeID}/...` with the same token for session traffic (`MuxdClient(hubHost:hubPort:nodeID:token:)`, `SSEClient(hubHost:...)` in `App/AppState.swift`).

On a shared Hub these routes refuse every request now. On the built-in local Hub they accept only a private loopback credential that never leaves the computer. So the Hub path has to be rebuilt on the account API below.

## The new Hub API (shared Hub)

All of this is served only at the Hub's configured **public HTTPS address** (`MUXD_HUB_PUBLIC_ORIGIN`, e.g. `https://hub.example.com`). Requests to any other host or over plain HTTP get `403`. Every call after sign-in sends `Authorization: Bearer <credential>`.

### 1. Sign in (device flow, the same one the terminal uses)

1. **Start:** `POST {hub}/auth/device/begin` with JSON `{"label": "<device name, 1–120 chars>"}`, e.g. `"Rui's iPhone"`.
   Response `201`:
   ```json
   {"device_code": "...", "user_code": "ABCD-EFGH", "verification_uri": "https://hub.example.com/auth/device",
    "expires_in": 300, "interval": 5}
   ```
   `429` with `Retry-After` means too many pending sign-ins from this address.
2. **Approve:** open `verification_uri` in an `ASWebAuthenticationSession` or `SFSafariViewController`. The user signs in to the Hub there (password or their identity provider), sees the device label and taps **Approve**. Show the `user_code` in the app so they can match it.
3. **Poll:** `POST {hub}/auth/device/poll` with `{"device_code": "..."}` every `interval` seconds:
   - `202`: still waiting
   - `429` + `Retry-After`: polling too fast; slow down
   - `401`: expired or already used; start again
   - `200` `{"credential": "..."}`: done. Store the credential in the **Keychain** (it's a long-lived secret; never log it).
4. **Keep it alive / check it:** `POST {hub}/auth/device/status` with the bearer credential → `204` valid (also renews it), `401` signed out or revoked.
5. **Sign out:** `POST {hub}/auth/device/logout` with the bearer credential → `204`. Then delete it from the Keychain.

Users can revoke the device from the Hub's **Signed-in devices** page; treat any `401` as "signed out" and return to the sign-in screen.

### 2. Workers and models

- `GET {hub}/api/account/nodes` lists the workers this account may use (owners and admins see all; members only the ones granted to them). Each entry has the worker's id, name, online status, platform and similar fields.
- `GET {hub}/api/account/nodes/{nodeID}/models` lists the models available on that worker (its own model and any Hub-hosted models it supports).

An offline worker, or one that hasn't reported a workspace, returns `503` for session calls. Show it greyed out.

### 3. Sessions

A session is **pinned to one worker and one model**. Picking a different worker or model means a new session.

- **List:** `GET {hub}/api/account/nodes/{nodeID}/api/sessions?limit=50` returns only this account's sessions on that worker.
- **Create:** `POST {hub}/api/account/nodes/{nodeID}/api/sessions` with `{"model_id": "<id from the models list>"}` → `{"session_id": "..."}`.
- **Read:** `GET {hub}/api/account/nodes/{nodeID}/api/sessions/{id}`, plus `/messages`, `/events` (SSE stream), `/status`, `/submissions/{key}`.
- **Act:** `POST {hub}/api/account/nodes/{nodeID}/api/sessions/{id}/{action}` where action is one of `submit`, `cancel`, `ask-response`, `undo`, `redo`, `title`, `branch`, `suggest`, `permissions`. The bodies are the same as the worker's own routes.
- **Delete:** `DELETE {hub}/api/account/nodes/{nodeID}/api/sessions/{id}`.

Anything not in that list is refused by the Hub on purpose. That includes `/api/config`: a worker's settings are managed only on that worker.

Behaviour to handle:

- `POST .../{id}/permissions` with `{"mode": "accept-edits" | "full-auto" | ""}` loosens **this session's** permission mode; `""` goes back to the worker's own mode (an override never tightens it). Offer "Yes, and don't ask again for edits in this session" (`accept-edits`) in the approval dialog the same way the terminal does. A mode switch like the terminal's Shift+Tab cycles ask → accept-edits → full-auto → ask. Through a shared Hub, `full-auto` answers `403` with a message for members who aren't the owner or an admin ("Only the Hub owner or an admin can turn on full auto on a shared worker…"): show it, and skip full-auto in the cycle after that.
- `submit` bodies are limited to 20 MiB at the Hub too (`413`).
- Hosted model turns are refused once their grant is older than 4 hours ("…the turn's permission to use the model expired or was withdrawn; send the message again"). It arrives as a turn error; show it like any other. A removed hosted model answers "Hosted model does not exist" or "Hosted model unavailable on Hub" (create) and "Could not authorize hosted inference" (submit): ask the user to pick another model for a new session.
- `suggest` returns a short suggested follow-up after a turn. It's optional, and isn't offered for Hub-hosted models.
- Hub dispatch may create sessions titled "Dispatched from <worker>: …" in the account's list. They're normal sessions the account owns.

### 4. Turn streams, cancel and approvals

**Streams.** `POST .../{id}/submit` and `GET .../{id}/events` answer with Server-Sent Events.

- A finished turn ends with `event: done` (`{"status":"complete"}`); `/events` first sends `status` (`{"running": true|false}`); on an idle session it then replays the last turn's recent events and ends with `done` (`{"status":"idle"}` or the replayed `{"status":"complete"}`), so a reconnecting client should only act on `status` and `done` until it's caught up. `turn_done` and `error` also mark the end of a turn. A stream that ends **without** `done`, `turn_done` or `error` lost its connection to the worker mid-turn (the worker restarted or the network dropped). Show "The connection to the worker ended before this turn finished. Work done so far is saved; send your message again to continue." and stop showing the turn as running. (If the app was in the background, reconnect with `/events` instead.)
- The worker sends an SSE comment line `: keepalive` every 15 s while no event is due. Ignore lines starting with `:`. Once a keepalive has been seen, treat 60 s of silence as a dead connection (same message). A worker that never sent one is never timed out.
- `pipeline_progress` events carry `{"tasks":[{id, description, status, activity, elapsed_ms, error, depends_on}]}` while the parallel tool runs; `status` is `pending`, `running`, `done`, `failed`, `timed_out`, `canceled` or `skipped`. Show them as a compact task list under the running tool, or ignore them. Ignore any event type you don't know.

**Cancel and resend.** `POST .../{id}/cancel` waits up to 8 s for the turn to stop and answers `{"status":"canceled"}` or `{"status":"stopping"}` (a tool is slow to stop). A `submit` right after a cancel can get `409` `{"error":"another submission is active for this session"}` while the old turn stops: retry for up to 20 s, then say "The previous turn is still stopping. Send your message again in a moment."

**Approval prompts** (`ask_user`). A tool approval starts with `[Permission required] Allow <tool>?`, followed by `  key: value` lines and a final `Reply allow/deny…` line. Built-in tools use keys such as `command`, `path`, `old_string`, `worker`, `model`, `prompt`. MCP tools (named `mcp__<server>__<tool>`) and custom tools ask too, with `server`, `tool` and `input` (one-line JSON, cut at 500 characters with "…"). Render the key/value lines generically rather than a fixed set of keys; answer with `ask-response` `allow` or `deny`.

## Suggested app changes

1. **Connection type:** "Hub (sign in)" only. A Hub connection stores the Hub URL and the Keychain item for the credential, not a token. "Add a Hub" offers: scan the Hub's QR code (its connect code), paste the connect code, or type the address.
2. **Sign-in screen:** enter the Hub URL or a connect code (see below; a QR scan of the code is the easiest), confirm or pin the Hub's certificate, run the device flow above, show the code, and handle cancel, expiry and `429`.
3. **Worker picker:** replace `NodePickerView` and `HubNode` with a worker list from `/api/account/nodes`. Use "worker" in the UI.
4. **Model picker:** use `/api/account/nodes/{id}/models` when starting a session.
5. **Clients:** give `MuxdClient` / `SSEClient` a Hub-account mode that prefixes paths with `/api/account/nodes/{nodeID}` and sends the account credential. Remove the old `/api/hub/proxy` mode and the Hub-token code entirely.
6. **Errors:** `401` → sign in again; `403` → "Open the Hub's HTTPS address" (wrong URL or http); `404` on a worker → no longer granted; `503` → worker offline; `413` → message too large.
7. **Migration:** saved connections from older versions (direct worker connections from `/qr`, and old Hub-token connections, which were stored the same way) can't work any more. Delete them and their tokens on launch and say so once.

## Hubs on a LAN or VPN

A shared Hub can now serve HTTPS itself on a LAN IP or a VPN name (`muxd hub setup`; see "Run a Hub on your LAN or VPN" in `docs/unified-guide.md`). The app should handle four cases:

- **Publicly trusted certificate** (behind a proxy, or `tailscale cert` files): nothing new. Default `URLSession` trust evaluation passes.
- **Built-in certificate:** the Hub has its own certificate authority, which iOS does not trust. Do not ask the user to install a profile; pin it, like the terminal does:
  1. Connect with a `URLSessionDelegate` that handles `urlSession(_:didReceive:completionHandler:)` for `NSURLAuthenticationMethodServerTrust`. First evaluate `challenge.protectionSpace.serverTrust` with `SecTrustEvaluateWithError` as usual. If it passes, use the system result.
  2. If it fails and nothing is pinned for this Hub origin, take the last certificate of the chain (`SecTrustCopyCertificateChain`, then the last element: the Hub sends its CA after its own certificate), compute SHA-256 over its DER data (`SecCertificateCopyData`), and show it as 32 uppercase hex pairs separated by colons with the Hub address. Ask the user to compare it with the fingerprint on the Hub's **Settings → Network** page. Cancel the challenge until they confirm.
  3. On confirmation, store the CA certificate's DER data in the Keychain, keyed by the Hub origin (scheme, host and port), next to the account credential.
  4. On every later challenge for that origin: set the pinned certificate as the only anchor (`SecTrustSetAnchorCertificates` with it, then `SecTrustSetAnchorCertificatesOnly(trust, false)` so system roots still count), keep the SSL policy for the host name (`SecPolicyCreateSSL(true, host)`), and evaluate again. Accept only if that passes. If it fails, refuse and explain that the Hub's certificate changed and the user must confirm the new fingerprint; never accept it silently.
  Apply the delegate to every request to the Hub: sign-in, worker and model lists, sessions and the SSE stream.
- **Connect code:** the Hub shows a connect code such as `muxd1:aHR0cHM6...` on Settings → Network and on the invite page. Accept it as an alternative to typing the URL, ideally by scanning a QR code of it. Decode: strip `muxd1:`, base64url-decode without padding, split off the last 4 bytes as a checksum and require them to equal the first 4 bytes of SHA-256 of the rest; the rest is the origin in UTF-8, optionally followed by a zero byte and the 32-byte SHA-256 fingerprint. A failed checksum means a typo: say so. A different prefix (`muxd2:`) is a newer format: ask the user to update the app. When the code carries a fingerprint, pin the certificate in step 2 only if its fingerprint matches, without asking, and refuse a mismatch with a clear warning. The reference implementation is `internal/hubtrust/connect.go`.
- **Plain HTTP on a VPN** (`http-private`): the Hub's origin is `http://` on a private or Tailscale address (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7). App Transport Security blocks this by default. If you support it, allow it only for such addresses (an `NSExceptionDomains` entry or `NSAllowsLocalNetworking` covers local addresses; Tailscale's 100.64/10 needs `NSAllowsArbitraryLoads` scoped carefully), refuse public addresses, and show a warning that only the VPN protects the password and sessions. The Hub's session cookie is then `muxd_session` without `Secure`; the app uses bearer credentials, so this only matters for any embedded web view.

LAN auto-discovery (mDNS/Bonjour) is not implemented by the Hub; it is a possible follow-up.

## Testing

- **Run a Hub:** `docker compose up -d` in the repo root runs a password Hub behind Caddy at `https://localhost:8443`. `docker compose logs hub` shows the one-time setup code; open `/setup` to create the owner. Caddy uses its own local certificate authority (`tls internal`), so for a real iPhone either trust Caddy's root certificate on the device or put the Hub behind a real domain or tunnel with a public certificate. Set `MUXD_HUB_PUBLIC_ORIGIN` to the address the phone uses.
- **Add a worker:** pair one with `muxd worker join <hub-url>` (a pairing code from **Worker access**). Grant it to a member account to test the member view.
- **Sign in from the app** and check: the worker list, the model list, creating a session, streaming a reply, an approval prompt (both plain approve and "this session only"), cancel, and sign-out. Also test revoking the device on the Hub's **Signed-in devices** page.

## Where to look in the Go code

- Sign-in: `internal/hub/cli_signin.go`, `internal/hub/cli_grants.go`
- Account routes: `internal/hub/routes.go` (search `/api/account/`), `internal/hub/account_sessions.go`, `internal/hub/account_session_open.go`
- Worker session routes and request bodies: `internal/daemon/routes.go`, `internal/daemon/submit_routes.go`, `internal/daemon/session_routes.go`
- The terminal's implementation of the same flow, as a reference client: `internal/roles/account_cli.go` and `internal/hub/hub_client.go`
- Certificate pinning and connect codes: `internal/hubtrust/` and `internal/roles/hub_trust.go`
- Security notes: `docs/security.md`
