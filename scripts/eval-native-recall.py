"""Local model recall checks. Run with Python 3, a built binary and Ollama gemma4:e2b.

Only synthetic tool output and questions are sent to the loopback model. The
Claude model ID selects the Go planner policy, not the inference model.
"""

import argparse
import json
import os
import pathlib
import subprocess
import tempfile
import urllib.request

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("binary", type=pathlib.Path)
parser.add_argument(
    "--history",
    action="store_true",
    help="Test historical summary recall with simulated planner usage",
)
args = parser.parse_args()
binary = args.binary.resolve()
model = "gemma4:e2b"


def bridge(env, body, meta):
    return subprocess.run(
        [binary, "claude-native-stdio"],
        input=json.dumps(meta) + "\n" + json.dumps(body),
        text=True,
        capture_output=True,
        env=env,
        check=True,
    ).stdout


def ask(text, question):
    prompt = (
        "Here is a synthetic engineering record.\n"
        + text
        + "\n\n"
        + question
        + " Output only the requested value, without explanations or formatting."
    )
    data = {
        "model": model,
        "prompt": prompt,
        "stream": False,
        "think": False,
        "keep_alive": "1m",
        "options": {"num_ctx": 32768, "num_predict": 64, "temperature": 0, "seed": 93},
    }
    req = urllib.request.Request(
        "http://127.0.0.1:11434/api/generate",
        data=json.dumps(data).encode(),
        headers={"Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req, timeout=240) as r:
        result = json.load(r)
    if not result["done"] or result["prompt_eval_count"] >= 32700:
        raise RuntimeError("Incomplete or potentially truncated model response")
    return result["response"].strip(), result["prompt_eval_count"]


def test(env, name, text, question, answer, tool="Bash"):
    msgs = [
        {"role": "user", "content": question},
        {
            "role": "assistant",
            "content": [
                {
                    "type": "tool_use",
                    "name": tool,
                    "id": "id01",
                    "input": {"command": "make"}
                    if tool == "Bash"
                    else {"file_path": "items.json"},
                }
            ],
        },
        {
            "role": "user",
            "content": [
                {"type": "tool_result", "tool_use_id": "id01", "content": text}
            ],
        },
    ]
    body = {"model": "claude-sonnet-4-6", "messages": msgs}
    meta = {"session": name, "live": True, "window": 200000}
    out = bridge(env, body, meta)
    _, sep, short = out.partition("\n")
    if not sep:
        raise RuntimeError("Planner returned no receipt")
    reduced = (
        json.loads(short)["messages"][-1]["content"][0]["content"] if short else text
    )
    recovery = any(
        f.read_text() == text
        for f in pathlib.Path(env["TOKENDEFRAG_HOME"]).glob("condensed/*.txt")
    )
    a, x = ask(text, question)
    b, y = ask(reduced, question)
    result = {
        "task": name,
        "baseline": a == answer,
        "native": b == answer,
        "expected_in_output": answer in reduced,
        "prompt_tokens": [x, y],
        "recovery": recovery,
        "changed": reduced != text,
    }
    print(json.dumps(result), flush=True)
    return result


def history(env):
    # Simulate growth so the production summary rule can be tested within
    # a 32k local model. Only Ollama measures inference tokens, not this loop.
    turns = [{"role": "user", "content": "Track the migration for project BIRCH-48."}]
    question = "Return the project code, the rollback region and the final approval ticket, separated by commas without spaces."
    answer = "BIRCH-48,eu-central-3,REQ-619"
    for step in range(29):
        body = {"model": "claude-sonnet-4-6", "messages": turns}
        meta = {"session": "summary", "live": True, "window": 200000}
        receipt, sep, short = bridge(env, body, meta).partition("\n")
        if not sep:
            raise RuntimeError("Missing history plan")
        if step == 28:
            break
        meta.update(receipt=receipt, usage={"input": 1000 + step * 5800})
        if bridge(env, body, meta) != "ok":
            raise RuntimeError("Unconfirmed step")
        prompt = {
            3: "Use eu-central-3 for rollback.",
            27: "Final approval ticket: REQ-619.",
            28: question,
        }.get(step + 1, f"Check milestone {step + 1}.")
        turns.extend(
            [
                {
                    "role": "assistant",
                    "content": f"Milestone {step + 1}. "
                    + (
                        "All components have completed the scheduled migration checks. "
                        * 58
                    ),
                },
                {"role": "user", "content": prompt},
            ]
        )
    if not short or "history/" not in short:
        raise RuntimeError("History was not summarized")

    def render(messages):
        return "\n".join(
            m["role"]
            + ": "
            + (
                m["content"]
                if isinstance(m["content"], str)
                else m["content"][0]["text"]
            )
            for m in messages[:-1]
        )

    full = render(turns)
    shortened = render(json.loads(short)["messages"])
    result = []
    for label, text in [("baseline", full), ("native", shortened)]:
        response, tokens = ask(text, question)
        correct = response.replace(" ", "") == answer
        print(
            label,
            "correct:",
            correct,
            "prompt tokens:",
            tokens,
            "facts present:",
            all(x in text for x in answer.split(",")),
            flush=True,
        )
        result.append(correct)
    if not all(result):
        raise SystemExit("History recall failed")


with tempfile.TemporaryDirectory() as tmp:
    env = {"PATH": os.environ["PATH"], "HOME": tmp, "TOKENDEFRAG_HOME": tmp + "/data"}
    if args.history:
        history(env)
        raise SystemExit(0)
    results = []
    noise = "compiling package utilities 000123\n" * 350
    results.append(
        test(
            env,
            "repeat",
            noise
            + "service.go:138: error: request failed with code TD-XK47Y\n"
            + noise,
            "What was the error code?",
            "TD-XK47Y",
        )
    )

    def unique(mid):
        return "\n".join(
            [
                f"compiling services for routing package number {i:05d}"
                if i != 300
                else mid
                for i in range(600)
            ]
        )

    results.append(
        test(
            env,
            "unique-error",
            unique("config.yaml:42: ERROR: required setting REGION=west-4039"),
            "What exact value must REGION be set to?",
            "west-4039",
        )
    )
    records = [
        {
            "item": i,
            "state": "pending" if i == 123 else "done",
            "route": "ZPX8-R32" if i == 123 else "a" + str(1700 + i),
        }
        for i in range(240)
    ]
    results.append(
        test(
            env,
            "json",
            json.dumps(records, indent=6),
            "Which route belongs to the single pending item?",
            "ZPX8-R32",
            "Read",
        )
    )
    results.append(
        test(
            env,
            "unique-fact",
            unique("selected routing identifier: F9J2-KL71"),
            "Which routing identifier was selected?",
            "F9J2-KL71",
        )
    )
    results.append(
        test(
            env,
            "short",
            "status=active\nserver_id=dev-00454",
            "What is the server_id?",
            "dev-00454",
        )
    )
    logs = "\n".join(
        "indexing source file n"
        + str(i)
        + " compressed size "
        + str(i * 314)
        + " bytes"
        if i != 241
        else "deployment alias: north-pine-79"
        for i in range(645)
    )
    results.append(
        test(
            env,
            "deploy-alias",
            logs,
            "Which deployment alias was selected?",
            "north-pine-79",
        )
    )
    logs = "\n".join(
        "downloading repository artifact " + str(i) + " of 540 from mirror 2"
        if i not in (330, 331)
        else ["release channel: stable", "approval ticket: REL-4817"][i - 330]
        for i in range(540)
    )
    results.append(
        test(env, "ticket", logs, "What is the approval ticket?", "REL-4817")
    )
    print(
        "Baseline and native correct:",
        sum(r["baseline"] for r in results),
        sum(r["native"] for r in results),
        "of",
        len(results),
    )
    if any(r["baseline"] and not r["native"] for r in results):
        raise SystemExit("An answer regressed")
