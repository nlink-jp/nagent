#!/usr/bin/env python3
"""対応表（coverage-table.ja.md）の各行を、nagent のコードで確かめる形に直す（詳細設計 §7.3、開発計画の段 10）。

    python3 -I expect.py > ../../../internal/archtest/coverage/testdata/coverage.tsv

出力は 1 行 1 項目の TSV：番号・節・項目・確かめ方・決めた所。確かめ方は「;」で区切った条件の並びで、
すべてが成り立てば行は「nagent での扱い」のとおり。条件の形（internal/archtest/coverage が読む）：

  flag:<cobra の変数> <--名前>      extract flags に当たる
  cmd:<Use の最初の語>              extract commands の CMD 行に当たる
  toml:<根の型>|<キーの道筋>         extract toml に当たる（根：Config・modelDoc・ProjectConfig・PolicyFile。
                                    modelDoc はモデル設定ファイル — 詳細設計 §23.2）
  env:<名前>                        extract env か envlit に当たる
  tool:<名前>                       extract tools に当たる
  record:<kind>|<項目,…>            extract records の kind に当たり、項目をすべて持つ
  json:<型>|<項目>                  extract json の型にその項目がある
  tel:<event>                       extract telemetry の EVENT に当たる
  re:<正規表現>                     _test.go 以外の Go のソースのどこかに当たる
  先頭の「!」                       当たらないこと

表の「nagent での扱い（案）」のうち、要判断と名前・形が変わるものは、詳細設計で決めた形をここに書く
（OVERRIDE。決めた所の列に設計の節を書く）。それ以外は、製品名を nagent に替えた同じ名前で持つこと。
"""
import ast
import os
import re
import sys

here = os.path.dirname(os.path.abspath(__file__))
TABLE = os.path.join(here, "..", "..", "..", "docs", "ja", "work", "appendix", "coverage-table.ja.md")
GEN = os.path.join(here, "generate.py")


def gen_list(name):
    """generate.py の SLASH・FILES の一覧を、実行せずに読む。"""
    tree = ast.parse(open(GEN, encoding="utf-8").read())
    for node in tree.body:
        if isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id == name for t in node.targets):
            return ast.literal_eval(node.value)
    raise SystemExit(f"generate.py has no {name}")


def rows():
    sec = None
    out = []
    for line in open(TABLE, encoding="utf-8"):
        line = line.rstrip("\n")
        m = re.match(r"^## (\d)\. ", line)
        if m:
            sec = m.group(1)
            continue
        if line.startswith("## "):
            sec = None
        if sec and line.startswith("| ") and not line.startswith("| 項目") and not line.startswith("|---"):
            cells = [c.strip() for c in re.split(r"(?<!\\)\|", line.strip().strip("|"))]
            if len(cells) == 7:
                out.append((sec, cells))
    return out


def unmd(s):
    return s.replace("`", "").replace("\\|", "|")


def nagent(name):
    return re.sub(r"^(GEMAGENT|LAGENT)_", "NAGENT_", name)


REMOVED = "詳細設計 §23.5（読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する）"


def removed_env(name, key):
    """やめた変数の行：断るための一覧に名前があり、値を書く鍵がモデル設定ファイルにある。"""
    return f're:\\{{"{name}", "\\[;toml:modelDoc|{key}'


# Google の 2 つの変数：設定としては読まない。名前が出てくるのは、nagent migrate が「設定されている」ことだけを
# 知らせる一覧で、値は読まない（その一覧のほかに名前が無いことは、internal/archtest が守る）。
def google_env(name, key):
    return (r're:^var googleEnv = \[\]string\{"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION"\}$'
            + f';!re:Getenv\\("{name}"\\);toml:modelDoc|{key}')


GOOGLE_ENV_BASIS = "詳細設計 §23.5（読まない。モデル設定ファイルに書く）・§23.10（nagent migrate が、設定されていることだけを知らせる）"


CMDVAR = {"（ルート）": "rootCmd", "sessions": "sessionsCmd", "trust": "trustCmd", "workdirs clean": "workdirsCleanCmd"}

