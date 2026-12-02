"""Exercise daemon-owned Codex execution with a fixture and a disposable profile."""
import argparse
import json
import os
import subprocess
import tempfile
from http.client import HTTPConnection
from pathlib import Path

from onboarding import wait

FIXTURE = r"""
package main

import (
    "encoding/json"
    "fmt"
    "io"
    "os"
    "slices"
    "strings"
    "time"
)

func main() {
    if len(os.Args) == 2 && os.Args[1] == "--version" {
        fmt.Println("codex-fixture 1.0")
        return
    }
    expected := []string{"exec", "--json", "--sandbox", "read-only", "--ephemeral", "--skip-git-repo-check", "--cd"}
    if len(os.Args) != 10 || !slices.Equal(os.Args[1:8], expected) || os.Args[9] != "-" {
        os.Exit(2)
    }
    input, err := io.ReadAll(os.Stdin)
    if err != nil {
        os.Exit(3)
    }
    out := json.NewEncoder(os.Stdout)
    _ = out.Encode(map[string]any{"type":"item.completed", "item":map[string]string{"type":"agent_message", "text":strings.TrimSpace(string(input))}})
    if strings.Contains(string(input), "timeout") {
        time.Sleep(15*time.Second)
    }
    _ = out.Encode(map[string]string{"type":"turn.completed"})
}
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bin_dir", type=Path)
    args = parser.parse_args()
    suffix = ".exe" if os.name == "nt" else ""
    cli = args.bin_dir.resolve() / ("muxd" + suffix)
    with tempfile.TemporaryDirectory(prefix="muxd-codex-flow-", ignore_cleanup_errors=True) as folder:
        root = Path(folder)
        home = root / "home"
        home.mkdir()
        source = root / "main.go"
        source.write_text(FIXTURE, encoding="utf-8")
        fake = root / ("codex" + suffix)
        subprocess.run(["go", "build", "-o", fake, source], check=True, timeout=90, cwd=root)
        env = {key: os.environ[key] for key in ("PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT") if key in os.environ}
        env.update({key: str(home) for key in ("HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA")})
        env["MUXD_CREDENTIAL_STORE"] = "file"  # keep test keys out of the OS keyring
        env.update(MUXD_CODEX_BIN=str(fake), NO_PROXY="127.0.0.1,localhost", TEMP=folder, TMP=folder)
        lockfile = home / ".local/share/muxd/server.lock"

        def execute(*opts):
            return subprocess.run([cli, "run", *opts], env=env, cwd=root, capture_output=True, text=True, timeout=20)

        def start_daemon():
            child = subprocess.Popen([cli, "worker"], env=env, cwd=root, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

            def ready():
                lock = json.loads(lockfile.read_bytes())
                if lock["pid"] != child.pid or not lock.get("local_run_token"):
                    return False
                connection = HTTPConnection("localhost", lock["port"], timeout=.25)
                try:
                    connection.request("GET", "/api/health")
                    with connection.getresponse() as response:
                        return response.status == 200 and "codex" in json.load(response)["engines"]
                finally:
                    connection.close()

            try:
                wait(ready, "local execution capability")
            except BaseException:
                stop_daemon(child)
                raise
            return child

        def stop_daemon(child):
            if child.poll() is None:
                child.terminate()
                child.wait(timeout=12)

        first = start_daemon()
        try:
            result = execute("--workspace", str(root), "--", "-literal prompt")
            assert result.returncode == 0 and result.stdout.strip() == "-literal prompt", result.stderr
            run_id = result.stderr.strip().removeprefix("Run ")
            check = execute("--status", run_id)
            assert check.returncode == 0 and json.loads(check.stdout)["Status"] == "completed"
            timeout = execute("--workspace", str(root), "--timeout", "1s", "--", "timeout fixture")
            assert timeout.returncode != 0 and timeout.stdout.strip() == "timeout fixture", timeout.stderr
            timeout_id = timeout.stderr.splitlines()[0].removeprefix("Run ")
            timeout_state = execute("--status", timeout_id)
            assert json.loads(timeout_state.stdout)["Status"] == "failed"
        finally:
            stop_daemon(first)

        restarted = start_daemon()
        try:
            check = execute("--status", run_id)
            assert check.returncode == 0 and json.loads(check.stdout)["Output"] == "-literal prompt\n"
        finally:
            stop_daemon(restarted)
    print("PASS built CLI, daemon-owned Codex output, timeout and durable status after restart")


if __name__ == "__main__":
    main()
