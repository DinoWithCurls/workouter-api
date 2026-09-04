#!/usr/bin/env python3
"""Drive the local server and keep every response.

Postman is fine for one call and bad for a sweep: the interesting numbers are
buried in a blob, and nothing is kept once the next Send overwrites the pane.
Every run here lands in runs/ under a timestamp, so "what did the prompt cost
before we projected the person" stays answerable a week later.

Standard library only -- no pip, no venv.

    ./scripts/run.py health
    ./scripts/run.py prompt --week 7
    ./scripts/run.py probe                      # free: measures via rejections
    ./scripts/run.py generate --week 7 --reasoning low --label baseline
    ./scripts/run.py all --label before-trim

Every command takes --label, which is appended to the filename. Use it. The
difference between a measurement and an anecdote is being able to say which
version of the prompt produced it.
"""

import argparse
import json
import os
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(HERE)
RUNS = os.path.join(REPO, "runs")


def call(base, method, path, body=None, timeout=300):
    """One HTTP call. A non-2xx is a result, not an exception: a 413 from the
    server carries the number we are here for."""
    url = base.rstrip("/") + path
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        url, data=data, method=method,
        headers={"Content-Type": "application/json"} if data else {},
    )
    started = time.time()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as res:
            raw, status = res.read(), res.status
    except urllib.error.HTTPError as e:
        raw, status = e.read(), e.code
    except urllib.error.URLError as e:
        print(f"could not reach {url}: {e.reason}", file=sys.stderr)
        print("is the server running?  go run ./cmd/server", file=sys.stderr)
        sys.exit(1)
    elapsed = time.time() - started

    try:
        parsed = json.loads(raw)
    except json.JSONDecodeError:
        parsed = {"raw": raw.decode(errors="replace")}
    return status, parsed, elapsed


def save(name, label, status, payload):
    os.makedirs(RUNS, exist_ok=True)
    stamp = datetime.now().strftime("%Y%m%d-%H%M%S")
    suffix = f"-{label}" if label else ""
    path = os.path.join(RUNS, f"{stamp}-{name}{suffix}.json")
    with open(path, "w") as f:
        json.dump({"status": status, "response": payload}, f, indent=2)
    return path


def note(line):
    """One line per run, so the whole history reads as a table."""
    os.makedirs(RUNS, exist_ok=True)
    with open(os.path.join(RUNS, "index.log"), "a") as f:
        f.write(f"{datetime.now().isoformat(timespec='seconds')}  {line}\n")


def rel(path):
    return os.path.relpath(path, REPO)


# ---------- commands ----------

def cmd_health(a):
    status, body, _ = call(a.base, "GET", "/healthz")
    path = save("health", a.label, status, body)
    print(f"HTTP {status}   plans={body.get('plansOnDisk')} logs={body.get('logsOnDisk')} "
          f"next=week {body.get('nextWeek')}   key={body.get('key')}")
    if body.get("plansOnDisk") in (0, None):
        print("no plans found -- the server's -root is pointing at the wrong folder", file=sys.stderr)
    print(f"saved {rel(path)}")
    return body


def cmd_prompt(a):
    q = f"/v1/prompt?week={a.week}" + ("&raw=true" if a.raw else "") + ("&split=true" if a.split else "")
    status, body, _ = call(a.base, "GET", q)
    path = save("prompt", a.label, status, body)
    print(f"HTTP {status}   week {body.get('week')} {body.get('mode')}   est {body.get('estTokens')} tokens")
    for b in body.get("blocks", []):
        print(f"  {b['name']:<9} {b['bytes']:>7} bytes  {b['estTokens']:>6} est")
    note(f"prompt week={body.get('week')} mode={body.get('mode')} est={body.get('estTokens')} label={a.label or '-'}")
    print(f"saved {rel(path)}")
    return body


