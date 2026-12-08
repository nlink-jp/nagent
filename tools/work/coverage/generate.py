#!/usr/bin/env python3
"""機能の対応表（coverage-table.ja.md）を raw/*.tsv と原典の検索から組み立てる。

    python3 -I generate.py <gem-agent のパス> <lagent のパス> > coverage-table.ja.md

raw/*.tsv は extract/（go/ast）が書く。ここで人が決めたのは
「形が違う」の理由と「nagent での扱い（案）」の列だけで、どちらも
このファイルの中の辞書（PLAN_* / SHAPE_*）にある。行の有無・区分の
両方/片方・出典の file:line は機械で決まる。
"""
import os
import re
import sys
from collections import OrderedDict, Counter

HERE = os.path.dirname(os.path.abspath(__file__))
GEM, LAG = sys.argv[1], sys.argv[2]
REPOS = {"gem": GEM, "lag": LAG}
NAME = {"gem": "gem-agent", "lag": "lagent"}


def raw(repo, mode):
    p = os.path.join(HERE, "raw", f"{NAME[repo]}.{mode}.tsv")
    with open(p) as f:
        return [l.rstrip("\n").split("\t") for l in f if l.strip()]


def commit(repo):
    with open(os.path.join(HERE, "raw", f"{NAME[repo]}.commit")) as f:
        return f.read().strip()


_src_cache = {}


def sources(repo):
    if repo in _src_cache:
        return _src_cache[repo]
    root = REPOS[repo]
    out = []
    for d in ("cmd", "internal"):
        for dp, dn, fn in os.walk(os.path.join(root, d)):
            dn[:] = sorted(x for x in dn if x != "testdata")
            for n in sorted(fn):
                if n.endswith(".go") and not n.endswith("_test.go"):
                    p = os.path.join(dp, n)
                    with open(p, encoding="utf-8") as f:
                        out.append((os.path.relpath(p, root), f.read().split("\n")))
    _src_cache[repo] = out
    return out


def find(repo, pattern, path_prefix=None):
    """pattern（正規表現）に最初に当たる非テストの行の file:line。"""
    if pattern is None:
        return ""
    pat = re.compile(pattern.replace("{A}", NAME[repo]))
    for rel, lines in sources(repo):
        if path_prefix and not rel.startswith(path_prefix):
            continue
        for i, l in enumerate(lines, 1):
            if pat.search(l):
                return f"{rel}:{i}"
    return ""


def md(s):
    return (s or "").replace("|", "\\|").replace("\n", " ")


def code(s):
    if not s:
        return ""
    return "`" + s.replace("`", "'").replace("|", "\\|") + "`"


class Row:
    def __init__(self, item, gem="", gsrc="", lag="", lsrc="", shape="", plan="", extra=None):
        self.item, self.gem, self.gsrc, self.lag, self.lsrc = item, gem, gsrc, lag, lsrc
        self.shape, self.plan, self.extra = shape, plan, extra or {}

    @property
    def kubun(self):
        if self.gem and self.lag:
            return "形が違う" if self.shape else "両方"
        return "gem-agent のみ" if self.gem else "lagent のみ"

    @property
    def judge(self):
        return self.plan.startswith("要判断")


SECTIONS = OrderedDict()

# 表を作った後で決まり、行に書き足したこと（節のキーと項目 → 「扱い」の欄の末尾に足す文）。
# 要判断の一覧には足さない：一覧は、表を作ったときに決めきれなかったものの控えである。
_F_ENV = "。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5）"
_F_GOOGLE = "。**追補 F でやめた**：読まない。設定されていても起動は止めない（詳細設計 §23.5）"
AFTER = {
    ("flags", "（ルート） `--model`"): "。**追補 F でやめた**：定義だけを残し、付けた起動を案内つきで断る（詳細設計 §23.5）",
    ("env", "プロジェクト（Vertex）"): _F_ENV,
    ("env", "プロジェクト（Google 標準）"): _F_GOOGLE,
    ("env", "ロケーション（Vertex）"): _F_ENV,
    ("env", "ロケーション（Google 標準）"): _F_GOOGLE,
    ("env", "モデル名"): _F_ENV,
    ("env", "OpenAI 互換の provider"): _F_ENV,
    ("env", "OpenAI 互換の base_url"): _F_ENV,
    ("env", "OpenAI 互換の api_key"): _F_ENV,
    ("env", "reasoning_effort"): _F_ENV,
    ("env", "LLM の要求・応答の記録先"): _F_ENV,
}


def section(key, title):
    SECTIONS[key] = {"title": title, "rows": [], "notes": [], "method": ""}
    return SECTIONS[key]


def default_plan(r, both="同名で持つ", gem_only="同名で持つ（gem-agent のみ。上位互換として入れる）",
                 lag_only="同名で持つ（lagent のみ。gem-agent の結果を変えないので入れる）"):
    if r.plan:
        return
    r.plan = both if (r.gem and r.lag) else (gem_only if r.gem else lag_only)


# ---------------------------------------------------------------- 1. flags
s = section("flags", "1. CLI フラグ")
s["method"] = ("extract `flags`：`*.Flags()/PersistentFlags()` の上の `String|Bool|StringSlice|StringArray…[Var][P]` 呼び出しを "
               "go/ast で拾い、名前・短縮・型・既定値・属するコマンド変数を出す。cobra が自動で足す `--help`・`--version` は "
               "`rootCmd.Version =` の行を出典に手で 1 行ずつ足した。")
CMDVAR = {"rootCmd": "（ルート）", "sessionsCmd": "sessions", "trustCmd": "trust",
          "workdirsCmd": "workdirs", "workdirsCleanCmd": "workdirs clean"}
PLAN_FLAGS = {
    ("（ルート）", "--config"): "同名で持つ（既定を `~/.config/nagent/config.toml` に）",
    ("（ルート）", "--model"): "要判断：プロファイル化した後、どの用途のどのプロファイルのモデルを上書きするかを詳細設計で決める（主モデルの用途が自然）",
    ("（ルート）", "--thinking"): "要判断：gem-agent の段階語（minimal…xhigh・default）と lagent の reasoning_effort は語彙が違う。kind=openai のプロファイルで何に写すか決める",
    ("（ルート）", "--allow"): "同名で持つ（説明文の差＝lagent は資格情報の読み取りも必ず聞く。挙動の差は裁定表へ。gem-agent を正とすると緩む）",
    ("（ルート）", "--continue"): "同名で持つ（nagent の transcript だけが対象。旧 transcript は再開しない — RFP）",
    ("（ルート）", "--resume"): "同名で持つ（同上）",
    ("trust", "--config"): "同名で持つ（既定を `~/.config/nagent/config.toml` に）",
}
fl = {}
for repo in ("gem", "lag"):
    for c in raw(repo, "flags"):
        cmd, name, short, typ, dflt, _fs, usage, pos = c
        key = (CMDVAR.get(cmd, cmd), name)
        form = name + (f" / -{short}" if short else "") + f"（{typ}、既定 {dflt}）"
        fl.setdefault(key, {})[repo] = (form, pos, usage)
for repo in ("gem", "lag"):
    vpos = find(repo, r"rootCmd\.Version = ")
    fl.setdefault(("（ルート）", "--help / -h（cobra 自動）"), {})[repo] = ("--help / -h", vpos, "")
    fl.setdefault(("（ルート）", "--version / -v（cobra 自動）"), {})[repo] = ("--version / -v", vpos, "")
