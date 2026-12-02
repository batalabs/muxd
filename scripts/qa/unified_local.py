"""Exercise the one-binary local Hub and worker against an isolated model fixture."""

import argparse
import json
import os
import subprocess
import tempfile
import threading
from contextlib import ExitStack
from http.cookiejar import CookieJar
from http.server import ThreadingHTTPServer
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import HTTPCookieProcessor, Request, build_opener, urlopen

from onboarding import ModelFixture, Terminal, assert_no_key_material, wait


def http(url, *, method="GET", credential=None, body=None, opener=urlopen):
    headers = {}
    if credential:
        headers["Authorization"] = "Bearer " + credential
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    return opener(Request(url, method=method, headers=headers, data=data), timeout=5)


def expect_http_error(status, url, **kwargs):
    try:
        with http(url, **kwargs):
            raise AssertionError(f"Expected HTTP {status}")
    except HTTPError as err:
        with err:
            assert err.code == status, err.code


def configure_in_dashboard(base, hub_credential, provider_port):
    with http(base + "/api/local/dashboard", method="POST", credential=hub_credential) as res:
        ticket = json.load(res)["path"]
    browser = build_opener(HTTPCookieProcessor(CookieJar()))
    with http(base + ticket, opener=browser.open) as res:
        assert res.geturl() == base + "/local/models"
        assert b"local_models" in res.read()  # the Models page (React page data)
    form = urlencode({
        "provider": "ollama", "model": "fixture", "ollama_url": f"http://127.0.0.1:{provider_port}"
    }).encode()
    for origin in ("https://unrelated.example", base):
        request = Request(base + "/local/models", data=form, method="POST", headers={
            "Content-Type": "application/x-www-form-urlencoded", "Origin": origin,
        })
        if origin != base:
            try:
                with browser.open(request, timeout=5):
                    raise AssertionError("Expected cross-origin form submission to fail")
            except HTTPError as err:
                with err:
                    assert err.code == 403
        else:
            with browser.open(request, timeout=5) as res:
                assert res.geturl() == base + "/local/models?saved=1"
                assert b"local_models" in res.read() and "saved=1" in res.geturl()


def seed_upgrade(legacy_worker, root, env, data):
    with (root / "legacy.log").open("w", encoding="utf-8") as log:
        process = subprocess.Popen([legacy_worker], cwd=root, env=env, stdout=log, stderr=log)
        try:
            daemon = wait(lambda: json.loads((data / "server.lock").read_bytes()), "legacy worker discovery")
            base = f"http://127.0.0.1:{daemon['port']}/api/sessions"
            with http(base, method="POST", credential=daemon["token"], body={"project_path": str(root)}) as res:
                session = json.load(res)["session_id"]
            with http(base + "/" + session + "/submit", method="POST", credential=daemon["token"],
                      body={"text": "onboarding first prompt"}) as res:
                assert b"qa-onboarding-first" in res.read()
            return session
        finally:
            if process.poll() is None:
                process.terminate()
            process.wait(timeout=16)


