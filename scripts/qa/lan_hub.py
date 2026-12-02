"""Run a shared Hub with built-in TLS and a same-machine worker, end to end.

The Hub listens with its own certificate authority on 127.0.0.1. The
terminal trusts it by fingerprint (muxd login/setup --fingerprint), so no
certificate is added to the operating system's trust store. This script
plays the browser with an SSL context that trusts only the Hub's CA, after
checking that the CA it downloads has the fingerprint the Hub printed.

usage: lan_hub.py <muxd executable>
Never prints passwords, codes, credentials or link secrets.
"""
import hashlib
import http.client
import json
import os
import re
import socket
import ssl
import subprocess
import sys
import tempfile
import threading
import time
from http.server import ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlencode

sys.path.insert(0, str(Path(__file__).resolve().parent))
from onboarding import ModelFixture  # noqa: E402

EXE = sys.argv[1]
results = []


def check(name, ok, detail=""):
    results.append((name, ok))
    print(("PASS " if ok else "FAIL ") + name + ("" if ok else f" :: {detail}"), flush=True)


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def fingerprint_of(der):
    digest = hashlib.sha256(der).hexdigest().upper()
    return ":".join(digest[i:i + 2] for i in range(0, 64, 2))


class Client:
    """An HTTPS client with its own cookie jar and a fixed trust context."""

    def __init__(self, port, origin, context):
        self.port, self.origin, self.context, self.cookies = port, origin, context, {}

    def req(self, method, path, form=None, body=None, bearer=None, timeout=30, accept=None):
        conn = http.client.HTTPSConnection("127.0.0.1", self.port, timeout=timeout, context=self.context)
        headers = {"Accept": accept} if accept else {}
        if self.cookies:
            headers["Cookie"] = "; ".join(f"{k}={v}" for k, v in self.cookies.items())
        data = None
        if form is not None:
            data = urlencode(form)
            headers.update({"Content-Type": "application/x-www-form-urlencoded", "Origin": self.origin})
        if body is not None:
            data = json.dumps(body)
            headers["Content-Type"] = "application/json"
        if bearer:
            headers["Authorization"] = "Bearer " + bearer
        conn.request(method, path, body=data, headers=headers)
        res = conn.getresponse()
        text = res.read().decode("utf-8", "replace")
        for header, value in res.getheaders():
            if header.lower() == "set-cookie":
                name, _, rest = value.partition("=")
                val = rest.split(";", 1)[0]
                if "Max-Age=0" in value or val == "":
                    self.cookies.pop(name, None)
                else:
                    self.cookies[name] = val
        conn.close()
        return res.status, res.getheader("Location") or "", text


def run(args, env, cwd, **kw):
    return subprocess.run([EXE, *args], env=env, cwd=cwd, capture_output=True, text=True, timeout=60, **kw)


