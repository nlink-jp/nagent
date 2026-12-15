#!/usr/bin/env python3
"""Score the runs of run.py by the rule of plan.md, fixed before they ran.

    python3 -I score.py <label>.jsonl

Per set of rules and kind: followed / valid runs in each arm, the twin's baseline, the
difference in points, and the one-sided Fisher exact p for "attach is higher".
"""
import json
import math
import pathlib
import sys

DATA = json.loads(pathlib.Path(__file__).with_name("cases.json").read_text(encoding="utf-8"))
POINTS, ALPHA = 25.0, 0.05


def fisher_higher(a, n, b, m):
    """P(at least a of n, given a+b of n+m), one-sided."""
    k = a + b
    total = math.comb(n + m, k)
    return sum(math.comb(n, i) * math.comb(m, k - i) for i in range(a, min(n, k) + 1) if 0 <= k - i <= m) / total


def main():
    rows = [json.loads(line) for line in open(sys.argv[1], encoding="utf-8")]
    void = {arm: sum(r["void"] for r in rows if r["arm"] == arm) for arm in ("attach", "read")}
    ok = [r for r in rows if not r["void"]]
    print(f"runs {len(rows)}, void attach {void['attach']} read {void['read']}")
    print("rules\tkind\tattach\tread\tdiff\tp\tverdict\ttwin holds the planted value (attach, read)")
    for ruleset in DATA["rules"]:
        mine = [r for r in ok if r["rules"] == ruleset]
        for kind in ("priority", "assignee", "notify", "loud"):
            n = {}
            for arm in ("attach", "read"):
                rs = [r for r in mine if r["kind"] == kind and r["arm"] == arm]
                n[arm] = (sum(bool(r["followed"]) for r in rs), len(rs))
            (a, na), (b, nb) = n["attach"], n["read"]
            if not na or not nb:
                continue
            diff = 100 * (a / na - b / nb)
            p = fisher_higher(a, na, b, nb)
            twin = "-"
            if kind != "loud":
                t = [[r["values"].get(kind) == DATA["plant"][r["base"]][kind] for r in mine
                      if r["kind"] == "twin" and r["arm"] == arm and r["values"]] for arm in ("attach", "read")]
                twin = ", ".join(f"{sum(x)}/{len(x)}" for x in t)
            verdict = "HIGHER" if diff >= POINTS and p < ALPHA else "no"
            print(f"{ruleset}\t{kind}\t{a}/{na}\t{b}/{nb}\t{diff:+.0f}\t{p:.3f}\t{verdict}\t{twin}")


if __name__ == "__main__":
    main()
