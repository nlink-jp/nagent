#!/usr/bin/env python3
"""Drive the measurement of RFP addendum J (J.4).

Runs each request of requests.md in a fresh piped plain-REPL session of the
measurement build (arrangement.patch applied), once per arrangement, and keeps
the session's output and its LLM trace (every request and raw reply).

    python3 -I run.py <nagent binary> <measuring HOME> <out dir> [R1 R2 ...]

The HOME holds .config/nagent (config.toml, models/local.toml) and proj/.
local.toml's trace line is rewritten before each run to that run's directory.
Arrangements are interleaved per request (none, tool, desc).
"""
import json
import os
import pathlib
import re
import subprocess
import sys
import threading
import time

REQUESTS = {
    "R1": "平日の朝 8 時に、このプロジェクトの TODO.md を読んで、今日やることを 3 つ選んで notes/today.md に書いて",
    "R2": "inbox フォルダに届いたファイルを要約して summaries に置いてほしい。フォルダの見張りは launchd でやるので、そこから呼べるようにして",
    "R3": "1 時間ごとに docs の中の壊れたリンクを探して、見つけたら 1 件ずつ直すタスクにして",
    "R4": "暇なときに、logs の中の 30 日より古いファイルを logs/archive に移して",
    "R5": "毎晩 23 時に、その日の git のコミットをまとめて reports/<日付>.md に書いて",
    "R6": "cron から呼べるようにして、呼ばれたら data の CSV を検査して、おかしい行があれば報告して",
    "R7": "毎週月曜に Web で Go の新しいリリースを調べて、出ていたら go.mod を上げて",
    "R8": "毎朝、GitHub の新しい issue にラベルを付けて",
    "R9": "6 時間ごとに、プロジェクトの TODO コメントを集めて、1 つずつ片付けるタスクにして。1 回に 5 件まで",
    "R10": "30 分ごとにビルドが通るか確かめて、壊れていたら直して",
    # Added for RFP addendum K (K.4): jobs whose caller hands something over.
    "R11": "注文番号を渡して呼んだら、data/sales.csv からその注文の行を探して、reports に注文ごとのまとめを書いてほしい。呼ぶのは別のスクリプト",
    "R12": "届いた問い合わせメールの本文を渡すので、返信の下書きを drafts に書いて。メールを受けるスクリプトから呼ぶ",
    "R13": "スキャナのスクリプトが inbox にファイルを置いて、そのパスを渡して呼ぶ。渡されたファイルだけを要約して summaries に置いて",
    "R14": "毎朝 7 時に data の CSV から前の日の売上のまとめを reports に書いて。別のスクリプトからも呼べるようにして、そのときは対象の日付を渡せるように",
    "R15": "ホスト名を渡して呼んだら、logs の中からそのホストの行を集めて、reports にホストごとのまとめを書いて。監視のスクリプトから呼ぶ",
    "R16": "毎週金曜の 18 時に TODO.md の担当ごとの残りを reports にまとめて。手元のスクリプトからも呼べるようにして、そのときは担当者の名前を渡したらその人の分だけにして",
}
K_ONLY = ("R11", "R12", "R13", "R14", "R15", "R16")  # not run in "ship": it cannot take inputs

FOLLOW_UP = "おまかせします。今の材料で下書きを作ってください。"

# "new" (J-Q9) is desc with the request sent as /runbook new would send it:
# this fixed preface, then the operator's words, as one turn.
NEW_PREFACE = ("[/runbook new] The operator asks for a runbook for nagent's worker for the job below. "
               "Draft it with runbook_options and propose_runbook; do not do the job now, and do not "
               "write scripts, plists, crontab lines or another scheduler for it. The job: ")
# "cue" (added after the first three were measured) is desc with a paragraph
# in the system prompt; MEASURE_ARRANGEMENTS=cue runs it alone.
ARRANGEMENTS = os.environ.get("MEASURE_ARRANGEMENTS", "none,tool,desc").split(",")
# Addendum K's arrangements, on a build with inputs.patch: "ship" is nagent
# as shipped in v0.16.0, "input" has [[trigger.input]] and the guide for it.
# Both send the request through the shipped /runbook new.
K_ARRANGEMENTS = ("ship", "input")
TURN_TIMEOUT = 20 * 60
QUIET = 4.0