with tempfile.TemporaryDirectory(prefix="muxd-lanhub-", ignore_cleanup_errors=True) as d, \
        ThreadingHTTPServer(("127.0.0.1", 0), ModelFixture) as model:
    threading.Thread(target=model.serve_forever, daemon=True).start()
    root = Path(d)
    home, project = root / "profile", root / "project"
    home.mkdir()
    project.mkdir()
    (project / "README.md").write_text("fixture project\n")
    env = {k: os.environ[k] for k in ("PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT") if k in os.environ}
    env.update({k: str(home) for k in ("HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA")})
    env.update(MUXD_CREDENTIAL_STORE="file", TEMP=d, TMP=d, NO_PROXY="127.0.0.1,localhost")
    port = free_port()
    origin = f"https://127.0.0.1:{port}"

    r = run(["worker", "config"], env, project, input=f"ollama\nhttp://127.0.0.1:{model.server_port}\nfixture\nn\n")
    check("the worker on this machine gets the fixture model", r.returncode == 0, r.stderr[-300:])

    r = run(["hub", "setup", "--non-interactive", "--address", f"127.0.0.1:{port}", "--tls", "builtin",
             "--worker", "--workspace", str(project)], env, project)
    m = re.search(r"((?:[0-9A-F]{2}:){31}[0-9A-F]{2})", r.stdout)
    check("muxd hub setup saves built-in TLS and prints the CA fingerprint", r.returncode == 0 and m is not None, r.stdout[-400:] + r.stderr[-300:])
    fingerprint = m.group(1) if m else ""
    saved = json.loads((home / ".config/muxd/hub-network.json").read_text())
    check("the settings file has the mode, address and worker",
          saved.get("tls_mode") == "builtin" and saved.get("public_origin") == origin and saved.get("local_worker") is True, saved)

    hub = subprocess.Popen([EXE, "hub"], env=env, cwd=project, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    lines = []
    threading.Thread(target=lambda: [lines.append(line) for line in hub.stdout], daemon=True).start()
    try:
        code = None
        for _ in range(150):
            found = re.search(r"setup code: (\S+)", "".join(lines))
            if found and "registered with the Hub" in "".join(lines):
                code = found.group(1)
                break
            time.sleep(0.1)
        log = "".join(lines)
        check("the Hub starts, prints a setup code and registers its own worker", code is not None, log[-600:])
        check("the Hub prints the same fingerprint at start", fingerprint and fingerprint in log, log[-400:])
        check("the Hub listens with HTTPS on its own address", re.search(rf"Listening on +https://127.0.0.1:{port}", log) is not None, log[-400:])

        untrusted = ssl.create_default_context()
        try:
            Client(port, origin, untrusted).req("GET", "/login")
            check("an unpinned client refuses the private certificate", False, "connected")
        except ssl.SSLError:
            check("an unpinned client refuses the private certificate", True)

        # Download the CA the way a phone would, and accept it only if its
        # fingerprint matches what the Hub printed.
        trusting_nothing = ssl._create_unverified_context()  # only to fetch the public CA cert; checked below
        status, _, ca_pem = Client(port, origin, trusting_nothing).req("GET", "/network/ca.pem")
        ca_der = ssl.PEM_cert_to_DER_cert(ca_pem) if status == 200 and "BEGIN CERTIFICATE" in ca_pem else b""
        check("the CA certificate download matches the printed fingerprint",
              ca_der != b"" and fingerprint_of(ca_der) == fingerprint and "PRIVATE KEY" not in ca_pem, status)
        pinned = ssl.create_default_context(cadata=ca_pem) if ca_der else untrusted
        pinned.load_default_certs()

        owner = Client(port, origin, pinned)
        status, _, _ = owner.req("POST", "/setup", {"code": code, "username": "owner", "password": "owner password 1", "confirm": "owner password 1"})
        check("the owner is created over HTTPS with a __Host- cookie", status == 303 and "__Host-muxd_session" in owner.cookies, status)

        r = run(["login", "--headless", "--fingerprint", "AA" * 32, origin], env, project)
        check("a wrong fingerprint is refused before anything is sent", r.returncode != 0 and fingerprint in r.stderr, r.stderr[-300:])

        login = subprocess.Popen([EXE, "login", "--headless", "--fingerprint", fingerprint, origin], env=env, cwd=project,
                                 stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        user_code = None
        out = ""
        for _ in range(100):
            line = login.stdout.readline()
            out += line
            found = re.search(r"enter ([2-9A-Z]{6}-[2-9A-Z]{6})", line)
            if found:
                user_code = found.group(1)
                break
        check("muxd login --fingerprint pins the Hub and starts the device flow", user_code is not None, out[-300:])
        if user_code:
            status, _, _ = owner.req("POST", "/auth/device/approve", {"code": user_code})
            check("the owner approves the terminal in the browser", status in (200, 303), status)
        try:
            login.wait(timeout=30)
        except subprocess.TimeoutExpired:
            login.kill()
        check("the terminal finishes signing in", login.returncode == 0, (login.stderr.read() if login.stderr else "")[-300:])
        pins = json.loads((home / ".config/muxd/hub-pins.json").read_text())
        check("the pin is saved for the Hub origin", pins["pins"].get(origin, {}).get("fingerprint") == fingerprint, list(pins["pins"]))

        r = run(["setup", origin, "--fingerprint", fingerprint], env, project)
        check("muxd setup with the pinned Hub selects it", r.returncode == 0 and "Selected Hub: " + origin in r.stdout, r.stdout[-300:] + r.stderr[-300:])

        conn = http.client.HTTPSConnection("127.0.0.1", port, timeout=30, context=pinned)
        conn.request("GET", "/settings", headers={"Accept": "application/json",
                     "Cookie": "; ".join(f"{k}={v}" for k, v in owner.cookies.items())})
        settings = json.loads(conn.getresponse().read() or b"{}")
        conn.close()
        network = settings.get("Network") or {}
        code_value = network.get("ConnectCode", "")
        check("Settings offers a connect command and code with the fingerprint",
              code_value.startswith("muxd1:") and fingerprint.replace(":", "") in network.get("ConnectCommand", ""), network.get("ConnectCommand"))
        r = run(["setup", code_value], env, project)
        check("muxd setup <connect code> verifies the pin without asking", r.returncode == 0 and "Selected Hub: " + origin in r.stdout,
              r.stdout[-300:] + r.stderr[-300:])
        r = run(["setup", code_value[:-3] + ("AAA" if not code_value.endswith("AAA") else "BBB")], env, project)
        check("a mistyped connect code is refused", r.returncode != 0 and "connect code" in r.stderr, r.stderr[-200:])

        creds = json.loads((home / ".config/muxd/credentials.json").read_text())
        credential = creds.get("muxd Hub login", {}).get(origin, "")
        terminal = Client(port, origin, pinned)
        status, _, body = terminal.req("GET", "/api/account/nodes", bearer=credential)
        workers = json.loads(body) if status == 200 else []
        local = next((w for w in workers if w.get("status") == "online"), None)
        check("the terminal lists the same-machine worker", local is not None, f"{status} {body[:200]}")
        status, _, page = owner.req("GET", "/access/workers", accept="application/json")
        rows = json.loads(page).get("Workers") or [] if status == 200 else []
        check("Worker access shows it as this computer", any(w.get("Local") for w in rows), f"{status} {page[:200]}")

        if local:
            status, _, body = terminal.req("GET", f"/api/account/nodes/{local['id']}/models", bearer=credential)
            models = json.loads(body) if status == 200 else []
            model_id = next((m["id"] for m in models if not m.get("disabled")), "")
            status, _, body = terminal.req("POST", f"/api/account/nodes/{local['id']}/api/sessions", body={"model_id": model_id}, bearer=credential)
            session = json.loads(body).get("session_id", "") if status == 200 else ""
            check("a session opens on the same-machine worker", session != "", f"{status} {body[:200]}")
            status, _, body = terminal.req("POST", f"/api/account/nodes/{local['id']}/api/sessions/{session}/submit",
                                           body={"text": "onboarding first prompt"}, bearer=credential, timeout=60)
            check("the session runs against the model fixture through the Hub", status == 200 and "qa-onboarding-first" in body, f"{status} {body[-300:]}")
            status, _, body = owner.req("GET", "/sessions", accept="application/json")
            check("the Hub's Sessions page lists the same-machine worker's session", status == 200 and session in body, f"{status} {body[:200]}")
            status, _, body = owner.req("GET", "/access/sessions", accept="application/json")
            check("Your sessions opens on the worker and lists the session", status == 200 and session in body, f"{status} {body[:200]}")

        status, _, page = owner.req("GET", "/settings")
        check("Settings shows the network section with the fingerprint", status == 200 and fingerprint in page, status)

        log = "".join(lines).replace(f"setup code: {code}", "setup code: <code>")
        leaked = [n for n, v in (("a password", "owner password 1"), ("the setup code", code or ""), ("the credential", credential)) if v and v in log]
        check("no secret appears in the Hub log", not leaked, ", ".join(leaked))
    finally:
        hub.terminate()
        try:
            hub.wait(timeout=20)
        except subprocess.TimeoutExpired:
            hub.kill()
failed = [n for n, ok in results if not ok]
print(f"\n{len(results) - len(failed)}/{len(results)} passed")
sys.exit(1 if failed else 0)