for key, v in fl.items():
    g, l = v.get("gem"), v.get("lag")
    r = Row(f"{key[0]} {code(key[1])}", code(g[0]) if g else "", g[1] if g else "",
            code(l[0]) if l else "", l[1] if l else "")
    if g and l and g[2] != l[2] and key[1] not in ("--config", "--resume", "--allow"):
        r.shape = "説明文が違う"
    if key[1] == "--allow" and g and l:
        r.shape = ""  # 形は同じ。説明文の差は案の欄に書いた
    r.plan = PLAN_FLAGS.get(key, "")
    default_plan(r)
    s["rows"].append(r)
s["notes"].append("`--config`・`--resume` の説明文は既定パスとコマンド名だけが違う（両方）。")

# ---------------------------------------------------------------- 2. subcommands
s = section("subcommands", "2. サブコマンド")
s["method"] = ("extract `commands`：`&cobra.Command{…}` の `Use`・`Short`・`Hidden`・`Args` と `AddCommand(…)` を go/ast で拾う。"
               "cobra が自動で足す `help`・`completion` は `rootCmd` の定義行を出典に手で足した（どちらのリポも "
               "`CompletionOptions` を設定していない — `grep -n CompletionOptions cmd/*.go` が空）。")
PLAN_SUB = {
    "version": "同名で持つ（lagent のみ。gem-agent では `gem-agent version` が最初のメッセージとして会話に流れる — ルートが `MaximumNArgs(1)`）",
    "__file-read": "同名で持つ（隠し・内部用。サンドボックスの中でファイルを読む子プロセス）",
    "help": "同名で持つ（cobra 既定）",
    "completion": "要判断：cobra が黙って足す。持つなら明示し、要らないなら `CompletionOptions.DisableDefaultCmd` で外す",
    "（ルート） [first message]": "同名で持つ（`nagent [first message]`）",
}
subs = OrderedDict()
for repo in ("gem", "lag"):
    parent = {}
    for c in raw(repo, "commands"):
        if c[0] == "ADD":
            parent[c[2]] = c[1]
    for c in raw(repo, "commands"):
        if c[0] != "CMD":
            continue
        use, short, hidden, args, pos = c[1], c[2], c[3], c[4], c[5]
        word = use.split()[0]
        if word in ("gem-agent", "lagent"):
            key = "（ルート） [first message]"
        elif word == "clean":
            key = "workdirs clean"
        elif word == "__file-read":
            key = "__file-read"
        else:
            key = word
        if key == "__file-read" or "fileChildCommand" in use:
            key = "__file-read"
        subs.setdefault(key, {})[repo] = (f"{use} — {short}" + ("（隠し）" if "true" in hidden else ""), pos)
for repo in ("gem", "lag"):
    p = find(repo, r"^var rootCmd = &cobra\.Command")
    subs.setdefault("help", {})[repo] = ("help（cobra 自動）", p)
    subs.setdefault("completion", {})[repo] = ("completion（cobra 自動）", p)
for key, v in subs.items():
    g, l = v.get("gem"), v.get("lag")
    r = Row(code(key), md(g[0]) if g else "", g[1] if g else "", md(l[0]) if l else "", l[1] if l else "")
    r.plan = PLAN_SUB.get(key, "")
    default_plan(r)
    s["rows"].append(r)
s["notes"].append("RFP が挙げる「clean」は単独のサブコマンドではなく `workdirs clean`。`nagent import` はどちらにも無い新設なので行に数えない。")

# ---------------------------------------------------------------- 3. slash
s = section("slash", "3. スラッシュコマンドと入力の記法")
s["method"] = ("extract `slash`：cmd/ と internal/tui/ の文字列リテラルのうち `/[a-z-]+…` の形のものを全部拾い（raw/*.slash.tsv）、"
               "補完の一覧 `slashCompletions` と `slashOutput`／`memorySlash`／`riskbookCmd`／TUI の横取り（`input == \"/…\"`）の "
               "分岐を 1 つずつ行にした。出典は下の正規表現が最初に当たる行（generate.py の SLASH）。")
SLASH = [
    # (item, gem 正規表現, lag 正規表現, 案)
    ("/help", r'case "/help"', r'case "/help"', ""),
    ("/tools", r'case "/tools"', r'case "/tools"', ""),
    ("/auto [on|off]", r'case "/auto"', r'case "/auto"', ""),
    ("/readonly [on|off]", r'case "/readonly"', r'case "/readonly"', ""),
    ("/readonly auto [on|off]", r'sub == "auto" && \(arg2', None, ""),
    ("/add-dir <path>", r'case "/add-dir", "/read-dir", "/dirs"', r'case "/add-dir", "/read-dir", "/dirs"', ""),
    ("/read-dir <path>", r'case "/add-dir", "/read-dir", "/dirs"', r'case "/add-dir", "/read-dir", "/dirs"', ""),
    ("/dirs", r'case "/add-dir", "/read-dir", "/dirs"', r'case "/add-dir", "/read-dir", "/dirs"', ""),
    ("/thinking [level|default]", r'case "/thinking"', None,
     "要判断：`--thinking` と同じ（kind=openai での語彙）"),
    ("/usage", r'case "/usage"', r'case "/usage"', ""),
    ("/version", r'case "/version"', r'case "/version"', ""),
    ("/memory", r'case "/memory"', r'case "/memory"', ""),
    ("/remember [global] <name> <fact>", None, r'case "/remember", "/forget"', ""),
    ("/forget [global] <name>", None, r'case "/remember", "/forget"', ""),
    ("/skills", r'case "/skills"', r'case "/skills"', ""),
    ("/skills reload", r'fields\[0\] == "/mcp" \|\| fields\[0\] == "/skills"\) && sub != ""', None, ""),
    ("/skill <name> [args]", r'input != "/skill"', r'input != "/skill"', ""),
    ("/clear", r'case "/clear"', r'case "/clear"', ""),
    ("/quit・/exit", r'case "/quit", "/exit"', r'case "/quit", "/exit"', ""),
    ("/mcp", r'case "/mcp":', r'case "/mcp":', ""),
    ("/mcp reload", r'if sub == "reload"', r'if sub == "reload"', ""),
    ("/mcp load <server>", r'fields\[0\] == "/mcp" && sub == "load"', r'fields\[0\] == "/mcp" && sub == "load"', ""),
    ("/show <path>", r'if fields\[0\] == "/show"', r'if fields\[0\] == "/show"', ""),
    ("/settings", r'input == "/settings" && m\.settingsData', r'input == "/settings" && m\.settingsData',
     "同名で持つ（RFP：どの用途がどのバックエンドを使うかをここに出す）"),
    ("/compact", r'input == "/compact" && m\.compact', r'input == "/compact" && m\.compact', ""),
    ("/riskbook [show]", r'case "", "show":', None, ""),
    ("/riskbook reload", r'case "reload":', None, ""),
    ("/riskbook clear", r'case "clear":', None, ""),
    ("/riskbook learn", r'input == "/riskbook learn" && m\.riskbook', None,
     "同名で持つ（学習の下書きに使うモデルの用途・プロファイルは詳細設計。既定は主モデル）"),
    ("`!<command>`（シェルの直接実行）", r'if strings\.HasPrefix\(input, "!"\)', r'if strings\.HasPrefix\(input, "!"\)', ""),
    ("`@<path>`（添付）", r'^func Expand\(', r'^func Expand\(', ""),
    ("Tab 補完（コマンド名と /skill の後のスキル名）", r'^func slashCompletions', r'^func slashCompletions', ""),
]
for item, gp, lp, plan in SLASH:
    gs = find("gem", gp) if gp else ""
    ls = find("lag", lp) if lp else ""
    r = Row(item if item.startswith("`") or not item.startswith("/") else code(item),
            "あり" if gs else "", gs, "あり" if ls else "", ls, plan=plan)
    default_plan(r)
    s["rows"].append(r)
