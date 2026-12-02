"""Run the muxd two-terminal quick start against built binaries and a local stub."""
import argparse
import json
import os
import sqlite3
import subprocess
import tempfile
import threading
import time
from contextlib import closing
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


class ModelFixture(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        if self.path != "/api/chat":
            self.send_error(404)
            return
        request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        user_messages = [message["content"] for message in request["messages"] if message["role"] == "user"]
        text = user_messages[-1]
        if "onboarding follow-up" in text and not any("onboarding first prompt" in message for message in user_messages[:-1]):
            self.send_error(400, "Resumed turn did not include the first prompt")
            return
        if text.startswith("Prompt review@1"):
            if "@ignored.txt" not in text or "fixture-private-content" in text:
                self.send_error(400, "Prompt preview expanded a file")
                return
            reply = "qa-prepared-template"
        elif text.startswith("Use skill local-review"):
            if "fixture-checklist" not in text or "fixture-private-content" in text:
                self.send_error(400, "Skill references did not respect the submitted scope")
                return
            reply = "qa-prepared-skill"
        else:
            reply = "qa-onboarding-second" if "onboarding follow-up" in text else "qa-onboarding-first"
        self.send_response(200)
        self.send_header("Content-Type", "application/x-ndjson")
        self.end_headers()
        result = [
            {"message": {"role": "assistant", "content": reply}, "done": False},
            {"done": True, "done_reason": "stop", "prompt_eval_count": 7, "eval_count": 3},
        ]
        self.wfile.write("".join(json.dumps(item) + "\n" for item in result).encode())


class Terminal:
    def __init__(self, executable, workspace, env):
        self.output = []
        if os.name == "nt":
            from winpty import PtyProcess

            proc = PtyProcess.spawn([str(executable)], cwd=str(workspace), env=env, dimensions=(36, 120))
            self.read = lambda: proc.read(4096)
            self.write = proc.write
            def close():
                if proc.isalive():
                    try:
                        proc.write("\x03")
                        for _ in range(10):
                            if not proc.isalive():
                                return
                            time.sleep(.1)
                        proc.terminate(force=True)
                    except (EOFError, OSError):
                        if proc.isalive():
                            raise

            self.close = close
        else:
            import fcntl
            import pty
            import struct
            import termios

            master, slave = pty.openpty()
            try:
                fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 36, 120, 0, 0))
                proc = subprocess.Popen([executable], cwd=workspace, env=env, stdin=slave, stdout=slave, stderr=slave, start_new_session=True)
            finally:
                os.close(slave)
            self.read = lambda: os.read(master, 4096).decode(errors="replace")
            self.write = lambda text: os.write(master, text.encode())

            def close():
                if proc.poll() is None:
                    proc.terminate()
                    proc.wait(timeout=8)
                os.close(master)

            self.close = close
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        try:
            while text := self.read():
                self.output.append(text)
        except (EOFError, OSError):
            pass

    def enter(self, text=""):
        if text:
            self.write(text)
            time.sleep(.24)
        self.write("\r")

    def expect(self, text):
        wait(lambda: text in "".join(self.output), text)


def wait(check, label):
    deadline = time.monotonic() + 16
    while time.monotonic() < deadline:
        try:
            result = check()
            if result:
                return result
        except (OSError, ValueError, sqlite3.OperationalError):
            pass
        time.sleep(.12)
    raise AssertionError("Timed out waiting for " + label)


SECRET_FIELDS = ("_api_key", "auth_token", "slack_bot_token", "slack_app_token")
BRAVE_KEY = "qa-brave-secret-7731"


