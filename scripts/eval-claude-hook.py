"""Compare native hooks and proxy using the installed Claude CLI and a loopback mock."""

import json
import os
import subprocess
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


class Provider(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        messages = req.get("messages", [])
        results = [
            b
            for m in messages
            for b in m["content"]
            if isinstance(b, dict) and b.get("type") == "tool_result"
        ]
        if results:
            value = results[-1]["content"]
            self.server.output = (
                value if isinstance(value, str) else "".join(b["text"] for b in value)
            )
            if self.server.reject and "[TokenDefrag:" in self.server.output:
                self.server.rejections += 1
                self.send_response(400)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(
                    b'{"type":"error","error":{"type":"invalid_request_error","message":"test rejection"}}'
                )
                return
        run = not results and "buildtest" in str(messages)
        block = {"type": "text", "text": "Done"}
        if run:
            block = {
                "type": "tool_use",
                "id": "toolu_01test",
                "name": "Bash",
                "input": {"command": "cat fixture.log"},
            }
        data = json.dumps(
            {
                "id": "msg_test",
                "type": "message",
                "role": "assistant",
                "model": req.get("model"),
                "content": [block],
                "stop_reason": "tool_use" if run else "end_turn",
                "usage": {"input_tokens": 100, "output_tokens": 15},
            }
        ).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def compare(binary, server, mode):
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        log = (
            "progress step abc 12345\n" * 420
            + "settings.env:2 ROUTE_BACKUP expected quartz (reference TD-4821)\n"
            + "progress step def 67890\n" * 420
        )
        (root / "fixture.log").write_text(log)
        env = {
            "PATH": os.environ["PATH"],
            "HOME": td,
            "CLAUDE_CONFIG_DIR": td + "/config",
            "TOKENDEFRAG_HOME": td + "/data",
            "ANTHROPIC_API_KEY": "mock",
            "ANTHROPIC_BASE_URL": f"http://127.0.0.1:{server.server_port}",
            "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
            "DISABLE_AUTOUPDATER": "1",
        }

        def execute(args):
            subprocess.run(
                args, cwd=td, env=env, stdout=subprocess.DEVNULL, check=True, timeout=45
            )

        installed = mode in ("native-installed", "native-bash-only")
        if mode == "native-bash-only":
            # A loopback gateway outside the mod's request allowlist. Only
            # the supported Bash result event can edit this fixture.
            env["ANTHROPIC_BASE_URL"] += "/gateway"
        if installed:
            # User-scoped plugin discovery as used by Desktop Code, with
            # isolated profiles and no changes to the actual user account.
            market = root / "local-market"
            execute([binary, "claude", "export-native", "--live", str(market)])
            execute(
                ["claude", "plugin", "validate", "--strict", str(market / "native")]
            )
            execute(["claude", "plugin", "marketplace", "add", str(market)])
            execute(
                ["claude", "plugin", "install", "tokendefrag-native@tokendefrag-local"]
            )
        elif mode != "baseline":
            flags = [] if mode == "shadow" else ["--live"]
            execute([binary, "claude", "install-hooks", *flags])
        launcher = ["claude"]
        if mode in ("proxy", "proxy-shadow"):
            launcher = [binary, "claude", "--live" if mode == "proxy" else "--shadow"]
        if mode.startswith("native") and not installed:
            launcher = [
                binary,
                "claude",
                "--native",
                "--shadow" if mode == "native-shadow" else "--live",
            ]
        server.reject, server.rejections = mode == "native-rejected", 0
        server.output = ""
        execute(
            launcher
            + [
                "-p",
                "buildtest",
                "--model",
                "claude-opus-5-6" if installed else "claude-sonnet-4-6",
                "--no-session-persistence",
                "--strict-mcp-config",
                "--disable-slash-commands",
                "--tools",
                "Bash",
                "--allowedTools",
                "Bash(cat fixture.log)",
                "--max-turns",
                "2",
            ]
        )
        output = server.output
        if mode == "native-bash-only":
            if (root / "data/stats/ledger.jsonl").exists():
                raise RuntimeError("unexpected request processing on unsupported route")
            ledger = root / "data/stats/claude-hook.jsonl"
            if not ledger.exists() or not json.loads(ledger.read_text()).get("native_fallback"):
                raise RuntimeError("missing Bash-only observation")
            if "[TokenDefrag:" not in output:
                raise RuntimeError("Bash fallback did not reach the provider")
        elif mode.startswith("native"):
            records = [
                json.loads(line)
                for line in (root / "data/stats/ledger.jsonl").read_text().splitlines()
            ]
            if not records or not all(
                r.get("native") and r.get("usage") for r in records
            ):
                raise RuntimeError("missing native step usage")
            if (root / "data/stats/claude-hook.jsonl").exists():
                raise RuntimeError("standalone hook ran alongside native mod")
            if installed and not (records[-1].get('live') and records[-1].get('priced') and records[-1]['model']=='claude-opus-5-6'):
                raise RuntimeError("Opus 5.6 rewrite was not priced")
            if server.reject and (
                server.rejections != 1
                or not records[-1].get("fallback")
                or records[-1].get("live")
            ):
                raise RuntimeError("invalid fallback accounting")
        if "ROUTE_BACKUP expected quartz (reference TD-4821)" not in output:
            raise RuntimeError(f"{mode}: missing diagnostic or tool result")
        print(
            f"{mode}: {len(output)} tool-result characters, diagnostic retained",
            flush=True,
        )
        if mode == "live":
            files = list((root / "data" / "condensed").glob("*.txt"))
            if len(files) != 1 or files[0].read_text().strip() != log.strip():
                raise RuntimeError("hook recovery failed")
        return output


if __name__ == "__main__":
    with ThreadingHTTPServer(("127.0.0.1", 0), Provider) as mock:
        threading.Thread(target=mock.serve_forever, daemon=True).start()
        results = {
            mode: compare(str(Path(sys.argv[1]).resolve()), mock, mode)
            for mode in (
                "baseline",
                "shadow",
                "live",
                "proxy-shadow",
                "proxy",
                "native-shadow",
                "native",
                "native-rejected",
                "native-installed",
                "native-bash-only",
            )
        }
        mock.shutdown()
    if not results["baseline"] == results["shadow"] == results["proxy-shadow"]:
        raise RuntimeError(
            "shadow changed the result or the hook ran alongside the proxy"
        )
    if len(results["live"]) >= len(results["baseline"]):
        raise RuntimeError("unexpected shadow or live result")
    if (
        not results["baseline"]
        == results["native-shadow"]
        == results["native-rejected"]
    ):
        raise RuntimeError("native shadow or fallback changed the original")
    if max(len(results["native"]), len(results["native-installed"])) >= len(
        results["baseline"]
    ):
        raise RuntimeError("native request mod did not shorten the tool result")