gcomp = find("gem", r'"/add-dir", "/auto", "/clear"')
lcomp = find("lag", r'"/add-dir", "/auto", "/clear"')
s["notes"].append(f"補完の一覧の文字列は gem-agent 21 個（{gcomp}）、lagent 21 個（{lcomp}）。`/quit` と `/exit` を 1 つと数えると各 20 個。"
                  "和集合は 23 個（22 個）で、RFP の「20 個」はどちらか片方の数に当たる。")
s["notes"].append("TUI は `/auto`・`/clear`・`/settings`・`/compact`・`/riskbook learn` を `slashOutput` より前で横取りする（フッタの表示を古くしないため）。"
                  "lagent の `/skills reload` は分岐が無く、`/skills` の一覧として扱われる（`sub` を見ない）。")

# ---------------------------------------------------------------- 4. config
s = section("config", "4. 設定キー")
s["method"] = ("extract `toml`：`toml:\"…\"` タグを持つ構造体を go/ast で全部集め、どの構造体からも参照されない型を根として "
               "キーの道筋を組む（config.toml＝`Config`、プロジェクトの設定＝`ProjectConfig`、承認方針＝`PolicyFile`）。"
               "既定値は extract `defaults`：`defaults()` の中の複合リテラルをフィールド→タグで辿った値。載っていないキーの既定は"
               "ゼロ値（空・false・0）。gem-agent の `internal/telemetry.Config` は `[telemetry]` の写しなので除いた。"
               "例示ファイル（config.example.toml・*.example.project.toml）は全キーが有効行かコメント行で現れることを確かめた。")
ROOTFILE = {"internal/config.Config": "config.toml", "internal/config.ProjectConfig": "プロジェクト",
            "internal/config.PolicyFile": "policy.toml"}
# lagent のキー → 同じ目的の gem-agent のキー（形が違う）
SHAPE_CFG = {
    "llm.model": ("model.name", "表とキーの名前が違う（lagent は [llm] にエンドポイントとモデルをまとめる）"),
    "llm.reasoning_effort": ("model.thinking", "語彙が違う（gem-agent：minimal|low|medium|high|xhigh、lagent：サーバに渡す reasoning_effort）"),
    "llm.risk_model": ("model.risk", "表とキーの名前が違う"),
    "llm.risk_reasoning_effort": ("model.risk_thinking", "名前と語彙が違う。lagent は既定 \"none\""),
}
PLAN_CFG = {
    "config.toml gcp.project": "[backend.<name>] へ移す（kind=vertex）",
    "config.toml gcp.location": "[backend.<name>] へ移す（kind=vertex、既定 \"global\"）",
    "config.toml gcp.bucket": "要判断：添付の GCS 中継。Vertex のプロファイルの項目にするか、用途をまたぐ共通の表に残すか",
    "config.toml model.name": "[backend.<name>] へ移す（プロファイルのモデル名）",
    "config.toml model.context_window": "[backend.<name>] へ移す（lagent は provider から自動で測り、openai では必須）",
    "config.toml model.summary": "[backend.<name>] へ移す（用途「要約」が使うプロファイルの指定に — RFP）",
    "config.toml model.safety": "Vertex プロファイルでのみ",
    "config.toml model.thinking": "要判断：プロファイルの項目にするのは確かだが、kind ごとの語彙をどう揃えるか",
    "config.toml model.risk": "[backend.<name>] へ移す（用途「リスク評価」が使うプロファイルの指定に）",
    "config.toml model.risk_thinking": "要判断：思考の段階を用途の側に置くかプロファイルの側に置くか（語彙の差もある）",
    "config.toml model.librarian": "[backend.<name>] へ移す（用途「ツールの検索役」が使うプロファイルの指定に）",
    "config.toml model.librarian_thinking": "要判断：model.risk_thinking と同じ",
    "config.toml llm.provider": "[backend.<name>] へ移す（kind=openai の項目。文脈長をどこへ聞くかだけを選ぶ）",
    "config.toml llm.base_url": "[backend.<name>] へ移す（kind=openai）",
    "config.toml llm.api_key": "[backend.<name>] へ移す（kind=openai。秘密を設定ファイルに置く形は引き継ぐ）",
    "config.toml mcp.advertise": "要判断：語彙と既定が違う（gem-agent：all|on-request・既定 all、lagent：deferred|all・既定 deferred）。gem-agent を正とすると lagent の利用者は既定が変わる。import で deferred→on-request に写すか",
    "config.toml approval.model_tier": "要判断：lagent だけの自動承認のモデルの段の切り替え（off|shell）。gem-agent の自動承認のモデルの段との対応を裁定表で決める",
    "config.toml telemetry.enabled": "要判断：RFP は送り先（OTLP・Cloud Logging・ローカルのログ）ごとに有効にする形。いまの 1 つの enabled＋backend から形を変える",
    "config.toml telemetry.backend": "要判断：同上（gcp は Cloud Logging の送り先に当たる）",
    "config.toml hooks.user_prompt_submit[].matcher": "同名で持つ（構造体にはあるが、検証で拒否される — 値を書くと起動しない）",
    "config.toml hooks.session_end[].matcher": "同名で持つ（同上）",
}
cfg = OrderedDict()
dflt = {"gem": {}, "lag": {}}
for repo in ("gem", "lag"):
    for c in raw(repo, "defaults"):
        if c[0] == "defaults":
            dflt[repo][c[1]] = c[2]
    for c in raw(repo, "toml"):
        rootname, key, kind, typ, pos = c
        if kind != "key" or rootname not in ROOTFILE:
            continue
        k = key
        if repo == "lag" and key in SHAPE_CFG:
            k = SHAPE_CFG[key][0]
        ident = f"{ROOTFILE[rootname]} {k}"
        d = dflt[repo].get(key, "") if rootname.endswith(".Config") else ""
        form = f"{key}（{typ}" + (f"、既定 {d}" if d else "") + "）"
        cfg.setdefault(ident, {})[repo] = (form, pos, key)
for ident, v in cfg.items():
    g, l = v.get("gem"), v.get("lag")
    fname, k = ident.split(" ", 1)
    label = {"config.toml": "config.toml", "プロジェクト": ".gem-agent.toml / .lagent.toml", "policy.toml": "policy.toml"}[fname]
    r = Row(f"{label}：{code(k)}", code(g[0]) if g else "", g[1] if g else "", code(l[0]) if l else "", l[1] if l else "")
    if g and l and l[2] in SHAPE_CFG:
        r.shape = SHAPE_CFG[l[2]][1]
    if g and l and g[0] != l[0] and not r.shape:
        # 同じキーで既定値が違う
        gd = dflt["gem"].get(g[2], ""); ld = dflt["lag"].get(l[2], "")
        if gd != ld:
            r.shape = f"既定値が違う（{gd or '空'} / {ld or '空'}）"
    r.plan = PLAN_CFG.get(ident, "")
    if not r.plan and fname == "policy.toml":
        r.plan = "import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP）"
    if not r.plan and fname == "プロジェクト":
        r.plan = "同名で持つ（`.nagent.toml` で。旧い名前のファイルは読まない — 要確認は §9）"
    default_plan(r)
    s["rows"].append(r)