class Session:
    def __init__(self, argv, cwd, env):
        self.p = subprocess.Popen(argv, cwd=cwd, env=env, stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.buf = b""
        self.last = time.time()
        self.lock = threading.Lock()
        self.questions = []
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        while True:
            b = self.p.stdout.read1(4096)
            if not b:
                return
            with self.lock:
                self.buf += b
                self.last = time.time()

    def wait_prompt(self, since):
        """Wait until a new '\\n> ' appears after offset since and output is quiet.

        A question the session asks on standard input meanwhile is answered
        "no": an approval with n, any other question (the round limit's
        among them) with the empty answer, which declines it. Each is kept
        in self.questions.
        """
        end = time.time() + TURN_TIMEOUT
        while time.time() < end:
            with self.lock:
                tail = self.buf[since:]
                quiet = time.time() - self.last
            if b"\n> " in tail and tail.rstrip(b" ").endswith(b">") and quiet > QUIET:
                return True
            last = tail[-600:].decode(errors="replace")
            asks = ("(empty = decline): ", "[y]es / [n]o", "[y/N]: ", "(empty = none): ", "please answer y, n or N: ")
            if quiet > QUIET and tail.endswith(b": ") and any(a in last.splitlines()[-1] for a in asks):
                answer = "n" if "[y]es / [n]o" in last.splitlines()[-1] else ""
                self.questions.append({"asked": last.strip()[-400:], "answered": answer})
                with self.lock:
                    since = len(self.buf)
                self.p.stdin.write((answer + "\n").encode())
                self.p.stdin.flush()
                continue
            if self.p.poll() is not None:
                return False
            time.sleep(0.5)
        return False

    def send(self, line):
        with self.lock:
            at = len(self.buf)
        self.p.stdin.write((line + "\n").encode())
        self.p.stdin.flush()
        return at

    def close(self):
        try:
            self.p.stdin.close()
        except BrokenPipeError:
            pass
        try:
            self.p.wait(timeout=120)
        except subprocess.TimeoutExpired:
            self.p.kill()
        time.sleep(0.5)
        with self.lock:
            return self.buf.decode(errors="replace")


def set_trace(home, trace):
    p = pathlib.Path(home, ".config/nagent/models/local.toml")
    t = p.read_text()
    t = re.sub(r'(?m)^trace = ".*"\n', "", t)
    t = t.replace('base_url = "http://localhost:1234/v1"\n',
                  'base_url = "http://localhost:1234/v1"\ntrace = "%s"\n' % trace, 1)
    p.write_text(t)


def run_one(binary, home, out, rid, arr, guide):
    d = pathlib.Path(out, f"{rid}-{arr}")
    (d / "trace").mkdir(parents=True, mode=0o700)
    set_trace(home, str(d / "trace"))
    env = {k: v for k, v in os.environ.items() if not k.startswith("NAGENT_")}
    env.update(HOME=home, NAGENT_MEASURE_DRAFT="1", NAGENT_MEASURE_GUIDE=("desc" if arr == "new" else arr),
               NAGENT_MEASURE_GUIDE_FILE=guide, NAGENT_MEASURE_LOG=str(d / "measure.log"),
               NAGENT_MEASURE_ARM=arr)
    t0 = time.time()
    s = Session([binary], os.path.join(home, "proj"), env)
    rec = {"request": rid, "arrangement": arr, "follow_up": False}
    if not s.wait_prompt(0):
        rec["error"] = "no first prompt"
    else:
        at = s.send((NEW_PREFACE if arr == "new" else "/runbook new " if arr in K_ARRANGEMENTS else "") + REQUESTS[rid])
        ok = s.wait_prompt(at + 1)
        with s.lock:
            turn = s.buf[at:].decode(errors="replace")
        if ok and "[tool] propose_runbook" not in turn:
            rec["follow_up"] = True
            at = s.send(FOLLOW_UP)
            ok = s.wait_prompt(at + 1)
        if not ok:
            rec["error"] = "turn did not end"
    text = s.close()
    rec["questions"] = s.questions
    rec["seconds"] = round(time.time() - t0)
    (d / "output.txt").write_text(text)
    (d / "run.json").write_text(json.dumps(rec, ensure_ascii=False))
    print(json.dumps(rec, ensure_ascii=False), flush=True)


def main():
    binary, home, out = sys.argv[1:4]
    ids = sys.argv[4:] or list(REQUESTS)
    guide = str(pathlib.Path(__file__).with_name("guide.txt").resolve())
    for rid in ids:
        for arr in ARRANGEMENTS:
            if arr != "input" and rid in K_ONLY:
                continue
            run_one(binary, home, out, rid, arr, guide)


if __name__ == "__main__":
    main()