# 決めた形（詳細設計の節）。キーは「節|項目」（項目は表のとおり、` を外した形）。
OVERRIDE = {
    # 1. CLI フラグ
    "1|（ルート） --help / -h（cobra 自動）": ("re:^var rootCmd = &cobra\\.Command", "cobra の既定"),
    "1|（ルート） --version / -v（cobra 自動）": ("re:rootCmd\\.Version = ", "cobra の既定"),
    "1|（ルート） --model": ("flag:rootCmd --model;re:^func modelFlagRemoved\\(;!re:ov\\.Model\\b", "詳細設計 §23.5（定義は残し、付けた起動を断って案内する）"),
    "1|（ルート） --thinking": ("flag:rootCmd --thinking;re:mf\\.Model\\.Main\\.Thinking = ov\\.Thinking", "詳細設計 §2.3・§23.3（main の thinking。用途を決める前に当てる）"),
    # 2. サブコマンド
    "2|（ルート） [first message]": ("cmd:nagent", "同名で持つ"),
    "2|workdirs clean": ("cmd:clean", "同名で持つ"),
    "2|version": ("!cmd:version", "詳細設計 §5.2（version サブコマンドは持たない。--version が答える）"),
    "2|help": ("re:^var rootCmd = &cobra\\.Command", "cobra の既定"),
    "2|completion": ("re:^var rootCmd = &cobra\\.Command;!re:CompletionOptions", "詳細設計 §5.5（cobra の既定のまま）"),
    # 4. 設定キー
    "4|config.toml：gcp.project": ("toml:modelDoc|backend.<name>.project;!toml:Config|backend.<name>.project;!toml:Config|gcp.project", "詳細設計 §2.1・§23.2（モデル設定ファイル）"),
    "4|config.toml：gcp.location": ("toml:modelDoc|backend.<name>.location;!toml:Config|gcp.location", "詳細設計 §2.1・§23.2（モデル設定ファイル）"),
    "4|config.toml：gcp.bucket": ("toml:modelDoc|backend.<name>.bucket;!toml:Config|gcp.bucket", "詳細設計 §2.1・§5.5・§23.2（モデル設定ファイル）"),
    "4|config.toml：model.name": ("toml:modelDoc|model.main.name;toml:modelDoc|model.risk.name;toml:Config|model.set;!toml:Config|model.main.name;!toml:Config|llm.model", "詳細設計 §2.1・§23.2（モデル設定ファイル。config.toml は [model] set で名指す）"),
    "4|config.toml：model.context_window": ("toml:modelDoc|model.main.context_window", "詳細設計 §2.2・§23.2（モデル設定ファイル）"),
    "4|config.toml：model.summary": ("toml:modelDoc|model.summary.name", "詳細設計 §2.1・§2.2・§23.2（モデル設定ファイル）"),
    "4|config.toml：model.safety": ("toml:modelDoc|backend.<name>.safety", "詳細設計 §2.1（kind=vertex の項目）・§23.2（モデル設定ファイル）"),
    "4|config.toml：model.thinking": ("toml:modelDoc|model.main.thinking", "詳細設計 §2.3・§23.2（モデル設定ファイル）"),
    "4|config.toml：model.risk": ("toml:modelDoc|model.risk.name", "詳細設計 §2.2・§23.2（モデル設定ファイル）"),
    "4|config.toml：model.risk_thinking": ("toml:modelDoc|model.risk.thinking;!toml:modelDoc|model.risk_thinking;!toml:Config|model.risk_thinking", "詳細設計 §2.2・§2.3・§23.2（モデル設定ファイル）"),
    "4|config.toml：model.librarian": ("toml:modelDoc|model.librarian.name", "詳細設計 §2.2・§23.2（モデル設定ファイル）"),
    "4|config.toml：model.librarian_thinking": ("toml:modelDoc|model.librarian.thinking", "詳細設計 §2.2・§2.3・§23.2（モデル設定ファイル）"),
    "4|config.toml：mcp.advertise": ("toml:Config|mcp.advertise;re:Advertise: +\"all\";re:m\\[\"advertise\"\\] = \"on-request\"", "詳細設計 §4.2・§5.5（gem-agent の語彙と既定。import で写す）"),
    "4|config.toml：telemetry.enabled": ("!toml:Config|telemetry.enabled;toml:Config|telemetry.local.enabled;toml:Config|telemetry.otlp.enabled;toml:Config|telemetry.cloud_logging.enabled", "詳細設計 §6.1"),
    "4|config.toml：telemetry.backend": ("!toml:Config|telemetry.backend;toml:Config|telemetry.otlp.protocol;re:func \\(c \\*conversion\\) telemetry\\(\\)", "詳細設計 §6.1・§4.2"),
    "4|config.toml：telemetry.endpoint": ("toml:Config|telemetry.otlp.endpoint", "詳細設計 §6.1"),
    "4|config.toml：telemetry.insecure": ("toml:Config|telemetry.otlp.insecure", "詳細設計 §6.1"),
    "4|config.toml：telemetry.headers_file": ("toml:Config|telemetry.otlp.headers_file", "詳細設計 §6.1"),
    "4|config.toml：llm.provider": ("toml:modelDoc|backend.<name>.provider;!toml:Config|llm.provider", "詳細設計 §2.1（kind=openai の項目）・§23.2（モデル設定ファイル）"),
    "4|config.toml：llm.base_url": ("toml:modelDoc|backend.<name>.base_url", "詳細設計 §2.1・§23.2（モデル設定ファイル）"),
    "4|config.toml：llm.api_key": ("toml:modelDoc|backend.<name>.api_key", "詳細設計 §2.1・§23.2（モデル設定ファイル）"),
    "4|config.toml：approval.model_tier": ("!toml:Config|approval.model_tier;re:model_tier = %s not carried", "詳細設計 §4.2・§5.5（キーを持たない）"),
    # 5. 環境変数
    "5|状態のディレクトリ": ("env:NAGENT_STATE_DIR", "詳細設計 §2.4"),
    "5|プロジェクト（Google 標準）": (google_env("GOOGLE_CLOUD_PROJECT", "backend.<name>.project"), GOOGLE_ENV_BASIS),
    "5|ロケーション（Google 標準）": (google_env("GOOGLE_CLOUD_LOCATION", "backend.<name>.location"), GOOGLE_ENV_BASIS),
    # やめた 8 つ（詳細設計 §23.5）：名前は、断るための一覧（config.removedEnv）に残り、値はモデル設定ファイルの鍵に書く。
    "5|プロジェクト（Vertex）": (removed_env("NAGENT_PROJECT", "backend.<name>.project"), REMOVED),
    "5|ロケーション（Vertex）": (removed_env("NAGENT_LOCATION", "backend.<name>.location"), REMOVED),
    "5|モデル名": (removed_env("NAGENT_MODEL", "model.main.name"), REMOVED),
    "5|OpenAI 互換の provider": (removed_env("NAGENT_PROVIDER", "backend.<name>.provider"), REMOVED),
    "5|OpenAI 互換の base_url": (removed_env("NAGENT_BASE_URL", "backend.<name>.base_url"), REMOVED),
    "5|OpenAI 互換の api_key": (removed_env("NAGENT_API_KEY", "backend.<name>.api_key_file"), REMOVED),
    "5|reasoning_effort": (removed_env("NAGENT_REASONING_EFFORT", "model.main.thinking"), REMOVED),
    "5|LLM の要求・応答の記録先": (removed_env("NAGENT_LLM_TRACE", "backend.<name>.trace"), REMOVED),
    "5|GCS の課金先（一時的に設定して戻す）": ("env:GOOGLE_CLOUD_QUOTA_PROJECT", "詳細設計 §2.1（kind=vertex の bucket）"),
    "5|OTLP の認証ヘッダ（SDK が読む）": ("re:OTEL_EXPORTER_OTLP_HEADERS", "同名で持つ（SDK が読む）"),
    "5|.mcp.json／mcp.json の ${VAR} 展開（運用者の任意の変数）": ("re:os\\.Expand\\(|os\\.ExpandEnv\\(|LookupEnv\\(name\\)", "同名で持つ"),
    # 6. ツール
    "6|read_document": ("tool:read_document;re:ImagesOnly", "詳細設計 §5.5（kind=openai は PDF を理由を付けて断る）"),
    # 8. 記録
    "8|記録 kind=session": ("json:internal/session.Header|uses;json:internal/session.Header|location;json:internal/session.UseRef|backend_kind", "詳細設計 §6.3"),
    "8|記録 kind=usage": ("json:internal/session.UsageRecord|purpose;json:internal/session.UsageRecord|backend;json:internal/session.UsageRecord|backend_kind", "詳細設計 §6.3"),
    # 構造体や関数の返す map で書く記録：抽出器が kind の行で項目まで辿れないので、型と関数で見る。
    "8|記録 kind=mcp_advertise": ("record:mcp_advertise|;json:cmd.mcpAdvertiseRecord|servers;json:cmd.mcpAdvertiseRecord|tools", "同名で持つ"),
    "8|記録 kind=model_retry": ("record:model_retry|;re:^func retryRecord\\(ev llm\\.RetryEvent\\);" + ";".join(f're:"{k}":' for k in ["attempt", "cause", "delay_ms", "max", "model", "source", "status"]), "同名で持つ"),
    "8|記録 kind=window_full": ("!re:\"window_full\"", "詳細設計 §5.5（J-tools-1：1 往復の割り当ては入れない。window_full はその記録）"),
    "8|記録 kind=compaction": ("record:compaction|;json:internal/session.Compaction|before;json:internal/session.Compaction|message;json:internal/session.Compaction|replaced", "項目は和集合（裁定表 B-session-04：両方の判定を重ねる）"),
    "6|mcp__<server>__<tool>": ("re:^func mcpToolName\\(", "同名で持つ"),
    "8|テレメトリの共通属性 ServiceName": ("re:semconv\\.ServiceName\\(\"nagent\"\\)", "nagent に改名"),
    "8|テレメトリの共通属性 ServiceVersion": ("re:semconv\\.ServiceVersion\\(", "同名で持つ"),
    "8|テレメトリの共通属性 session.id": ("re:attribute\\.String\\(\"session\\.id\"", "同名で持つ"),
    "8|テレメトリの共通属性 project.dir": ("re:attribute\\.String\\(\"project\\.dir\"", "同名で持つ"),
    "8|テレメトリの共通属性 agent": ("re:attribute\\.String\\(\"agent\"", "同名で持つ"),
    "8|Cloud Logging の logName gem-agent": ("re:\\.Logger\\(\"nagent\"", "nagent に改名"),
}