def assert_no_key_material(config, values=()):
    """Fail when config.json holds a key field or any of the given secret values."""
    raw = config.read_text(encoding="utf-8")
    fields = [field for field in json.loads(raw) if field.endswith(SECRET_FIELDS)]
    assert not fields, f"config.json holds key fields {fields}"
    leaked = [value[-4:] for value in values if value and value in raw]
    assert not leaked, f"config.json holds key material ending in {leaked}"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bin_dir", type=Path, help="Directory containing the muxd executable")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="muxd-onboarding-", ignore_cleanup_errors=True) as temp:
        root = Path(temp)
        home, workspace = root / "home", root / "workspace"
        home.mkdir()
        workspace.mkdir()
        skill = workspace / ".agents/skills/local-review"
        (skill / "references").mkdir(parents=True)
        (skill / "SKILL.md").write_text("---\nname: local-review\ndescription: Review the QA fixture.\n---\nReview the fixture.\n", encoding="utf-8")
        (skill / "references/check.md").write_text("fixture-checklist", encoding="utf-8")
        (workspace / "ignored.txt").write_text("fixture-private-content", encoding="utf-8")
        env = {key: os.environ[key] for key in ("PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT") if key in os.environ}
        env.update({key: str(home) for key in ("HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA")})
        env["MUXD_CREDENTIAL_STORE"] = "file"  # keep test keys out of the OS keyring
        env.update(TERM="xterm-256color", TEMP=temp, TMP=temp, NO_PROXY="localhost,127.0.0.1")
        suffix = ".exe" if os.name == "nt" else ""
        binaries = {"muxd": args.bin_dir.resolve() / ("muxd" + suffix)}

        def command(name, *items, expected=0, **kwargs):
            proc = subprocess.run([binaries[name], *items], env=env, cwd=workspace, capture_output=True, text=True, timeout=15, encoding="utf-8", errors="replace", **kwargs)
            assert proc.returncode == expected, (name, items, proc.returncode)
            return proc.stdout + proc.stderr

        lockfile = home / ".local/share/muxd/server.lock"
        config = home / ".config/muxd/config.json"
        assert "Usage" in command("muxd", "--help")
        assert "muxd" in command("muxd", "--version")
        command("muxd", "--not-a-muxd-option", expected=2)
        assert not lockfile.exists() and not config.exists()

        with ThreadingHTTPServer(("127.0.0.1", 0), ModelFixture) as model:
            threading.Thread(target=model.serve_forever, daemon=True).start()
            try:
                url = f"http://127.0.0.1:{model.server_port}"
                configured = command("muxd", "worker", "config", input=f"ollama\n{url}\nqa-fixture\nn\n")
                assert "Configuration saved" in configured and config.is_file()
                daemon = subprocess.Popen([binaries["muxd"], "worker"], cwd=workspace, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                try:
                    token_before = wait(lambda: json.loads(lockfile.read_bytes()).get("token"), "daemon lockfile")
                    first = Terminal(binaries["muxd"], workspace, env)
                    try:
                        first.expect("Connected to worker")
                        first.enter("onboarding first prompt")
                        first.expect("qa-onboarding-first")
                        first.enter("/rename onboarding-proof")
                        first.expect("Session renamed to: onboarding-proof")
                        first.enter("/qr new")
                        wait(lambda: token_before != json.loads(lockfile.read_bytes())["token"], "rotated daemon lockfile token")
                    finally:
                        first.close()

                    second = Terminal(binaries["muxd"], workspace, env)
                    try:
                        second.expect("Connected to worker")
                        second.enter("/sessions")
                        second.expect("onboarding-proof")
                        second.write("onboarding-proof")
                        time.sleep(.25)
                        second.enter()
                        second.expect("qa-onboarding-first")
                        second.enter("onboarding follow-up")
                        second.expect("qa-onboarding-second")
                        time.sleep(.5)
                        second.enter("/prompt review@1 @ignored.txt")
                        second.expect("Prompt prepared.")
                        second.enter()
                        second.expect("qa-prepared-template")
                        time.sleep(.5)
                        second.output.clear()
                        second.enter("/skill local-review --ref references/check.md -- Check the QA repository")
                        try:
                            second.expect("fixture-checklist")
                            second.enter()
                            second.expect("qa-prepared-skill")
                            second.enter("/config set brave.api_key " + BRAVE_KEY)
                            second.expect("****" + BRAVE_KEY[-4:])
                        except AssertionError:
                            import re
                            terminal = re.sub(r"\x1b\[[0-?]*[ -/]*[@-~]", "", "".join(second.output))[-4000:]
                            print(terminal.encode("ascii", "replace").decode())
                            raise
                    finally:
                        second.close()

                    def messages_persisted():
                        with closing(sqlite3.connect(home / ".local/share/muxd/muxd.db")) as db:
                            rows = db.execute("SELECT message_count FROM sessions WHERE title = ?", ("onboarding-proof",)).fetchall()
                        return len(rows) == 1 and rows[0][0] >= 8

                    wait(messages_persisted, "all turns persisted in the resumed session")
                    token_after = json.loads(lockfile.read_bytes())["token"]
                    assert_no_key_material(config, (BRAVE_KEY, token_before, token_after))
                    stored = (home / ".config/muxd/credentials.json").read_text(encoding="utf-8")
                    assert "muxd provider keys" in stored and BRAVE_KEY in stored, "key not in the credential file"
                finally:
                    if daemon.poll() is None:
                        daemon.terminate()
                        daemon.wait(timeout=8)
            finally:
                model.shutdown()
    print("PASS clean profile, worker configuration, QR rotation, native prompt, session-picker resume, prompt preview and skill references")
    print("PASS keys and the rotated worker token stay out of config.json")


if __name__ == "__main__":
    main()
