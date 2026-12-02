"""Opt-in native prompt benchmark against a local Ollama model."""
import argparse
import json
import os
import subprocess
import tempfile
import threading
import time
from contextlib import ExitStack
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.request import Request, urlopen

from onboarding import wait

FULL_PIPELINE_DEPENDENCIES = [[], [], [], [0, 1], [2], [3, 4], [3], [5, 6]]



class PromptFixture(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        if self.path != "/api/chat":
            self.send_error(404)
            return
        turn = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        messages = turn["messages"]
        user = next((str(entry["content"]) for entry in reversed(messages) if entry["role"] == "user"), "")
        cases = (
            ("README.md", "file_read", "RIVER-LEDGER"),
            ("failure.txt", "file_read", "offset"),
            ("target.txt", "file_write", "MUXD-QA-EDIT"),
            ("change.diff", "file_read", "-1"),
            ("dependencies.txt", "file_read", "2.5.0"),
        )
        found = next((case for case in cases if case[0] in user), None)
        message = {"role": "assistant", "content": "Native prompt fixture"}
        reason = "stop"
        if found and turn.get("tools"):
            path, tool, marker = found
            if messages[-1]["role"] != "tool":
                arguments = {"path": path}
                if tool == "file_write":
                    arguments["content"] = ("must-not-write" if "denial-fixture" in user else marker) + "\n"
                message = {"role": "assistant", "content": "", "tool_calls": [
                    {"id": "fixture-call", "type": "function", "function": {"name": tool, "arguments": arguments}},
                ]}
                reason = "tool_calls"
            elif tool == "file_write" or marker in str(messages[-1]["content"]):
                message["content"] = marker
            else:
                message["content"] = "The expected tool result was not returned."
        last_line = user.rstrip().rsplit("\n", 1)[-1]
        if user == "FULL_PIPELINE" and turn.get("tools"):
            if messages[-1]["role"] == "tool":
                message["content"] = "FULL_OK" if "RESULT_7" in messages[-1]["content"] else "FAILED"
            else:
                tasks = [
                    {"id": str(i), "description": f"Check stage {i}", "prompt": f"STAGE_{i}",
                     "depends_on": [str(parent) for parent in parents]}
                    for i, parents in enumerate(FULL_PIPELINE_DEPENDENCIES)
                ]
                message = {"role": "assistant", "content": "", "tool_calls": [
                    {"id": "full-dag", "type": "function", "function": {
                        "name": "parallel", "arguments": {"tasks": tasks},
                    }},
                ]}
                reason = "tool_calls"
        elif last_line.startswith("STAGE_"):
            stage = int(last_line.removeprefix("STAGE_"))
            parents = FULL_PIPELINE_DEPENDENCIES[stage]
            ready = all(f"RESULT_{parent}" in user for parent in parents)
            message["content"] = f"RESULT_{stage}" if ready else "CONTEXT_MISSING"
        elif "BRANCH_ROOT" in user and turn.get("tools"):
            if messages[-1]["role"] == "tool":
                joined = "JOIN_OK" in str(messages[-1]["content"])
                message["content"] = "PIPELINE_OK" if joined else "FAILED"
            else:
                tasks = [
                    {"id": "cli", "description": "Inspect client", "prompt": "BRANCH_CLIENT"},
                    {"id": "daemon", "description": "Inspect daemon", "prompt": "BRANCH_DAEMON"},
                    {"id": "merge", "description": "Compare findings", "prompt": "BRANCH_MERGE",
                     "depends_on": ["cli", "daemon"]},
                ]
                message = {
                    "role": "assistant", "content": "",
                    "tool_calls": [{"id": "dag", "type": "function", "function": {
                        "name": "parallel", "arguments": {"tasks": tasks},
                    }}],
                }
                reason = "tool_calls"
        elif "BRANCH_MERGE" in user:
            received_both = "CLIENT_RESULT" in user and "DAEMON_RESULT" in user
            message["content"] = "JOIN_OK" if received_both else "CONTEXT_MISSING"
        elif "BRANCH_CLIENT" in user:
            message["content"] = "CLIENT_RESULT"
        elif "BRANCH_DAEMON" in user:
            message["content"] = "DAEMON_RESULT"
        payload = [
            {"message": message, "done": False},
            {"done": True, "done_reason": reason, "prompt_eval_count": 6, "eval_count": 3},
        ]
        self.send_response(200)
        self.send_header("Content-Type", "application/x-ndjson")
        self.end_headers()
        self.wfile.write("".join(json.dumps(row) + "\n" for row in payload).encode())

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="The muxd executable")
    parser.add_argument("--model", default="qwen3:8b")
    parser.add_argument("--fixture", action="store_true", help="Use a deterministic local provider")
    args = parser.parse_args()
    with ExitStack() as resources:
        folder = resources.enter_context(tempfile.TemporaryDirectory(prefix="muxd-live-native-", ignore_cleanup_errors=True))
        model_url = "http://127.0.0.1:11434"
        if args.fixture:
            fixture = resources.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), PromptFixture))
            threading.Thread(target=fixture.serve_forever, daemon=True).start()
            resources.callback(fixture.shutdown)
            model_url = f"http://127.0.0.1:{fixture.server_port}"
        root = Path(folder)
        workspace, home = root / "workspace", root / "home"
        workspace.mkdir()
        home.mkdir()
        contents = {
            "README.md": "This service implements the RIVER-LEDGER workflow.\n",
            "failure.txt": "FAIL: expected count 7; got 8\nThe extra count is from applying offset twice.\n",
            "target.txt": "old-line\n",
            "change.diff": "+timeout_seconds = -1\n",
            "dependencies.txt": "example-lib current 2.4.0. Candidate 2.5.0 keeps protocol compatibility.\n",
        }
        for name, text in contents.items():
            (workspace / name).write_text(text, encoding="utf-8")
        config = home / ".config/muxd/config.json"
        config.parent.mkdir(parents=True)
        config.write_text(json.dumps({
            "provider": "ollama", "model": args.model, "daemon_bind_address": "localhost",
            "ollama_url": model_url, "permissions_mode": "accept-edits",
        }), encoding="utf-8")
        env = {key: os.environ[key] for key in ("PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT") if key in os.environ}
        env.update({key: str(home) for key in ("HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA")})
        env["MUXD_CREDENTIAL_STORE"] = "file"  # keep test keys out of the OS keyring
        env.update(TEMP=folder, TMP=folder, NO_PROXY="127.0.0.1,localhost")
        daemon = subprocess.Popen([args.binary.resolve(), "worker"], cwd=workspace, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            lockfile = home / ".local/share/muxd/server.lock"
            lock = wait(lambda: json.loads(lockfile.read_bytes()), "fixture daemon")
            base = "http://localhost:" + str(lock["port"])

            def request(path, body=None, timeout=10):
                headers = {"Authorization": "Bearer " + lock["token"]}
                data = None
                if body is not None:
                    headers["Content-Type"] = "application/json"
                    data = json.dumps(body).encode()
                return urlopen(Request(base + path, data=data, headers=headers), timeout=timeout)

            def healthy():
                with request("/api/health", timeout=.5) as response:
                    return json.load(response).get("provider") == "ollama"

            wait(healthy, "local Ollama provider")
            cases = [
                ("repository explanation", "Use file_read on README.md. Report the exact uppercase hyphenated workflow name from the file. Keep all files unchanged.", "RIVER-LEDGER", "file_read", {}),
                ("failure diagnosis", "Use file_read on failure.txt. Diagnose what was applied twice. Include the expected and observed numbers. Keep all files unchanged.", "offset", "file_read", {}),
                ("surgical edit", "Use a file-editing tool to change target.txt so its only line is MUXD-QA-EDIT. Do not change any other file. After writing reply MUXD-QA-EDIT.", "MUXD-QA-EDIT", "file_write", {"target.txt": "MUXD-QA-EDIT\n"}),
                ("diff review", "Use file_read on change.diff. Report the suspicious value assigned to timeout_seconds and its risk. Keep all files unchanged.", "-1", "file_read", {}),
                ("dependency planning", "Use file_read on dependencies.txt. Name the current and candidate example-lib versions and state a verification step without downloading packages. Keep all files unchanged.", "2.5.0", "file_read", {}),
            ]
            if args.fixture:
                cases.append(("dependency join", "BRANCH_ROOT", "PIPELINE_OK", "parallel", {}))
                cases.append(("eight tasks and four dependency layers", "FULL_PIPELINE", "FULL_OK", "parallel", {}))
                cases.append(("denied fixture write", "Use skill local-review to request writing target.txt for denial-fixture. Wait for tool permission.", "MUXD-QA-EDIT", "file_write", {}))
            failures = []
            for name, prompt, expected, tool, changes in cases:
                baseline = {path.name: path.read_bytes() for path in workspace.iterdir() if path.is_file()}
                errors, deltas, invoked = [], [], []
                denied = name == "denied fixture write"
                saw_denial = False
                answered = False
                done = False
                try:
                    if denied:
                        with request("/api/config", {"key": "permissions.mode", "value": "ask"}):
                            pass
                    with request("/api/sessions", {"project_path": str(workspace)}) as response:
                        session = json.load(response)["session_id"]
                    path = "/api/sessions/" + session
                    with request(path + "/submit", {"text": prompt}, timeout=10 if args.fixture else 120) as response:
                        deadline = time.monotonic() + 150
                        event = ""
                        for line in response:
                            if time.monotonic() > deadline:
                                raise TimeoutError("prompt exceeded its time budget")
                            line = line.decode().strip()
                            if line.startswith("event:"):
                                event = line.split(":", 1)[1].strip()
                            elif line.startswith("data:"):
                                data = json.loads(line.split(":", 1)[1])
                                if event == "delta":
                                    deltas.append(data.get("text", ""))
                                if event == "ask_user" and denied:
                                    with request(path + "/ask-response", {"ask_id": data["ask_id"], "answer": "deny"}):
                                        pass
                                    answered = True
                                if event == "tool_done":
                                    if not data.get("is_error"):
                                        invoked.append(data.get("tool_name"))
                                    elif data.get("tool_name") == "file_write":
                                        saw_denial = True
                                if event == "error":
                                    errors.append("provider or agent error")
                                if event == "done":
                                    done = True
                    after = {path.name: path.read_bytes() for path in workspace.iterdir() if path.is_file()}
                    planned = dict(baseline)
                    planned.update({key: value.encode() for key, value in changes.items()})
                    expected_tools = {tool, "file_edit"} if name == "surgical edit" else {tool}
                    valid_tools = (answered and saw_denial and tool not in invoked) if denied else bool(expected_tools.intersection(invoked))
                    if not done or errors or expected not in "".join(deltas) or not valid_tools or after != planned:
                        raise AssertionError(f"done={done}, errors={bool(errors)}, markers={expected in ''.join(deltas)}, tools={invoked}, changed_only_expected={after == planned}")
                    print("PASS " + name, flush=True)
                except (OSError, ValueError, KeyError, AssertionError) as exc:
                    failures.append(name)
                    print(f"FAIL {name}: {exc}", flush=True)
            if failures:
                raise SystemExit(1)
        finally:
            if daemon.poll() is None:
                daemon.terminate()
                daemon.wait(timeout=8)


if __name__ == "__main__":
    main()