def cmd_probe(a):
    body_in = {"week": a.week, "raw": a.raw, "split": a.split}
    if a.model:
        body_in["model"] = a.model
    if a.max_tokens:
        body_in["maxTokens"] = a.max_tokens
    status, body, elapsed = call(a.base, "POST", "/v1/probe", body_in)
    path = save("probe", a.label, status, body)

    print(f"HTTP {status}   {elapsed:.1f}s")
    for at in body.get("attempts", []):
        got = at.get("promptTokens") or at.get("requested") or at.get("error", "")
        print(f"  maxTokens {at['maxTokens']:>6} -> {at.get('status')}  {got}")
    print()
    print(f"  verdict:   {body.get('verdict')}")
    print(f"  prompt:    {body.get('promptTokens')} tokens   (est {body.get('estTokens')}, "
          f"ratio {body.get('estimateRatio')})")
    print(f"  limit:     {body.get('limit')} per minute")
    if body.get("completionHeadroom") is not None:
        h = body["completionHeadroom"]
        print(f"  headroom:  {h} tokens left for the reply" +
              ("   <-- negative: the prompt alone is over" if h < 0 else ""))
    note(f"probe week={body.get('week')} mode={body.get('mode')} est={body.get('estTokens')} "
         f"prompt={body.get('promptTokens')} headroom={body.get('completionHeadroom')} label={a.label or '-'}")
    print(f"saved {rel(path)}")
    return body


def cmd_generate(a):
    body_in = {"week": a.week, "raw": a.raw, "split": a.split}
    if a.model:
        body_in["model"] = a.model
    if a.temperature is not None:
        body_in["temperature"] = a.temperature
    if a.max_tokens:
        body_in["maxTokens"] = a.max_tokens[0]
    if a.reasoning:
        body_in["reasoningEffort"] = a.reasoning
    if a.format:
        body_in["format"] = a.format
    if a.dry_run:
        body_in["dryRun"] = True

    status, body, elapsed = call(a.base, "POST", "/v1/generate", body_in)
    path = save("generate", a.label, status, body)
    print(f"HTTP {status}   {elapsed:.1f}s   week {body.get('week')} on {body.get('model')}")

    if status == 200 and not a.dry_run:
        u = body.get("usage", {})
        print(f"  prompt {u.get('prompt_tokens')}  completion {u.get('completion_tokens')}  "
              f"total {u.get('total_tokens')}   (est {body.get('estTokens')}, ratio {body.get('estimateRatio')})")
        print(f"  finish {body.get('finishReason')}   planParsed {body.get('planParsed')}")
        if body.get("planParsed"):
            plan_path = os.path.join(
                RUNS, os.path.basename(path).replace(".json", "") + f"-week{body.get('week')}-plan.json")
            with open(plan_path, "w") as f:
                json.dump(body["plan"], f, indent=2)
            days = body["plan"].get("days", [])
            print(f"  {len(days)} days, {sum(len(d.get('exercises', [])) for d in days)} exercises "
                  f"-> {rel(plan_path)}")
        else:
            print(f"  parse failed: {body.get('planParseError')}")
        note(f"generate week={body.get('week')} model={body.get('model')} prompt={u.get('prompt_tokens')} "
             f"completion={u.get('completion_tokens')} label={a.label or '-'}")
    elif not a.dry_run:
        print(f"  {body.get('error')}   upstream {body.get('upstreamStatus')}")
        up = body.get("upstreamBody", "")
        if up:
            print(f"  {up.strip()[:300]}")
        note(f"generate REJECTED week={body.get('week')} upstream={body.get('upstreamStatus')} label={a.label or '-'}")

    print(f"saved {rel(path)}")
    return body


def cmd_all(a):
    """health -> prompt -> probe. Everything free, in the order that makes the
    next decision. Deliberately stops short of generate, which is not free."""
    cmd_health(a)
    print()
    cmd_prompt(a)
    print()
    cmd_probe(a)


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("command", choices=["health", "prompt", "probe", "generate", "all"])
    p.add_argument("--base", default=os.environ.get("WORKOUTER_API", "http://localhost:8080"))
    p.add_argument("--week", type=int, default=0, help="0 = one past the last plan on disk")
    p.add_argument("--raw", action="store_true", help="full library instead of the projection")
    p.add_argument("--split", action="store_true", help="rules and person as a system message")
    p.add_argument("--model", default="")
    p.add_argument("--temperature", type=float, default=None)
    p.add_argument("--max-tokens", type=int, nargs="*", default=None,
                   help="generate: one value. probe: the sweep, default 500 3000")
    p.add_argument("--reasoning", default="", choices=["", "low", "medium", "high"])
    p.add_argument("--format", default="", choices=["", "json_object"])
    p.add_argument("--dry-run", action="store_true")
    p.add_argument("--label", default="", help="appended to the filename; say what changed")
    a = p.parse_args()

    {"health": cmd_health, "prompt": cmd_prompt, "probe": cmd_probe,
     "generate": cmd_generate, "all": cmd_all}[a.command](a)


if __name__ == "__main__":
    main()
