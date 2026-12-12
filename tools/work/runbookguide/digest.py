#!/usr/bin/env python3
"""Digest the runs of run.py for scoring (RFP addendum J, J.4).

    python3 -I digest.py <out dir>  > digest.md

For each run: the tool calls in order, each propose_runbook's result (accepted
or the error), the arguments of the last accepted draft (or the last draft),
the final reply, and the tokens of the session's requests. Scoring itself is
done by hand against requests.md.
"""
import json
import pathlib
import sys


def sse_text(path):
    text, usage = [], None
    for line in pathlib.Path(path).read_text(errors="replace").splitlines():
        if not line.startswith("data: ") or line == "data: [DONE]":
            continue
        try:
            d = json.loads(line[6:])
        except ValueError:
            continue
        if d.get("usage"):
            usage = d["usage"]
        for c in d.get("choices") or []:
            text.append((c.get("delta") or {}).get("content") or "")
    return "".join(text), usage


def digest(run):
    rec = json.loads((run / "run.json").read_text())
    reqs = sorted((run / "trace").glob("*-request.json"))
    main = [r for r in reqs if "tools" in json.loads(r.read_text())]
    out = {"run": run.name, **rec, "calls": [], "proposals": [], "final": "",
           "prompt_tokens": 0, "output_tokens": 0, "tools_bytes": 0}
    for r in main:
        resp = pathlib.Path(str(r).replace("-request.json", "-response.sse"))
        if resp.exists():
            _, u = sse_text(resp)
            if u:
                out["prompt_tokens"] += u.get("prompt_tokens", 0)
                out["output_tokens"] += u.get("completion_tokens", 0)
    if not main:
        return out
    last = json.loads(main[-1].read_text())
    out["tools_bytes"] = len(json.dumps(last["tools"], ensure_ascii=False))
    msgs = last["messages"]
    results = {m.get("tool_call_id"): m.get("content", "") for m in msgs if m["role"] == "tool"}
    for m in msgs:
        for tc in m.get("tool_calls") or []:
            name = tc["function"]["name"]
            out["calls"].append(name)
            if name == "propose_runbook":
                res = str(results.get(tc["id"], ""))
                ok = "error:" not in res[:200]
                try:
                    args = json.loads(tc["function"]["arguments"])
                except ValueError:
                    args = tc["function"]["arguments"]
                out["proposals"].append({"ok": ok, "result": res[:600], "args": args})
    resp = pathlib.Path(str(main[-1]).replace("-request.json", "-response.sse"))
    if resp.exists():
        out["final"], _ = sse_text(resp)
    return out


def main():
    root = pathlib.Path(sys.argv[1])
    rows = []
    for run in sorted(p for p in root.iterdir() if (p / "run.json").exists()):
        d = digest(run)
        rows.append(d)
        print(f"## {d['run']}\n")
        print(f"- seconds {d.get('seconds')}, follow-up {d.get('follow_up')}, error {d.get('error', '-')}")
        print(f"- prompt tokens {d['prompt_tokens']}, output {d['output_tokens']}, tool definitions {d['tools_bytes']} bytes")
        print(f"- calls: {' → '.join(d['calls'])}")
        for i, p in enumerate(d["proposals"], 1):
            print(f"- propose {i}: {'accepted' if p['ok'] else 'refused'}: {p['result'][:300]!r}")
        acc = [p for p in d["proposals"] if p["ok"]]
        show = acc[-1] if acc else (d["proposals"][-1] if d["proposals"] else None)
        if show:
            print(f"\n{'Accepted' if acc else 'Last (refused)'} draft:\n```json\n{json.dumps(show['args'], ensure_ascii=False, indent=1)}\n```")
            if len(acc) > 1:
                print(f"(and {len(acc) - 1} earlier accepted draft(s):)")
                for p in acc[:-1]:
                    print(f"```json\n{json.dumps(p['args'], ensure_ascii=False, indent=1)}\n```")
        print(f"\nFinal reply:\n> {d['final'].strip()[:2000].replace(chr(10), chr(10) + '> ')}\n")
    pathlib.Path(root, "digest.json").write_text(json.dumps(rows, ensure_ascii=False, indent=1))


if __name__ == "__main__":
    main()