# ---------------------------------------------------------------- 5. env
s = section("env", "5. 環境変数")
s["method"] = ("extract `env`：`os.Getenv|LookupEnv|Setenv|Unsetenv` の呼び出し（引数は定数まで解決）。extract `envlit`：環境変数の"
               "形（`[A-Z]+_[A-Z0-9_]+`）をした文字列リテラルを全部拾う — 設定の上書き表（applyEnv）・子へ渡す表（runtimeOwnEnv／"
               "childExportEnv）・端末の判定（termimg の `env(\"…\")`）はこちらで当たる。`MAX_TOKENS`（終了理由）は環境変数ではないので除いた。"
               "`_` の無い名前（LANG・TERM・TMUX）と SDK が読むもの（OTEL_EXPORTER_OTLP_HEADERS）は grep で足した。"
               "テスト専用は `_test.go` の `os.Getenv(\"…\")` と `char*Env` 定数から別表にした。")
ENVROWS = [
    # (表示, gem 名, lag 名, 区分の形, 案)
    ("プロジェクト（Vertex）", "GEMAGENT_PROJECT", None, "", "要判断：Vertex のプロファイルが複数あり得る。NAGENT_PROJECT がどのプロファイルに効くか決める"),
    ("プロジェクト（Google 標準）", "GOOGLE_CLOUD_PROJECT", None, "", "要判断：同上（標準の名前なので名前は残す。効き先を決める）"),
    ("ロケーション（Vertex）", "GEMAGENT_LOCATION", None, "", "要判断：GEMAGENT_PROJECT と同じ"),
    ("ロケーション（Google 標準）", "GOOGLE_CLOUD_LOCATION", None, "", "要判断：同上"),
    ("モデル名", "GEMAGENT_MODEL", "LAGENT_MODEL", "効き先のキーが違う（model.name / llm.model）", "要判断：NAGENT_MODEL に改名。どのプロファイルに効くかは --model と同じ判断"),
    ("OpenAI 互換の provider", None, "LAGENT_PROVIDER", "", "要判断：プロファイル単位の値を 1 つの環境変数で上書きする形を決める（NAGENT_ に改名は確か）"),
    ("OpenAI 互換の base_url", None, "LAGENT_BASE_URL", "", "要判断：同上"),
    ("OpenAI 互換の api_key", None, "LAGENT_API_KEY", "", "要判断：同上"),
    ("reasoning_effort", None, "LAGENT_REASONING_EFFORT", "", "要判断：同上（--thinking の語彙の判断にも依る）"),
    ("状態のディレクトリ", "GEMAGENT_STATE_DIR", "LAGENT_STATE_DIR", "", "NAGENT_ に改名（NAGENT_STATE_DIR）"),
    ("MCP サーバの stderr の扱い", "GEMAGENT_MCP_STDERR", "LAGENT_MCP_STDERR", "", "NAGENT_ に改名"),
    ("LLM の要求・応答の記録先", None, "LAGENT_LLM_TRACE", "", "要判断：NAGENT_LLM_TRACE に改名するとして、kind=vertex で何を書くか（いまは OpenAI 互換の要求 JSON と SSE だけ）"),
    ("子へ渡す：セッションの作業ディレクトリ", "GEMAGENT_WORK_DIR", "LAGENT_WORK_DIR", "", "NAGENT_ に改名（子・フック・スクリプトの読み手には名前の変更になる）"),
    ("子へ渡す：セッション ID", "GEMAGENT_SESSION_ID", "LAGENT_SESSION_ID", "", "NAGENT_ に改名（同上）"),
    ("子へ渡す：プロジェクトのディレクトリ", "GEMAGENT_PROJECT_DIR", "LAGENT_PROJECT_DIR", "", "NAGENT_ に改名（同上）"),
    ("GCS の課金先（一時的に設定して戻す）", "GOOGLE_CLOUD_QUOTA_PROJECT", None, "", "Vertex プロファイルでのみ（gcp.bucket の判断に従う）"),
    ("OTLP の認証ヘッダ（SDK が読む）", "OTEL_EXPORTER_OTLP_HEADERS", None, "", "同名で持つ（telemetry.headers_file が無いときの代わり）"),
    ("East Asian Width", "RUNEWIDTH_EASTASIAN", "RUNEWIDTH_EASTASIAN", "", ""),
    ("表示の言語", "LC_ALL", "LC_ALL", "", ""),
    ("表示の言語", "LC_MESSAGES", "LC_MESSAGES", "", ""),
    ("表示の言語", "LANG", "LANG", "", ""),
    ("端末の画像の判定", "TERM", "TERM", "", ""),
    ("端末の画像の判定", "TERM_PROGRAM", "TERM_PROGRAM", "", ""),
    ("端末の画像の判定", "TMUX", "TMUX", "", ""),
    ("端末の画像の判定", "KITTY_WINDOW_ID", "KITTY_WINDOW_ID", "", ""),
    ("端末の画像の判定", "GHOSTTY_RESOURCES_DIR", "GHOSTTY_RESOURCES_DIR", "", ""),
    ("`.mcp.json`／mcp.json の `${VAR}` 展開（運用者の任意の変数）", "${VAR}", "${VAR}", "", "同名で持つ（Claude Code の形のまま — RFP）"),
]


def envsrc(repo, name):
    if name is None:
        return ""
    if name == "${VAR}":
        return find(repo, r"os\.LookupEnv\(name\[:i\]\)")
    for c in raw(repo, "env"):
        if c[1] == name:
            return c[2]
    for c in raw(repo, "envlit"):
        if c[0] == name:
            return c[1]
    if name == "OTEL_EXPORTER_OTLP_HEADERS":
        return find(repo, r"OTEL_EXPORTER_OTLP_HEADERS")
    return find(repo, r'"' + re.escape(name) + r'"')


for label, gn, ln, shape, plan in ENVROWS:
    gs, ls = envsrc("gem", gn), envsrc("lag", ln)
    r = Row(md(label), code(gn) if gs else "", gs, code(ln) if ls else "", ls, shape=shape, plan=plan)
    default_plan(r)
    s["rows"].append(r)
# 抽出に当たったのに表に無い名前が無いか（取りこぼしの検査）
known = {x for row in ENVROWS for x in (row[1], row[2]) if x}
missed = set()
for repo in ("gem", "lag"):
    for c in raw(repo, "envlit"):
        if c[0] not in known and c[0] != "MAX_TOKENS":
            missed.add(c[0])
    for c in raw(repo, "env"):
        if not c[1].startswith("<") and c[1] not in known:
            missed.add(c[1])
s["notes"].append("取りこぼしの検査：抽出に当たって表に無い名前 = " + (", ".join(sorted(missed)) if missed else "なし") + "。")
s["notes"].append("`sandbox.scratch_caches` が拒む名前（PATH・HOME・TMPDIR・TMP・TEMP・SHELL・USER）は読む変数ではなく、子の環境に書かせない名前の一覧なので行にしていない。")
TESTENV = [
    ("GEMAGENT_CHARACTERIZE_CHILD/SCRIPT/RECORD/ARGS/EXIT/MODEL_FAILS", "gem-agent", "cmd/characterize_test.go:42"),
    ("LAGENT_CHARACTERIZE_CHILD/SCRIPT/RECORD/ARGS/MODEL_FAILS、CHARACTERIZE_LAGENT_EXIT", "lagent", "cmd/characterize_test.go:42"),
    ("GEM_TEST_PROJECT・GEM_TEST_MODEL・GEM_TEST_PDF・GEM_TEST_LEVELS・GEM_TEST_SWITCH・GEM_TEST_CORPUS_BYTES（実機の Vertex を叩く試験）", "gem-agent", "_test.go 各所"),
    ("RISKBENCH_REPS・RISKBENCH_CONFIGS・RISKBENCH_CALL_TIMEOUT・LIB_TASKS・MCP_DUMP・MCP_DUMP_OUT", "gem-agent", "_test.go 各所"),
    ("LAGENT_LIVE_BASE_URL・LAGENT_LIVE_MODEL・LAGENT_LIVE_PROVIDER・LAGENT_LIVE_REPS・LAGENT_LIVE_RULEBOOK", "lagent", "_test.go 各所"),
    ("GODEBUG（テストが読むだけ）", "gem-agent", "_test.go"),
]