def exercise(binary, root, provider_port, legacy_worker=None):
    profile = root / "profile"
    conf = profile / ".config/muxd/config.json"
    profile.mkdir()
    env = {key: os.environ[key] for key in ("PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT") if key in os.environ}
    env.update({key: str(profile) for key in ("HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA")})
    env["MUXD_CREDENTIAL_STORE"] = "file"  # keep test keys out of the OS keyring
    env.update(TEMP=str(root), TMP=str(root), NO_PROXY="127.0.0.1,localhost")
    setup = subprocess.run(
        [binary, "setup", "localhost"], cwd=root, env=env, capture_output=True, encoding="utf-8", timeout=5, check=True,
    )
    assert "Selected Hub: localhost" in setup.stdout and not conf.exists()
    if legacy_worker:
        subprocess.run(
            [binary, "worker", "config"], cwd=root, env=env, capture_output=True, encoding="utf-8", timeout=5, check=True,
            input=f"ollama\nhttp://127.0.0.1:{provider_port}\nfixture\nn\n",
        )
    data = profile / ".local/share/muxd"
    previous_worker = None
    legacy_session = seed_upgrade(legacy_worker, root, env, data) if legacy_worker else None

    for _ in range(2):
        output_file = root / "server.log"
        with output_file.open("w", encoding="utf-8") as log:
            process = subprocess.Popen([binary, "start"], cwd=root, env=env, stdout=log, stderr=log)
            try:
                def read_lock(kind):
                    lock = json.loads((data / kind).read_bytes())
                    if lock["pid"] == process.pid:
                        return lock
                    return None

                hub = wait(lambda: read_lock("hub.lock"), "local Hub discovery")
                url = f"http://127.0.0.1:{hub['port']}"
                credential = hub["token"]
                if not conf.exists() or not json.loads(conf.read_bytes()).get("model"):
                    assert not (data / "server.lock").exists(), "worker started before a model was configured"
                    configure_in_dashboard(url, credential, provider_port)
                assert json.loads(conf.read_bytes())["model"] == "fixture"
                daemon = wait(lambda: read_lock("server.lock"), "local daemon discovery")
                assert hub["bind_addr"] == daemon["bind_addr"] == "127.0.0.1"

                def registered():
                    with http(url + "/api/hub/nodes", credential=credential) as res:
                        return next((node for node in json.load(res) if node["name"] == "Local" and node["status"] == "online"), None)

                worker = wait(registered, "local worker registration")
                if previous_worker is not None:
                    assert worker["id"] == previous_worker
                previous_worker = worker["id"]

                rival = subprocess.run([binary, "start"], cwd=root, env=env, capture_output=True, timeout=5)
                assert rival.returncode != 0 and b"already running for this profile" in rival.stderr

                expect_http_error(401, url + "/api/local/dashboard", method="POST")
                expect_http_error(401, url + "/api/local/dashboard?token=" + credential, method="POST")
                with http(url + "/api/local/dashboard", method="POST", credential=credential) as res:
                    ticket = json.load(res)["path"]
                browser = build_opener(HTTPCookieProcessor(CookieJar()))
                with http(url + ticket, opener=browser.open) as res:
                    assert res.geturl() == url + "/" and res.status == 200
                expect_http_error(401, url + ticket)

                proxy = url + f"/api/hub/proxy/{worker['id']}/api/sessions"
                if legacy_session:
                    with http(proxy + f"/{legacy_session}/messages", credential=credential) as res:
                        assert b"qa-onboarding-first" in res.read()
                with http(proxy, method="POST", credential=credential, body={"project_path": str(root)}) as res:
                    session = json.load(res)["session_id"]
                with http(proxy + f"/{session}/submit", method="POST", credential=credential,
                          body={"text": "onboarding first prompt"}) as res:
                    assert b"qa-onboarding-first" in res.read()
                expect_http_error(401, url + "/api/local/stop", method="POST")
                subprocess.run([binary, "stop"], cwd=root, env=env, check=True, timeout=5)
                process.wait(timeout=16)
            finally:
                if process.poll() is None:
                    process.terminate()
                try:
                    process.wait(timeout=16)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()
                    raise
        assert process.returncode == 0, output_file.read_text(encoding="utf-8")
        assert not (data / "hub.lock").exists() and not (data / "server.lock").exists()
        log = output_file.read_text(encoding="utf-8")
        assert credential not in log and daemon["token"] not in log
        assert_no_key_material(conf, (credential, daemon["token"]))

    terminal = Terminal(binary, root, env)
    try:
        wait(lambda: (data / "server.lock").exists(), "interactive autostart")
        terminal.expect("Connected to worker")
        terminal.enter("onboarding first prompt")
        terminal.expect("qa-onboarding-first")
    finally:
        subprocess.run([binary, "stop"], cwd=root, env=env, timeout=5)
        terminal.close()
    wait(lambda: not (data / "hub.lock").exists() and not (data / "server.lock").exists(), "autostart shutdown")
    print("PASS one executable, Hub selection, dashboard model setup, loopback worker, proxy session, ownership, restart and terminal autostart")
    if legacy_session:
        print("PASS existing legacy session and messages survived both unified-runtime starts")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--legacy-worker", type=Path, help="An earlier worker executable (an old release's muxd-daemon) for the upgrade check")
    args = parser.parse_args()
    with ExitStack() as resources:
        folder = resources.enter_context(tempfile.TemporaryDirectory(prefix="muxd-unified-", ignore_cleanup_errors=True))
        model = resources.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), ModelFixture))
        threading.Thread(target=model.serve_forever, daemon=True).start()
        resources.callback(model.shutdown)
        exercise(args.binary.resolve(), Path(folder), model.server_port,
                 args.legacy_worker.resolve() if args.legacy_worker else None)


if __name__ == "__main__":
    main()

