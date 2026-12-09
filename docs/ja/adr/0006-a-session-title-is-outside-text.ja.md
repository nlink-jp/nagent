# ADR-0006: セッションの題は外から来た文として扱い、ウィンドウの題は空の題に続く復元で戻す

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-12-10 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | RFP 追補 H（セッションに題を付け、端末のウィンドウの題にも出す）の設計（詳細設計 §26） |

## Context

RFP 追補 H は、対話のセッションに題を持たせ、TUI のフッターに出し、設定で有効にすれば端末のウィンドウの題にも出す。題は運用者が付ける（`/title`・`--title`）か、題が無ければモデルが付ける。

- モデルが付けた題は、ほかの答えと同じく、会話の中のツールの結果に引きずられうる文である。記録のファイルは手で書き換えられうる。だから題の文は、どの道で来ても外から来た文として扱う（追補 H.3）。
- nagent は、端末へ出る外の文を、2 つの入口だけで無害化する（gem-agent ADR-0093）。TUI に入る文は `internal/tui/inert.go`、plain と `-p` の出力は `cmd/inertstreams.go` で、`internal/archtest` の `TestOnlyTheIngressesMakeTextInert` がほかのファイルの利用を止める。表示の所で重ねて無害化すると、片方の抜けを隠す（gem-agent ADR-0093 §2）。
- 題は、この 2 つの入口を通らずに端末へ届く所がある。ウィンドウの題（ランタイムが自分で書く `OSC` の中身）と、`nagent sessions` の一覧（標準出力へ直に書く）である。
- ウィンドウの題を終わるときに戻す方法は、端末で違った（[測定の記録](../work/measurements-addendumH-2026-12-10.ja.md)）。退避（`CSI 22;0 t`）と復元（`CSI 23;0 t`）は iTerm2 と tmux で効き、Terminal.app では効かない。空の題は Terminal.app と iTerm2 を端末の既定の題に戻す。戻さずに終わると題が残る。

## Decision

- **題の文の入口を 1 つにする**：`internal/session/title.go` の `NormalizeTitle` が、端末を操る文字を取り除き（`inert.String`）、タブと改行を空白にし、空白を詰め、上限（80 字）を決める。手の題・`--title`・自動の題・記録から読み戻した題のすべてが、これを通る。
- **`internal/session/title.go` を `TestOnlyTheIngressesMakeTextInert` の許可に足す**：題はウィンドウの題と一覧へ、2 つの入口を通らずに届くので、入口では覆えない。題の文が生まれる所で一度だけ整え、表示の所（ウィンドウの題、フッター、一覧）では重ねない。TUI に渡るフッターの口は、ほかの口と同じく TUI の入口で包む。
- **ウィンドウの題は `OSC 0` で書く**：iTerm2 では、タブに出るセッションの題も変わる。Terminal.app と tmux では `OSC 2` と同じに見えた。`BEL` で終える。
- **最初の題を書く前に `CSI 22;0 t` で退避し、終わるときに `OSC 0 ; BEL`（空の題）に続けて `CSI 23;0 t` を書く**：測定で、端末を見分けずに、iTerm2 と tmux は前の題に、Terminal.app は端末の既定の題に戻った（測定の記録の §2.4）。
- **退避したときだけ復元を書く**：退避が無いまま復元を書くと、iTerm2 は既定に、tmux は空になる。`/clear` で題が無くなったときも、空の題に続けて復元を書き、次の題でまた退避する。
- **ウィンドウの題は既定では書かない**（追補 H の H-Q2）：戻せない場面が残るからである。

## Consequences

- 題の守りは `NormalizeTitle` の 1 か所にある。試験は、偽のモデルの答えから `OSC 0` の中身まで通して、制御文字が届かないことを確かめる。
- Terminal.app では、nagent が書く前に付いていた題は戻らず、端末の既定の題になる。nagent 自身のゴルーチンのパニックと SIGKILL では、戻す列が書かれず、題が窓に残る。Bubble Tea が拾うパニックでは戻す。
- tmux の既定（`set-titles off`）では、ウィンドウの題は tmux の中の題になり、外の窓には出ない。フッターは tmux でも見える。

## Alternatives considered

- **表示の所でも無害化する**：入口の抜けを隠す（gem-agent ADR-0093 §2）。`TestOnlyTheIngressesMakeTextInert` もそれを止めている。
- **一覧とウィンドウの題を、既存の入口を通す形に作り直す**：一覧は plain の出力の入口と別の道で、ウィンドウの題はランタイム自身の列の中身なので、どちらの入口にも当たらない。入口を増やすより、題の生まれる所で一度整える方が、守りの場所が 1 つで済む。
- **終わるときに復元だけを書く**：Terminal.app に題が残る。
- **終わるときに空の題だけを書く**：iTerm2 と tmux で、前の題を失う。
- **`TERM_PROGRAM` で端末を見分けて選ぶ**：空の題に続く復元と同じ結果を、見分けが外れたときの扱い付きで得るだけである。
- **`OSC 2` だけで書く**：iTerm2 のタブの題が変わらず、タブで見分けたいという追補 H の H-Q8 の理由に合わない。

## References

- [詳細設計 §26](../design.ja.md)
- RFP 追補 H
- [測定の記録](../work/measurements-addendumH-2026-12-10.ja.md)
- gem-agent ADR-0093（出発点の記録。ADR-0001）
