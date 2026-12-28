"""Run real Claude Code against a scripted loopback Messages provider, no account.

Compare unmodified CLI, the Bash hook, the native request mod and the proxy on
the same multi-turn history. Count actual message bytes; usage is simulated.
"""

import http.server
import json
import os
import subprocess
import sys
import tempfile
import threading
from pathlib import Path


class Provider(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        messages = request.get("messages", [])
        encoded = json.dumps(
            messages, ensure_ascii=False, separators=(",", ":")
        ).encode()
        step = self.server.step
        prompt = f"TD-STEP-{step:02}"
        main = bool(messages) and prompt in str(messages[-1])
        if main:
            self.server.last = encoded
        text = (
            (
                f"TD-REPLY-{step:02}\n"
                + ("work item resolved, next item processed.\n" * self.server.lines)
            )
            if main
            else "OK"
        )
        response = {
            "id": f"msg_{step}",
            "type": "message",
            "role": "assistant",
            "model": request.get("model"),
            "content": [{"type": "text", "text": text}],
            "stop_reason": "end_turn",
            "usage": {
                "input_tokens": len(encoded) // 4,
                "output_tokens": len(text) // 4,
            },
        }
        if request.get("stream"):
            events = [
                {
                    "type": "message_start",
                    "message": {**response, "content": [], "stop_reason": None},
                },
                {
                    "type": "content_block_start",
                    "index": 0,
                    "content_block": {"type": "text", "text": ""},
                },
                {
                    "type": "content_block_delta",
                    "index": 0,
                    "delta": {"type": "text_delta", "text": text},
                },
                {"type": "content_block_stop", "index": 0},
                {
                    "type": "message_delta",
                    "delta": {"stop_reason": "end_turn", "stop_sequence": None},
                    "usage": response["usage"],
                },
                {"type": "message_stop"},
            ]
            data = "".join(
                f"event: {e['type']}\ndata: {json.dumps(e)}\n\n" for e in events
            ).encode()
            mime = "text/event-stream"
        else:
            data = json.dumps(response).encode()
            mime = "application/json"
        self.send_response(200)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def run(binary, server, mode):
    with tempfile.TemporaryDirectory() as td:
        env = {
            "HOME": td,
            "PATH": os.environ["PATH"],
            "CLAUDE_CONFIG_DIR": td + "/config",
            "TOKENDEFRAG_HOME": td + "/data",
            "ANTHROPIC_API_KEY": "mock",
            "ANTHROPIC_BASE_URL": f"http://127.0.0.1:{server.server_port}",
            "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
            "DISABLE_AUTOUPDATER": "1",
        }
        launcher = ["claude"]
        if mode == "hook":
            subprocess.run(
                [binary, "claude", "install-hooks", "--live"],
                cwd=td,
                env=env,
                check=True,
                stdout=subprocess.DEVNULL,
            )
        if mode in ("native", "proxy"):
            launcher = [binary, "claude", "--live"]
            if mode == "native":
                launcher.append("--native")
        sizes = []
        for step in range(1, server.turns + 1):
            server.step, server.last = step, b""
            # Isolate the planner from Claude's own compaction in every arm.
            model = (
                ["claude-sonnet-4-6"]
                if server.standard
                else ["claude-sonnet-4-6[1m]", "--autocompact", "900000"]
            )
            args = launcher + [
                "-p",
                f"TD-STEP-{step:02}",
                "--model",
                *model,
                "--tools",
                "",
                "--strict-mcp-config",
                "--disable-slash-commands",
            ]
            if step > 1:
                args.append("--continue")
            result = subprocess.run(
                args, cwd=td, env=env, capture_output=True, timeout=45, check=True
            )
            if f"TD-REPLY-{step:02}".encode() not in result.stdout or not server.last:
                raise RuntimeError(f"{mode}: missing response for step {step}")
            kept = json.loads(server.last)
            recent = [m for m in kept if m["role"] == "user"][-3:]
            if "TD-STEP-01" not in str(kept[0]) or any(
                f"TD-STEP-{n:02}" not in str(recent)
                for n in range(max(step - 2, 1), step + 1)
            ):
                raise RuntimeError(f"{mode}: lost first or recent prompts")
            sizes.append(len(server.last))
        history = list((Path(td) / "data/history").glob("*.jsonl"))
        print(mode, sizes, "total:", sum(sizes), "originals:", len(history), flush=True)
        if history and b"TD-REPLY-01" not in history[0].read_bytes():
            raise RuntimeError(f"{mode}: missing original reply")
        if not server.standard and mode in ("native", "proxy") and not history:
            raise RuntimeError(f"{mode}: no recoverable history rewrite")
        return sizes


if __name__ == "__main__":
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Provider) as server:
        server.standard = "--standard" in sys.argv[2:]
        server.lines, server.turns = (750, 21) if server.standard else (3550, 10)
        modes = [m for m in sys.argv[2:] if m != "--standard"]
        threading.Thread(target=server.serve_forever, daemon=True).start()
        results = {
            mode: run(str(Path(sys.argv[1]).resolve()), server, mode)
            for mode in (modes or ["baseline", "hook", "native", "proxy"])
        }
        server.shutdown()
    if (
        not server.standard
        and "native" in results
        and "baseline" in results
        and sum(results["native"]) >= sum(results["baseline"])
    ):
        raise RuntimeError("native mode did not reduce total message bytes")