# ---------------------------------------------------------------- 6. tools
s = section("tools", "6. モデルに見せる組み込みツール")
s["method"] = ("extract `tools`：`Tool{…}` の複合リテラルのうち `Parameters` を持つもの（本番の `registry.Register` と "
               "`Registry` の組み込み一覧に渡るもの。_test.go は読まない）を go/ast で拾い、`Name`（定数まで解決）・`Mutating`・"
               "`MutatesWith`・`WaitsOnOperator`・`properties` のキーと型・`required` を出す。パラメータの差は機械で比べた。")
PLAN_TOOLS = {
    "web_search": "Vertex プロファイルでのみ（OpenAI 互換では MCP の brave-search で補う — RFP）",
    "web_fetch": "Vertex プロファイルでのみ（同上、MCP の web-fetch）",
    "summarize_file": "同名で持つ（用途「要約」のプロファイルで動く — RFP）",
    "find_tools": "同名で持つ（用途「ツールの検索役」のプロファイルで動く。mcp.advertise=on-request のときだけ登録）",
    "agentic_file_search": "同名で持つ（主モデルのプロファイルで動く子のループ）",
    "read_document": "要判断：PDF はそのまま会話に添付してモデルが読む（Vertex の機能）。kind=openai で PDF をどうするか（Office は手元で抽出するので問題ない）",
    "datetime": "同名で持つ（gem-agent のみ。手元の計算だけ）",
    "agent_info": "同名で持つ（gem-agent のみ。報告に用途ごとのバックエンドを足すかは詳細設計）",
    "mcp__<server>__<tool>": "同名で持つ（MCP サーバのツール。名前の作り方は同じ）",
    "mcp_load": "同名で持つ（登録の条件が違う：gem-agent は mcp.advertise=on-request のときだけ、lagent は常に — §4 の mcp.advertise の判断に従う）",
}
tl = OrderedDict()
for repo in ("gem", "lag"):
    for c in raw(repo, "tools"):
        name = c[0]
        if name.startswith("<mcpToolName"):
            name = "mcp__<server>__<tool>"
        mut = c[1].split("=", 1)[1] or "false"
        mw = "呼び出しごと" if c[2].endswith("yes") else ""
        waits = "（運用者の入力を待つ）" if c[3].endswith("true") else ""
        props, req = c[4], c[5].split("=", 1)[1]
        if name == "mcp__<server>__<tool>":
            props, req = "サーバの inputSchema のまま", "サーバの指定のまま"
        form = f"変更={mut}{'・' + mw if mw else ''}{waits}；引数 {props or '（なし）'}；必須 {req or '（なし）'}"
        tl.setdefault(name, {})[repo] = (form, c[6], (props, req, mut, mw))
for name, v in tl.items():
    g, l = v.get("gem"), v.get("lag")
    r = Row(code(name), md(g[0]) if g else "", g[1] if g else "", md(l[0]) if l else "", l[1] if l else "")
    if g and l and g[2] != l[2]:
        r.shape = "引数か変更の判定が違う"
    r.plan = PLAN_TOOLS.get(name, "")
    default_plan(r)
    s["rows"].append(r)
s["notes"].append("`scope` の型が空なのは enum（`memory.ScopeGlobal`／`ScopeProject` の定数）で型の語が無いため。`変更=` が空欄のツールは false（ゼロ値）。")
s["notes"].append("`shell_exec` は両方とも `MutatesWith` を持ち、変更するかを呼び出しごと（読み取りのレーンか）に決める — RFP の裁定表の項目。"
                  "gem-agent の `web_search`／`web_fetch` は `Mutating: true`（外への送信なので承認を求める）。")

# ---------------------------------------------------------------- 7. hooks
s = section("hooks", "7. フックの契約")
s["method"] = ("extract `json`：`json:\"…\"` タグの構造体（`internal/hooks` の `*Payload`・`verdict`）を go/ast で拾い、"
               "イベント名・source／reason の値・終了コード・既定のタイムアウト・文脈の上限・ツール名の別名は下の正規表現の行（generate.py の HOOKS）。"
               "`internal/hooks/hooks.go` を 2 つのリポで diff し、違いは `Pre` と `interpret`・`parseVerdict` の JSON の扱いだけと確かめた。")
jsonrows = {"gem": raw("gem", "json"), "lag": raw("lag", "json")}


def jfields(repo, typ):
    return [(c[2], c[4]) for c in jsonrows[repo] if c[0] == typ]


HOOKS = []
for ev, typ in (("PreToolUse", "preToolPayload"), ("SessionStart", "sessionStartPayload"),
                ("UserPromptSubmit", "promptPayload"), ("SessionEnd", "sessionEndPayload")):
    HOOKS.append((f"イベント {ev}（入力 JSON：" + ", ".join(t for t, _ in jfields("gem", "internal/hooks." + typ)) + "）",
                  r'HookEventName: "' + ev + '"', r'HookEventName: "' + ev + '"', "",
                  ", ".join(t for t, _ in jfields("gem", "internal/hooks." + typ)) != ", ".join(t for t, _ in jfields("lag", "internal/hooks." + typ))))
HOOKS += [
    ("SessionStart の source：startup | resume | clear（matcher は source に当てる）", r'sessionStartHooks\("startup"\)', r'sessionStartHooks\("startup"\)', "", False),
    ("SessionEnd の reason：clear | exit", r'^func \(r \*Runner\) SessionEnd\(', r'^func \(r \*Runner\) SessionEnd\(', "", False),
    ("出力：`decision: \"block\"` ＋ `reason`", r'v\.Decision == "block"', r'v\.Decision == "block"', "", False),
    ("出力：`hookSpecificOutput.permissionDecision: \"deny\"` ＋ `permissionDecisionReason`", r'PermissionDecision == "deny"', r'PermissionDecision == "deny"', "", False),
    ("出力：`hookSpecificOutput.additionalContext`（SessionStart・UserPromptSubmit で文脈に足す）", r'AdditionalContext\)\), false, ""', r'AdditionalContext\)\), false, ""', "", False),
    ("終了コード 2：止める（stderr が理由）。SessionStart では止められず通知だけ", r'ExitCode\(\) == 2', r'ExitCode\(\) == 2', "", False),
    ("終了コード 0・出力なし：通す", r'^func \(r \*Runner\) Pre\(', r'^func \(r \*Runner\) Pre\(', "", False),
    ("終了コード 0・ただの文字列：文脈のフックでは文脈、PreToolUse では通知して通す", r'return clip\(raw\), false, ""', r'return clip\(raw\), false, ""', "", False),
    ("終了コード 0・判定ではない JSON（契約のキーも値も無い）", r'if v, isJSON := parseVerdict\(out\.stdout\); isJSON', r'v\.stray = !hasVerdictField',
     "形が違う：gem-agent は判定として読み（止めない）黙って通す。lagent は `stray` として通知して通す（値の語彙 approve|block・allow|deny も確かめる）", False),
    ("その他の終了コード・起動失敗：通知して通す（fail open）", r'failed \(%v\) — the call proceeds', r'failed \(%v\) — the call proceeds', "", False),
    ("タイムアウト：既定 10 秒、超えたら通す", r'^const DefaultTimeout', r'^const DefaultTimeout', "", False),
    ("注入する文脈の上限 8000 文字（超えた分は切って印を付ける）", r'^const ContextCap', r'^const ContextCap', "", False),
    ("ツール名の別名：shell_exec→Bash、write_file→Write、edit_file→Edit、read_file→Read（matcher はどちらの名でも当たる）", r'"shell_exec": "Bash"', r'"shell_exec": "Bash"', "", False),
    ("フックは機械の設定だけ（プロジェクトの設定には無い）", r'HooksConfig\s+`toml:"hooks"`', r'HooksConfig\s+`toml:"hooks"`', "", False),
]
for item, gp, lp, shape, fdiff in HOOKS:
    gs, ls = find("gem", gp), find("lag", lp)
    sh = shape.replace("形が違う：", "") if shape else ("入力の項目が違う" if fdiff else "")
    r = Row(md(item), "あり" if gs else "", gs, "あり" if ls else "", ls, shape=sh)
    if sh:
        r.plan = "要判断：裁定表で決める（RFP 既定は gem-agent を正。gem-agent の挙動は ADR-0044 の仕様で、lagent より緩い — 緩むことを表に書く）"
    default_plan(r, both="同名で持つ（Claude Code の形のまま）")
    s["rows"].append(r)