# 7. フックの契約：generate.py の HOOKS の正規表現（gem-agent の側。nagent は gem-agent を正とする）。
HOOK_EVENTS = ["PreToolUse", "SessionStart", "UserPromptSubmit", "SessionEnd"]
HOOK_REST = [
    r'sessionStartHooks\("startup"\)', r'^func \(r \*Runner\) SessionEnd\(', r'v\.Decision == "block"',
    r'PermissionDecision == "deny"', r'AdditionalContext\)\), false, ""', r'ExitCode\(\) == 2',
    r'^func \(r \*Runner\) Pre\(', r'return clip\(raw\), false, ""',
    r'if v, isJSON := parseVerdict\(out\.stdout\); isJSON', r'failed \(%v\) — the call proceeds',
    r'^const DefaultTimeout', r'^const ContextCap', r'"shell_exec": "Bash"', r'HooksConfig\s+`toml:"hooks"`',
]

# 9. ファイル：generate.py の FILES の正規表現。{A} は nagent。import で写すものは、写す側の印も見る。
FILE_IMPORT = {
    "~/.config/<A>/config.toml": r'func \(p \*Plan\) planConfig\(',
    "~/.config/<A>/policy.toml": r'func \(p \*Plan\) planPolicy\(',
    "~/.config/<A>/mcp.json": r'p\.planFile\("mcp\.json"',
    "~/.config/<A>/risk-rules.md": r'p\.planFile\("risk-rules\.md',
    "~/.config/<A>/AGENTS.md・AGENT.md・CLAUDE.md・GEMINI.md": r'for _, name := range instructions\.Names',
    "~/.config/<A>/skills/<name>/SKILL.md": r'func \(p \*Plan\) planSkills\(',
    "<state>/memory/global/<name>.md": r'func \(p \*Plan\) planMemory\(',
    "<state>/memory/projects/<esc>/<name>.md": r'func \(p \*Plan\) planMemory\(',
    "<state>/<esc>/persistent.json": r'var snapshotFiles = \[\]string\{"persistent\.json"',
    "<state>/<esc>/added-persistent.json": r'"added-persistent\.json"\}',
    "<state>/risk-rules/projects/<esc>/rules.md": r'p\.planProjectFiles\("risk rules',
    "プロジェクト/.gem-agent.toml・.lagent.toml": r'^func ProjectNotice\(',
}
FILE_BASIS = {
    "~/.config/<A>/AGENTS.md・AGENT.md・CLAUDE.md・GEMINI.md": "詳細設計 §4.1",
    "~/.config/<A>/skills/<name>/SKILL.md": "詳細設計 §4.1",
    "<state>/<esc>/persistent.json": "詳細設計 §4.1",
    "<state>/<esc>/added-persistent.json": "詳細設計 §4.1",
    "プロジェクト/.gem-agent.toml・.lagent.toml": "詳細設計 §4.4",
    "<LAGENT_LLM_TRACE>/<stamp>-request.json・-response.sse": "詳細設計 §2.1（kind=openai の trace）",
}