# ---------------------------------------------------------------- 8. records
s = section("records", "8. transcript・使用記録・テレメトリ")
s["method"] = ("extract `records`：`X.Log(kind, data)`・`log(…)`・`logRecord(…)`・`record(…)` の 2 引数の呼び出しを go/ast で拾い、"
               "kind（定数まで解決）と data のキー（map の複合リテラル、同じ関数の中で束ねた map 変数とその `m[\"k\"] =`、構造体なら型名）を出す。"
               "構造体の項目は extract `json`。使用記録の source の値は `internal/session` の `Usage* =` 定数。テレメトリは extract `telemetry`："
               "`emit(\"name\", attribute.X(\"key\", …))` と `attribute.*`／`semconv.*` の呼び出し。`\"ceiling_\" + outcome` は "
               "同じ関数の `record(\"refused\")`・`record(\"lifted\")` から 2 つに開いた。")
recs = OrderedDict()
for repo in ("gem", "lag"):
    for c in raw(repo, "records"):
        kind, keys, _fn, pos = c
        if kind.startswith("<\"ceiling_\""):
            kinds = ["ceiling_refused", "ceiling_lifted"]
        elif kind.startswith("<"):
            continue
        else:
            kinds = [kind]
        for k in kinds:
            e = recs.setdefault(k, {}).setdefault(repo, [set(), pos])
            for x in keys.split(","):
                if x and not x.startswith("<"):
                    e[0].add(x)
                elif x.startswith("<"):
                    e[0].add(x)
# 構造体の data
STRUCT_DATA = {"session": "internal/session.Header", "usage": "internal/session.UsageRecord",
               "compaction": "internal/session.Compaction", "message": "internal/llm.Message",
               "mcp_advertise": "cmd.mcpAdvertiseRecord"}
RETRY_KEYS = "model,source,attempt,max,cause,status,delay_ms"
for k, v in recs.items():
    for repo, e in v.items():
        if k in STRUCT_DATA:
            e[0] = {t.split(",")[0] for t, _ in jfields(repo, STRUCT_DATA[k])}
        if k == "model_retry":
            e[0] = set(RETRY_KEYS.split(","))
        if k == "added_directories":
            e[0] = {x for x in e[0] if not x.startswith("<")}
for k, v in recs.items():
    g, l = v.get("gem"), v.get("lag")
    gk = ",".join(sorted(g[0])) if g else ""
    lk = ",".join(sorted(l[0])) if l else ""
    r = Row(f"記録 kind={code(k)}", (gk or "（キーなし）") if g else "", g[1] if g else "", (lk or "（キーなし）") if l else "", l[1] if l else "")
    if g and l and g[0] != l[0]:
        only_g = sorted(g[0] - l[0]); only_l = sorted(l[0] - g[0])
        r.shape = "項目が違う：" + "／".join(x for x in (
            ("gem-agent だけ " + ",".join(only_g)) if only_g else "", ("lagent だけ " + ",".join(only_l)) if only_l else "") if x)
        r.plan = "同名で持つ（項目は和集合。gem-agent の形を土台に — RFP）"
    if k == "session":
        r.plan = "要判断：見出しに用途ごとのバックエンド（プロファイル名・kind）を足すか。location は kind=vertex のときだけ"
    if k == "usage":
        r.plan = "要判断：model に加えてどのプロファイルか（名前・kind）を足すか。読む側（gem-usage-lens・agent-report）の手直しの量が決まる"
    default_plan(r, both="同名で持つ（gem-agent の形を土台に — RFP）")
    s["rows"].append(r)
# 共通の封筒と項目
for typ, label in (("internal/session.Record", "記録の封筒"), ("internal/llm.Message", "message の項目"),
                   ("internal/llm.ToolCall", "tool_calls[] の項目"), ("internal/llm.Attachment", "attachments[] の項目"),
                   ("internal/llm.SavedFile", "saved[] の項目")):
    gf = {t.split(",")[0]: p for t, p in jfields("gem", typ)}
    lf = {t.split(",")[0]: p for t, p in jfields("lag", typ)}
    for f in list(OrderedDict.fromkeys(list(gf) + list(lf))):
        r = Row(f"{label} {code(f)}", "あり" if f in gf else "", gf.get(f, ""), "あり" if f in lf else "", lf.get(f, ""))
        if f in ("thought_part_sigs", "text_part_sig", "thought_signature"):
            r.plan = "Vertex プロファイルでのみ（Gemini の思考の署名の往復）"
        if f == "uri":
            r.plan = "Vertex プロファイルでのみ（GCS に上げた添付の URI）"
        default_plan(r, both="同名で持つ")
        s["rows"].append(r)
# 使用記録の source の値
for repo in ("gem", "lag"):
    pass
usrc = OrderedDict()
for repo in ("gem", "lag"):
    for rel, lines in sources(repo):
        if rel != "internal/session/session.go":
            continue
        for i, l in enumerate(lines, 1):
            m = re.match(r'\s*Usage\w+\s*=\s*"([a-z_]+)"', l)
            if m:
                usrc.setdefault(m.group(1), {})[repo] = f"{rel}:{i}"
for v, d in usrc.items():
    r = Row(f"使用記録 source={code(v)}", "あり" if "gem" in d else "", d.get("gem", ""), "あり" if "lag" in d else "", d.get("lag", ""))
    if v in ("web_search", "web_fetch"):
        r.plan = "Vertex プロファイルでのみ"
    default_plan(r, both="同名で持つ")
    s["rows"].append(r)
# テレメトリ
for c in raw("gem", "telemetry"):
    if c[0] == "EVENT" and c[1]:
        attrs = c[2]
        if attrs == "<attrs>":
            fn_line = int(c[3].split(":")[1])
            # 同じ関数の attribute.* を集める
            keys = []
            for a in raw("gem", "telemetry"):
                if a[0] == "ATTR" and a[3].startswith("internal/telemetry/telemetry.go:"):
                    ln = int(a[3].split(":")[1])
                    if fn_line - 16 <= ln < fn_line:
                        keys.append(f"{a[1]}:{a[2].split('.')[1]}")
            attrs = ",".join(keys)
        r = Row(f"テレメトリ event={code(c[1])}", md(attrs) or "（属性なし）", c[3], "", "",
                plan="同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP）")
        s["rows"].append(r)
for c in raw("gem", "telemetry"):
    if c[0] == "ATTR" and c[3].startswith("internal/telemetry/telemetry.go:") and int(c[3].split(":")[1]) < 280:
        plan = "nagent に改名（service.name）" if c[1] == "ServiceName" else "同名で持つ"
        if c[1] == "agent":
            plan = "同名で持つ（子のループの印）"
        s["rows"].append(Row(f"テレメトリの共通属性 {code(c[1])}", c[2], c[3], "", "", plan=plan))
ln = find("gem", r'^const logName = "gem-agent"')
s["rows"].append(Row("Cloud Logging の logName `gem-agent`", "あり", ln, "", "", plan="nagent に改名（Logs Explorer の問い合わせが変わる）"))
s["notes"].append("transcript の形式番号 `SchemaVersion = 2` は両方同じ（gem-agent " + find("gem", r"^const SchemaVersion") +
                  "、lagent " + find("lag", r"^const SchemaVersion") + "）。")

# ---------------------------------------------------------------- 9. files
s = section("files", "9. 読み書きするファイルとディレクトリ")
s["method"] = ("extract `paths`：`filepath.Join(…)` のうち文字列の部分を含むもの（定数まで解決）と、ファイル名らしい文字列リテラルを拾い"
               "（raw/*.paths.tsv）、`statedir.Root()`・`config.DefaultPath()` の利用箇所と `OpenFile|WriteFile|Create|MkdirAll` の呼び出しを "
               "grep で突き合わせて行にした。`<A>` は gem-agent か lagent、`<esc>` は `statedir.EscapeProject(プロジェクトのパス)`。")
FILES = [
    # (場所, 説明, gem 正規表現, lag 正規表現, 案)
    ("~/.config/<A>/config.toml", "機械の設定", r'home, "\.config", "{A}", "config\.toml"', r'home, "\.config", "{A}", "config\.toml"', "import で写す（~/.config/nagent/config.toml へ。表の形を変える — §4）"),
    ("~/.config/<A>/policy.toml", "承認方針・プロジェクトの信頼・固定（pins）・コマンドの判定・MCP の除外（ランタイムが書く）", r'^func PolicyPath\(', r'^func PolicyPath\(', "import で写す（RFP：信頼の固定・承認方針）"),
    ("~/.config/<A>/mcp.json", "機械の MCP サーバの一覧（Claude Code の形）", r'"\.config", "{A}", "mcp\.json"', r'"\.config", "{A}", "mcp\.json"', "import で写す（設定として）"),
    ("~/.config/<A>/risk-rules.md", "リスクの規則の基層（運用者が手で書く。ランタイムは読むだけ）", r'"risk-rules\.md"', r'"risk-rules\.md"', "import で写す（RFP：リスクの規則）"),
    ("~/.config/<A>/AGENTS.md・AGENT.md・CLAUDE.md・GEMINI.md", "機械の指示（全プロジェクトに効く）", r'add\(filepath\.Join\(globalDir, name\)', r'add\(filepath\.Join\(globalDir, name\)', "要判断：RFP の import の対象（設定・メモリ・信頼の固定・承認方針・リスクの規則）に明記が無い。設定として写すか"),
    ("~/.config/<A>/skills/<name>/SKILL.md", "機械のスキル", r'"\.config", "{A}", "skills"', r'"\.config", "{A}", "skills"', "要判断：同上（写すならディレクトリごと複写。リンクにしない — ADR-0076）"),
    ("~/.local/state/<A>/", "状態の根（<A>_STATE_DIR で変えられる）", r'home, "\.local", "state", "{A}"', r'home, "\.local", "state", "{A}"', "nagent の場所へ（~/.local/state/nagent）"),
    ("<state>/memory/global/<name>.md", "機械全体のメモリ", r'baseDir, "global"', r'baseDir, "global"', "import で写す（RFP：メモリ）"),
    ("<state>/memory/projects/<esc>/<name>.md", "プロジェクトのメモリ", r'baseDir, "projects", statedir\.EscapeProject', r'baseDir, "projects", statedir\.EscapeProject', "import で写す（同上）"),
    ("<state>/sessions/projects/<esc>/<id>.jsonl", "transcript（使用記録もここ）", r'root, "sessions"', r'root, "sessions"', "旧い場所に残す（import しない。nagent では再開しない — RFP）"),
    ("<state>/<esc>/.project", "プロジェクトのディレクトリの印（どのパスのものか）", r'^const Marker = "\.project"', r'^const Marker = "\.project"', "nagent の場所で新しく作る"),
    ("<state>/<esc>/work/<session-id>/（と scratch/）", "セッションの作業ディレクトリ（workdirs が一覧・削除）", r'"work", sessionID', r'"work", sessionID', "写さない（セッションのもの）。`workdirs` は nagent の場所だけを見る"),
    ("<state>/<esc>/approved-cache/<session-id>/", "承認したレーンのツールチェーンのキャッシュ", r'approvedCacheDirName = "approved-cache"', r'approvedCacheDirName = "approved-cache"', "写さない"),
    ("<state>/<esc>/persistent.json", "前のセッションの永続ファイルの写し（変化の検出）", r'"persistent\.json"', r'"persistent\.json"', "要判断：信頼の固定そのもの（pins）は policy.toml にある。これを写さないと初回に「変化あり」が出るか確かめて決める"),
    ("<state>/<esc>/added-persistent.json", "--add-dir 側の永続ファイルの写し", r'"added-persistent\.json"', r'"added-persistent\.json"', "要判断：persistent.json と同じ"),
    ("<state>/risk-rules/projects/<esc>/rules.md", "プロジェクトのリスクの規則（/riskbook learn が書く）", r'root, "risk-rules", "projects"', None, "import で写す（RFP：リスクの規則）"),
    ("プロジェクト/.gem-agent.toml・.lagent.toml", "プロジェクトの設定（信頼したときだけ読む）", r'^const ProjectFileName = "\.{A}\.toml"', r'^const ProjectFileName = "\.{A}\.toml"', "要判断：nagent は `.nagent.toml` を読む（RFP）。旧い名前を読まないとプロジェクトの承認の上書きが黙って消える。import はプロジェクトに書かないので、気づかせる手段を決める"),
    ("プロジェクト（と home までの祖先）/AGENTS.md・AGENT.md・CLAUDE.md・GEMINI.md", "プロジェクトの指示", r'^var Names = \[\]string\{"AGENTS\.md"', r'^var Names = \[\]string\{"AGENTS\.md"', "同名で持つ（Claude Code の形のまま — RFP）"),
    ("プロジェクト/.mcp.json", "プロジェクトの MCP サーバ", r'projectDir, "\.mcp\.json"', r'projectDir, "\.mcp\.json"', "同名で持つ（同上）"),
    ("プロジェクト/.claude/skills/<name>/SKILL.md", "プロジェクトのスキル", r'projectDir, "\.claude", "skills"', r'projectDir, "\.claude", "skills"', "同名で持つ（同上）"),
    ("プロジェクト/.gitignore など", "無視の規則（list_tree・search_files の [ignored]）", r'syscall\.O_NONBLOCK', r'syscall\.O_NONBLOCK', "同名で持つ"),
    ("プロジェクト・/private/tmp・~ の `.<A>-lane-probe-*`", "起動時のレーンの実測で作って消す一時ファイル", r'"\.{A}-lane-probe-\*"', r'"\.{A}-lane-probe-\*"', "nagent に改名（`.nagent-lane-probe-*`）"),
    ("$TMPDIR/<A>-clipboard-*.png", "貼り付けた画像の一時ファイル", r'"{A}-clipboard-\*\.png"', r'"{A}-clipboard-\*\.png"', "nagent に改名"),
    ("[telemetry].headers_file が指すファイル（0600 の JSON）", "OTLP の認証ヘッダ", r'HeadersFile string `toml:"headers_file"`', None, "同名で持つ"),
    ("<LAGENT_LLM_TRACE>/<stamp>-request.json・-response.sse", "LLM の要求と応答の記録", None, r'stamp\+"-request\.json"', "要判断：§5 の LAGENT_LLM_TRACE と同じ"),
    ("~/.local/state/nagent/telemetry/*.jsonl", "（RFP で新設のローカルのログ。どちらにも無い）", None, None, ""),
]
for loc, desc, gp, lp, plan in FILES:
    if gp is None and lp is None:
        continue
    gs = find("gem", gp) if gp else ""
    ls = find("lag", lp) if lp else ""
    r = Row(f"{code(loc)} — {md(desc)}", "あり" if gs else "", gs, "あり" if ls else "", ls, plan=plan)
    default_plan(r)
    s["rows"].append(r)