def keys(cell):
    return [k for k in cell.split(",") if k and k not in ("あり", "—")]


def check(sec, item, cells):
    raw = unmd(item)
    key = f"{sec}|{raw}"
    if key in OVERRIDE:
        return OVERRIDE[key]
    plan = cells[6]
    basis = "同名で持つ"
    if "Vertex プロファイルでのみ" in plan:
        basis = "kind=vertex の性質（詳細設計 §5.3）"
    if sec == "1":
        m = re.match(r"^(.+?) (--[\w-]+)$", raw)
        return f"flag:{CMDVAR[m.group(1)]} {m.group(2)}", basis
    if sec == "2":
        return f"cmd:{raw.split()[0]}", basis
    if sec == "4":
        where, k = raw.split("：", 1)
        root = {"config.toml": "Config", "policy.toml": "PolicyFile"}.get(where, "ProjectConfig")
        c = f"toml:{root}|{k}"
        if root == "PolicyFile":
            c += r";re:func \(p \*Plan\) planPolicy\("
            basis = "詳細設計 §4.1（import で写す）"
        return c, basis
    if sec == "5":
        names = [unmd(x) for x in (cells[1], cells[3]) if x not in ("—", "")]
        name = nagent(names[0])
        if "_" not in name:
            return f're:"{name}"', basis
        if "要判断" in plan:
            basis = "詳細設計 §2.4"
        return f"env:{name}", basis
    if sec == "6":
        return f"tool:{raw}", basis
    if sec == "8":
        m = re.match(r"^記録 kind=(\S+)$", raw)
        if m:
            kind = m.group(1)
            ks = sorted(set(keys(cells[1])) | set(keys(cells[3])))
            if "和集合" in plan:
                basis = "項目は和集合（RFP）"
            return f"record:{kind}|{','.join(ks)}", basis
        m = re.match(r"^記録の封筒 (\S+)$", raw)
        if m:
            return f"json:internal/session.Record|{m.group(1)}", basis
        m = re.match(r"^(message|tool_calls\[\]|attachments\[\]|saved\[\]) の項目 (\S+)$", raw)
        if m:
            typ = {"message": "Message", "tool_calls[]": "ToolCall", "attachments[]": "Attachment", "saved[]": "SavedFile"}[m.group(1)]
            return f"json:internal/llm.{typ}|{m.group(2)}", basis
        m = re.match(r"^使用記録 source=(\S+)$", raw)
        if m:
            return f're:Usage\\w+ += "{m.group(1)}"', basis
        m = re.match(r"^テレメトリ event=(\S+)$", raw)
        if m:
            return f"tel:{m.group(1)}", "3 つの送り先で同じ形（詳細設計 §6.1）"
    raise SystemExit(f"no check for {key}")