s["notes"].append("RFP で新設の `~/.local/state/nagent/telemetry/`（0600 の JSONL、日ごと）はどちらにも無いので行に数えない。")
s["notes"].append("GCS（gcp.bucket）に上げる添付は機械の外の書き込み。gem-agent だけ（`internal/mediastore`）。")

NOTICES = [
    "RFP §2 の「サブコマンド（clean・sessions・trust・workdirs・version）」のうち `version` は lagent にしか無い。gem-agent では `gem-agent version` が "
    "サブコマンドにならず、最初のメッセージ「version」としてモデルに送られる（`--version` フラグは両方にある）。",
    "RFP の「スラッシュコマンド（20 個）」は片方の数。和集合は 22 個（`/quit`・`/exit` を 1 つと数えて）で、さらに `/mcp reload`・`/mcp load`・"
    "`/skills reload`・`/readonly auto`・`/riskbook show|reload|clear|learn` の下位の形がある。",
    "lagent には datetime・read_document・summarize_file・web_search・web_fetch・agentic_file_search・find_tools・agent_info が無い。"
    "逆に lagent にだけあるツールは無い。lagent にだけある運用者の面は `/remember`・`/forget`・`version`・`approval.model_tier`・`LAGENT_LLM_TRACE` と "
    "[llm] の表（バックエンドの指定）。",
    "lagent にはテレメトリ（OTLP・Cloud Logging）が全く無い。nagent でテレメトリを既定で有効にするローカルのログ（RFP）は、lagent の利用者には新しい書き込みになる。",
    "同じ名前の `mcp.advertise` で語彙も既定も違う（all|on-request／deferred|all）。lagent の設定をそのまま読むと `deferred` が検証で拒まれる。",
    "フックの PreToolUse で、判定ではない JSON を lagent は通知し gem-agent は黙って通す。RFP の裁定表の項目と一致した（gem-agent は ADR-0044 の仕様）。",
    "`hooks.user_prompt_submit[].matcher` と `hooks.session_end[].matcher` は構造体にあるが、両方とも検証で拒む（書くと起動しない）。キーの一覧だけを見ると在るように見える。",
    "環境変数で子へ渡す 3 つ（*_WORK_DIR・*_SESSION_ID・*_PROJECT_DIR）は、フックやスクリプトが読む契約。NAGENT_ への改名は運用者のスクリプトの書き換えを要する。",
]

# ---------------------------------------------------------------- 出力
out = []
w = out.append
w("# nagent 機能の対応表（gem-agent ⇄ lagent）")
w("")
w(f"対象：gem-agent `{commit('gem')}`・lagent `{commit('lag')}`。運用者から見える面を、README ではなくコードから機械的に一覧にした"
  "（nagent RFP §4 Phase 1「機能の対応表」）。")
w("")
w("- 区分：**両方**＝同じ名前・同じ形。**gem-agent のみ**／**lagent のみ**。**形が違う**＝目的は同じで名前か形が違う（理由を書いた）。")
w("  環境変数とファイルの名前の中の `GEMAGENT_`／`LAGENT_`・`gem-agent`／`lagent` の違いは、製品名の違いなので「両方」と数えた。")
w("- 「nagent での扱い（案）」は提案。RFP に無い機能は足していない。決めきれないものは **要判断** とし、理由を 1 行書いた（末尾に一覧）。")
w("- 出典の `file:line` は各リポの根からの相対パス。")
w("")
w("## 件数")
w("")
w("| 分類 | 行数 | 両方 | gem-agent のみ | lagent のみ | 形が違う | 要判断 |")
w("|---|---:|---:|---:|---:|---:|---:|")
tot = Counter()
for key, sec in SECTIONS.items():
    c = Counter(r.kubun for r in sec["rows"])
    j = sum(1 for r in sec["rows"] if r.judge)
    n = len(sec["rows"])
    tot.update(c); tot["行"] += n; tot["要判断"] += j
    w(f"| {sec['title']} | {n} | {c['両方']} | {c['gem-agent のみ']} | {c['lagent のみ']} | {c['形が違う']} | {j} |")
w(f"| **計** | **{tot['行']}** | **{tot['両方']}** | **{tot['gem-agent のみ']}** | **{tot['lagent のみ']}** | **{tot['形が違う']}** | **{tot['要判断']}** |")
w("")
w(f"テスト専用の環境変数（§5 の別表、件数に数えない）：{len(TESTENV)} 群。")
w("")
w("## 抽出の方法（作り直し方）")
w("")
w("```")
w("bash run.sh /path/to/gem-agent /path/to/lagent   # raw/*.tsv を作り、この表を書き直す")
w("```")
w("")
w("- `extract/main.go`：標準ライブラリの go/parser・go/ast だけで書いた抽出器。`go run . <repo> <mode>`。`_test.go`・`tools/`・`bench/`・"
  "`testdata/`・`docs/`・`scripts/`・`dist/` は読まない（運用者の面ではない）。定数は同じリポの中で名前まで解決する。")
w("- `generate.py`：raw/*.tsv を突き合わせ、区分（両方／片方）を機械で決める。スラッシュコマンド・フック・ファイルの行は、"
  "分岐や定義の行を正規表現で探して出典を付けた（正規表現は generate.py の SLASH・HOOKS・FILES）。人が書いたのは「形が違う」の理由と案の列だけ。")
for key, sec in SECTIONS.items():
    w(f"- **{sec['title']}**：{sec['method']}")
w("")
for key, sec in SECTIONS.items():
    w(f"## {sec['title']}")
    w("")
    w("| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |")
    w("|---|---|---|---|---|---|---|")
    for r in sec["rows"]:
        kb = r.kubun + (f"：{md(r.shape)}" if r.kubun == "形が違う" else "")
        plan = ("**要判断**" + md(r.plan[3:])) if r.judge else md(r.plan)
        plan += AFTER.get((key, r.item), "")
        w(f"| {r.item} | {r.gem or '—'} | {r.gsrc} | {r.lag or '—'} | {r.lsrc} | {kb} | {plan} |")
    w("")
    for n in sec["notes"]:
        w(f"- {n}")
    if key == "env":
        w("")
        w("**テスト専用（運用者の面ではない。件数に数えない）**")
        w("")
        w("| 名前 | リポ | 出典 |")
        w("|---|---|---|")
        for n, rp, src in TESTENV:
            w(f"| {md(n)} | {rp} | {src} |")
    w("")
w("## 要判断の一覧")
w("")
i = 0
for key, sec in SECTIONS.items():
    for r in sec["rows"]:
        if r.judge:
            i += 1
            w(f"{i}. [{sec['title']}] {r.item} — {md(r.plan[4:])}")
w("")
w("## 気づいたこと")
w("")
for n in NOTICES:
    w(f"- {n}")
print("\n".join(out))