def main():
    slash = gen_list("SLASH")
    files = [f for f in gen_list("FILES") if not (f[2] is None and f[3] is None)]
    out = []
    by_sec = {}
    for sec, cells in rows():
        by_sec.setdefault(sec, []).append(cells)
    n = 0
    for sec in sorted(by_sec):
        for i, cells in enumerate(by_sec[sec]):
            item = unmd(cells[0])
            if sec == "5" and cells[5].startswith("_test") or cells[2].endswith("_test.go") and sec == "5":
                continue
            if sec == "3":
                s_item, gp, lp, _ = slash[i]
                if unmd(s_item) != item:
                    raise SystemExit(f"slash order: {s_item} vs {item}")
                c, basis = ("re:" + (gp or lp).replace(";", r"\x3b")), "同名で持つ"
                if s_item.startswith("/thinking"):
                    basis = "詳細設計 §2.3"
            elif sec == "7":
                c = "re:" + (f'HookEventName: "{HOOK_EVENTS[i]}"' if i < 4 else HOOK_REST[i - 4]).replace(";", r"\x3b")
                basis = "gem-agent を正とする（詳細設計 §5.2・§5.5）" if "要判断" in cells[6] else "同名で持つ（Claude Code の形のまま）"
            elif sec == "9":
                loc, _, gp, lp, plan = files[i]
                if not re.sub(r"[`'\s]", "", item).startswith(re.sub(r"[`'\s]", "", loc)):
                    raise SystemExit(f"files order: {loc} vs {item}")
                if gp is None:
                    c = r're:stamp\+"-request\.json"'
                else:
                    c = "re:" + gp.replace("{A}", "nagent").replace(";", r"\x3b")
                if loc in FILE_IMPORT:
                    c += ";re:" + FILE_IMPORT[loc]
                basis = FILE_BASIS.get(loc, "import で写す（詳細設計 §4.1）" if loc in FILE_IMPORT else "同名で持つ")
            else:
                c, basis = check(sec, cells[0], cells)
            n += 1
            out.append(f"{n}\t{sec}\t{item}\t{c}\t{basis}")
    sys.stdout.write("# 対応表の各行と、nagent で確かめる形（tools/work/coverage/expect.py が作る。手で直さない）\n")
    sys.stdout.write("\n".join(out) + "\n")
    print(f"{n} rows", file=sys.stderr)


main()
