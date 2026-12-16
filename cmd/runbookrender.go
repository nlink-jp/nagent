package cmd

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"

	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// gutter starts every body and diff line (design §12.5, G2): a block in
// the body that imitates what the runtime renders is told from it by
// this mark, which only the runtime writes.
const gutter = "│ "

// oneLineCap clips an item from outside that is shown on one line.
const oneLineCap = 300

// mcpDef is one definition of an MCP server a child could use.
type mcpDef struct {
	Scope   string // "global" or "project"
	Command string // the command and its arguments, as written
}

// mcpView answers what the rendering says about a runbook's MCP
// functions (design §12.5 item 4, G4).
type mcpView interface {
	// childDefs are the definitions of server (as a tool name spells it)
	// the child in project could use: the project's .mcp.json, then the
	// global configuration.
	childDefs(project, server string) []mcpDef
	// describe is this session's description of the tool, and whether
	// this session's server of that name is the one the child would use.
	describe(project, tool string) (desc string, same bool)
}

// runbookRenderer renders plans plainly, in the operator's language.
type runbookRenderer struct {
	msgs *uitext.Messages
	mcp  mcpView
	// width is the terminal's, in cells (0: unknown, nothing is folded).
	width func() int
}

// contMark starts a folded line's continuation outside the gutter.
const contMark = "  ↪ "

// fold breaks every line narrower than the terminal before it is shown,
// so the terminal never wraps one: a wrapped row starts at column 0, and
// a body line padded to the edge could start one there without the
// gutter, looking like the runtime's own (pre-release pass 1, #4). A
// body or diff line's continuation keeps the gutter; any other line's
// starts with contMark. The TUI wraps at width-1, so the lines here are
// at most width-2, however narrow the terminal (pass 2, #4). A cell is
// counted wide wherever a terminal might draw it wide — an
// East-Asian-ambiguous character too, which a terminal set to draw them
// wide does (pass 2, #8): a line folded short is the safe side.
func (r runbookRenderer) fold(text string) string {
	if r.width == nil {
		return text
	}
	width := r.width()
	if width <= 0 {
		return text
	}
	w := max(width-2, minFold)
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if cellsWide(l) <= w {
			out = append(out, l)
			continue
		}
		body, cont := l, contMark
		if strings.HasPrefix(l, gutter) {
			body, cont = strings.TrimPrefix(l, gutter), gutter
		}
		for i, p := range wrapCells(body, w-cellsWide(cont)) {
			switch {
			case cont == gutter:
				out = append(out, gutter+p)
			case i == 0:
				out = append(out, p)
			default:
				out = append(out, cont+p)
			}
		}
	}
	return strings.Join(out, "\n")
}

// minFold is the narrowest a line is folded to: below it the marks alone
// fill the line.
const minFold = 6

// wideCells counts East-Asian-ambiguous characters as two cells.
var wideCells = runewidth.Condition{EastAsianWidth: true}

// graphemeCells is the most cells a terminal may give one grapheme.
func graphemeCells(g string, w int) int {
	return max(w, wideCells.StringWidth(g))
}

func cellsWide(s string) int {
	n := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		n += graphemeCells(gr.Str(), gr.Width())
	}
	return n
}

// wrapCells breaks s into pieces of at most w cells, never inside a
// grapheme.
func wrapCells(s string, w int) []string {
	w = max(w, 2)
	var out []string
	var cur strings.Builder
	n := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		c := graphemeCells(gr.Str(), gr.Width())
		if n+c > w && n > 0 {
			out = append(out, cur.String())
			cur.Reset()
			n = 0
		}
		cur.WriteString(gr.Str())
		n += c
	}
	return append(out, cur.String())
}

// whole folds text to one line, as step 2's B3 has it, and cuts
// nothing: what decides what a runbook does — a command and its
// arguments, a directory, a cron expression, the completion criteria —
// is shown in full, or a long padding could push the part that matters
// past the cut.
func whole(s string) string { return tools.OneLine(s) }

// line is whole, clipped: for what decides nothing — what a server says
// of itself, marked unchecked, and a runbook's description, which the
// child is never given.
func line(s string) string { return clipRunes(whole(s), oneLineCap) }

func (r runbookRenderer) render(p *runbookPlan) string {
	return r.fold(r.renderLines(p))
}

func (r runbookRenderer) renderLines(p *runbookPlan) string {
	var b strings.Builder
	m := r.msgs
	switch p.Op {
	case opBudget:
		fmt.Fprintf(&b, m.RbBudgetFmt+"\n", r.budgetText(p.Before), r.budgetText(p.After))
		if p.After != nil {
			for _, rb := range p.After.NeverStarting() {
				fmt.Fprintf(&b, m.RbNeverStartsNameFmt+"\n", rb.Name, rb.Head.Budget.TokensPerRun, p.After.Decl.Budget.DailyTokens)
			}
		}
		if p.SetRewritten {
			b.WriteString(m.RbBudgetRewrites + "\n")
		} else {
			b.WriteString(m.RbBudgetKeeps + "\n")
		}
		return b.String()
	case opRemove:
		old := r.runbookOf(p.Before, p.Name)
		fmt.Fprintf(&b, m.RbRemoveFmt+"\n", p.Name, p.Name)
		r.othersChanged(&b, p)
		if old != nil {
			r.diff(&b, p.Old, nil)
			b.WriteString("\n" + m.RbSummary + "\n")
			r.summary(&b, old, p.Before)
		}
		return b.String()
	case opDisable:
		fmt.Fprintf(&b, m.RbDisableFmt+"\n", p.Name)
		r.othersChanged(&b, p)
		r.diff(&b, p.Old, p.New)
		return b.String()
	}
	rb := r.runbookOf(p.After, p.Name)
	if rb == nil {
		return ""
	}
	kind := m.RbNew
	switch {
	case p.Op == opShow:
		kind = m.RbAsItIs
	case p.Op == opEnable:
		kind = m.RbEnabling
	case p.Op == opRestore:
		kind = m.RbRestoring
	case p.Op == opConfirm:
		kind = m.RbConfirming
	case p.Old != nil:
		kind = m.RbChanging
	}
	// 1. Name, kind and description; new or a change.
	fmt.Fprintf(&b, m.RbHeadFmt+"\n", rb.Name, r.kindText(rb.Head.Kind), line(rb.Head.Description))
	b.WriteString("  " + kind + "\n")
	// Why it is held, and what changed since it was confirmed (§14.13.5).
	for _, l := range r.confirmLines(p, *rb) {
		b.WriteString("  " + l + "\n")
	}
	// 2. When.
	b.WriteString("\n" + m.RbWhen + "\n  " + r.whenText(*rb) + "\n")
	// 2b. What a call from outside hands over, and how to call (§29.10).
	if lines := r.inputLines(*rb); len(lines) > 0 {
		b.WriteString("\n" + m.RbInputs + "\n")
		for _, l := range lines {
			b.WriteString("  " + l + "\n")
		}
	}
	// 3. Where.
	b.WriteString("\n" + m.RbWhere + "\n")
	r.where(&b, *rb)
	// 4. What it can do.
	b.WriteString("\n" + m.RbCan + "\n")
	for _, l := range r.canLines(*rb, true) {
		b.WriteString("  " + l + "\n")
	}
	// 4b. Which models it runs on, and where its data goes (§14.7).
	b.WriteString("\n" + m.RbModels + "\n")
	for _, l := range r.modelLines(*rb) {
		b.WriteString("  " + l + "\n")
	}
	// 4c. How its tasks are evaluated at intake (§15.3, I16, I17).
	if lines := r.intakeLines(p.After, *rb); len(lines) > 0 {
		b.WriteString("\n" + m.RbIntake + "\n")
		for _, l := range lines {
			b.WriteString("  " + l + "\n")
		}
	}
	// 5. What it cannot do.
	b.WriteString("\n" + m.RbCannot + "\n")
	for _, l := range r.cannotLines(*rb) {
		b.WriteString("  " + l + "\n")
	}
	// 6. Where findings go, with what power.
	if rb.Head.Kind == runbook.KindDiscovery {
		b.WriteString("\n" + m.RbFeeds + "\n")
		for _, f := range rb.Head.Feeds {
			if fr := r.runbookOf(p.After, f); fr != nil {
				fmt.Fprintf(&b, "  "+m.RbFeedFmt+"\n", f, r.powerShort(*fr))
				// Wherever its targets run, to any of their uses (D5).
				b.WriteString("    " + r.modelsShort(*fr) + "\n")
			}
		}
	}
	// 6b. The tasks this change unconfirms (§28.8, §28.17).
	r.othersChanged(&b, p)
	// 7. Limits.
	b.WriteString("\n" + m.RbLimits + "\n")
	fmt.Fprintf(&b, "  "+m.RbRunLimitsFmt+"\n", runbook.ShortDuration(rb.Awake), rb.MaxTurns, rb.Attempts, rb.Head.Budget.TokensPerRun)
	fmt.Fprintf(&b, "  "+m.RbDailyFmt+"\n", p.After.Decl.Budget.DailyTokens, p.After.Decl.Budget.DailyRuns)
	if rb.Head.Kind == runbook.KindTask {
		b.WriteString("  " + m.RbTaskWaitsForTokens + "\n")
	}
	if p.After.NeverStarts(*rb) {
		fmt.Fprintf(&b, "  "+m.RbNeverStartsFmt+"\n", rb.Head.Budget.TokensPerRun, p.After.Decl.Budget.DailyTokens)
	}
	// 8. Completion criteria.
	if c := strings.TrimSpace(rb.Head.Done.Criteria); c != "" {
		b.WriteString("\n" + m.RbDone + "\n  " + whole(c) + "\n")
	}
	// 9. The whole body.
	b.WriteString("\n" + m.RbBody + "\n")
	for _, l := range strings.Split(rb.Body, "\n") {
		b.WriteString(gutter + tabless(l) + "\n")
	}
	// 10. The diff against the earlier version.
	if p.Old != nil {
		b.WriteString("\n" + m.RbDiff + "\n")
		r.diff(&b, p.Old, p.New)
	}
	// 11. The summary again.
	b.WriteString("\n" + m.RbSummary + "\n")
	r.summary(&b, rb, p.After)
	return b.String()
}

// lostConfirmations are the task runbooks other than the one changed that
// are confirmed before the change and whose fingerprint it alters — a
// task a discovery starts or stops feeding, the tasks of a discovery
// removed or turned off (design §28.8, §28.17). The fingerprint of a task
// holds where its tasks are evaluated at intake.
func lostConfirmations(p *runbookPlan) []runbook.Runbook {
	if p.Before == nil || p.After == nil {
		return nil
	}
	var out []runbook.Runbook
	for _, old := range p.Before.Runbooks {
		if old.Name == p.Name || old.Head.Kind != runbook.KindTask || !p.Before.IsConfirmed(old) {
			continue
		}
		if rb, ok := p.After.Find(old.Name); ok && rb.Hash != old.Hash {
			out = append(out, rb)
		}
	}
	return out
}

// othersChanged writes lostConfirmations, each with its item 4c as it
// will be. A task turned off is never among them: turning it off changes
// its fingerprint, and /runbook confirm refuses it.
func (r runbookRenderer) othersChanged(b *strings.Builder, p *runbookPlan) {
	lost := lostConfirmations(p)
	if len(lost) == 0 {
		return
	}
	m := r.msgs
	b.WriteString("\n" + m.RbOthersChanged + "\n")
	for _, rb := range lost {
		fmt.Fprintf(b, "  "+m.RbFeedUnconfirmsFmt+"\n", rb.Name, rb.Name)
		for _, l := range r.intakeLines(p.After, rb) {
			b.WriteString("    " + l + "\n")
		}
	}
}

// tabless keeps a body line on its line: a tab is shown as spaces, and
// the rest is made inert by the terminal stream.
func tabless(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

func (r runbookRenderer) runbookOf(set *runbook.Set, name string) *runbook.Runbook {
	if set == nil {
		return nil
	}
	rb, ok := set.Find(name)
	if !ok {
		return nil
	}
	return &rb
}

func (r runbookRenderer) budgetText(set *runbook.Set) string {
	if set == nil {
		return r.msgs.RbNone
	}
	return fmt.Sprintf(r.msgs.RbBudgetValFmt, set.Decl.Budget.DailyTokens, set.Decl.Budget.DailyRuns)
}

func (r runbookRenderer) kindText(kind string) string {
	switch kind {
	case runbook.KindDiscovery:
		return r.msgs.RbKindDiscovery
	case runbook.KindIdle:
		return r.msgs.RbKindIdle
	}
	return r.msgs.RbKindTask
}

func (r runbookRenderer) where(b *strings.Builder, rb runbook.Runbook) {
	m := r.msgs
	fmt.Fprintf(b, "  "+m.RbProjectFmt+"\n", whole(rb.Project))
	if len(rb.AddDirs) > 0 {
		fmt.Fprintf(b, "  "+m.RbWriteDirsFmt+"\n", whole(strings.Join(rb.AddDirs, ", ")))
	}
	if len(rb.ReadDirs) > 0 {
		fmt.Fprintf(b, "  "+m.RbReadDirsFmt+"\n", whole(strings.Join(rb.ReadDirs, ", ")))
	}
}

// whenText says when it runs, in words, with the expression (item 2).
func (r runbookRenderer) whenText(rb runbook.Runbook) string {
	m := r.msgs
	tr := rb.Head.Trigger
	var s string
	switch {
	case tr.Cron != "":
		s = fmt.Sprintf(m.RbCronFmt, cronWords(m, tr.Cron), whole(tr.Cron))
	case rb.Every > 0:
		s = fmt.Sprintf(m.RbEveryFmt, runbook.ShortDuration(rb.Every))
	case rb.Head.Kind == runbook.KindIdle:
		return fmt.Sprintf(m.RbIdleFmt, runbook.ShortDuration(rb.Idle))
	}
	if s != "" && !rb.CatchUp {
		s += m.RbNoCatchUp
	}
	// A call from outside is one more way it starts (design §27.3).
	if rb.External() {
		x := fmt.Sprintf(m.RbExternalFmt, runbook.ShortDuration(rb.MinInterval))
		if s == "" {
			s = x
		} else {
			s = fmt.Sprintf(m.RbOrFmt, s, x)
		}
	}
	if rb.Head.Kind == runbook.KindTask {
		if s == "" {
			return m.RbLedger
		}
		s = fmt.Sprintf(m.RbLedgerAndFmt, s)
	}
	return s
}

// inputLines say what a call from outside hands over, one line an input,
// what that means for a task that takes a text, and the line that calls it
// (design §29.10); nil for a runbook that cannot be called.
func (r runbookRenderer) inputLines(rb runbook.Runbook) []string {
	line := runbook.CallLine(rb.Name, rb.Head.Trigger)
	if line == "" {
		return nil
	}
	m := r.msgs
	var out []string
	for _, in := range rb.Head.Trigger.Input {
		typ := in.Type
		switch in.Type {
		case runbook.InputChoice:
			typ += " (" + strings.Join(in.Values, ", ") + ")"
		case runbook.InputText:
			typ = fmt.Sprintf(m.RbInputTextFmt, in.MaxBytes)
		}
		need := m.RbInputRequired
		if !in.IsRequired() {
			need = m.RbInputOptional
		}
		out = append(out, whole(fmt.Sprintf(m.RbInputFmt, in.Name, typ, need, in.Description)))
	}
	if len(out) == 0 {
		out = append(out, m.RbInputNone)
	}
	if w := r.inputWarning(rb); w != "" {
		out = append(out, w)
	}
	return append(out, fmt.Sprintf(m.RbCallLineFmt, line))
}

// inputWarning is the caution for a task that takes a text: it reaches a
// child that can write, with no evaluation at intake in between; "" for
// any other runbook.
func (r runbookRenderer) inputWarning(rb runbook.Runbook) string {
	texts := rb.TextInputs()
	if rb.Head.Kind != runbook.KindTask || len(texts) == 0 {
		return ""
	}
	return fmt.Sprintf(r.msgs.RbInputTextWarnFmt, strings.Join(texts, ", "))
}

// cronWords puts the common shapes of a cron expression in words; any
// other is said as "on the cron schedule" beside the expression.
func cronWords(m *uitext.Messages, expr string) string {
	f := strings.Fields(expr)
	if len(f) != 5 {
		return m.RbCronOther
	}
	minute, hour, dom, month, dow := f[0], f[1], f[2], f[3], f[4]
	num := func(s string, hi int) (int, bool) {
		n, err := strconv.Atoi(s)
		return n, err == nil && n >= 0 && n <= hi
	}
	if dom != "*" || month != "*" {
		return m.RbCronOther
	}
	if strings.HasPrefix(minute, "*/") && hour == "*" && dow == "*" {
		if n, ok := num(minute[2:], 59); ok && n > 0 {
			return fmt.Sprintf(m.RbEveryMinutesFmt, n)
		}
	}
	mm, okm := num(minute, 59)
	if !okm {
		return m.RbCronOther
	}
	if hour == "*" && dow == "*" {
		return fmt.Sprintf(m.RbEveryHourFmt, mm)
	}
	hh, okh := num(hour, 23)
	if !okh {
		return m.RbCronOther
	}
	at := fmt.Sprintf("%d:%02d", hh, mm)
	if dow == "*" {
		return fmt.Sprintf(m.RbEveryDayFmt, at)
	}
	names := strings.Split(m.RbWeekdays, ",")
	var days []string
	for _, d := range strings.Split(dow, ",") {
		lo, hi := d, d
		if a, z, ok := strings.Cut(d, "-"); ok {
			lo, hi = a, z
		}
		a, ok1 := num(lo, 7)
		z, ok2 := num(hi, 7)
		if !ok1 || !ok2 || a > z || len(names) != 7 {
			return m.RbCronOther
		}
		for i := a; i <= z; i++ {
			days = append(days, names[i%7])
		}
	}
	return fmt.Sprintf(m.RbWeekdaysFmt, strings.Join(days, m.RbListSep), at)
}

func (r runbookRenderer) canWordMeaning(w string) string {
	m := r.msgs
	return map[string]string{
		runbook.CanReadProject:     m.RbCanReadProject,
		runbook.CanEditProject:     m.RbCanEditProject,
		runbook.CanRunReadCommands: m.RbCanRunReadCommands,
		runbook.CanRunCommands:     m.RbCanRunCommands,
		runbook.CanSearchWeb:       m.RbCanSearchWeb,
		runbook.CanFetchWeb:        m.RbCanFetchWeb,
		runbook.CanUseSkills:       m.RbCanUseSkills,
	}[w]
}

// canLines is item 4: the meanings of the can words, the other built-in
// tools by name, and each MCP function — with detail, where its server
// is defined and what it says of itself.
func (r runbookRenderer) canLines(rb runbook.Runbook, detail bool) []string {
	m := r.msgs
	var out []string
	covered := map[string]bool{}
	for _, w := range rb.Head.Can {
		out = append(out, r.canWordMeaning(w))
		for _, cw := range runbook.CanWords() {
			if cw.Word == w {
				for _, t := range cw.Tools {
					covered[t] = true
				}
			}
		}
	}
	var other []string
	var mcpTools []string
	for _, t := range rb.Tools {
		switch {
		case strings.HasPrefix(t, "mcp__"):
			mcpTools = append(mcpTools, t)
		case !covered[t]:
			other = append(other, t)
		}
	}
	if len(other) > 0 {
		out = append(out, fmt.Sprintf(m.RbOtherToolsFmt, strings.Join(other, ", ")))
	}
	for _, t := range mcpTools {
		srv, fn := splitMCPTool(t)
		if fn == "*" {
			out = append(out, fmt.Sprintf(m.RbMCPAllFmt, srv))
		} else {
			out = append(out, fmt.Sprintf(m.RbMCPFmt, srv, fn))
		}
		if !detail {
			continue
		}
		defs := r.mcp.childDefs(rb.Project, srv)
		if len(defs) == 0 {
			out = append(out, "  "+m.RbMCPUndefined)
		}
		for _, d := range defs {
			where := m.RbMCPWhereGlobalFmt
			if d.Scope == "project" {
				where = m.RbMCPWhereProjectFmt
			}
			out = append(out, "  "+fmt.Sprintf(where, whole(d.Command)))
		}
		if fn == "*" {
			continue
		}
		switch desc, same := r.mcp.describe(rb.Project, t); {
		case !same:
			out = append(out, "  "+m.RbMCPDiffers)
		case desc != "":
			out = append(out, "  "+fmt.Sprintf(m.RbMCPDescFmt, line(desc)))
		}
	}
	return out
}

func splitMCPTool(t string) (server, fn string) {
	rest := strings.TrimPrefix(t, "mcp__")
	if i := strings.Index(rest, "__"); i > 0 {
		return rest[:i], rest[i+2:]
	}
	return rest, ""
}

// power is what a runbook's set of tools lets it do (item 5): built from
// the tools, not from which words are absent (G3).
type power struct {
	files, network, mcp bool
	shell               string
}

func powerOf(rb runbook.Runbook) power {
	var p power
	for _, t := range rb.Tools {
		switch {
		case t == "write_file" || t == "edit_file":
			p.files = true
		case t == "web_search" || t == "web_fetch":
			p.network = true
		case strings.HasPrefix(t, "mcp__"):
			// Every MCP function is taken as able to reach the network.
			p.mcp, p.network = true, true
		}
	}
	p.shell = rb.ShellLane
	if p.shell == runbook.LaneWrite {
		p.files, p.network = true, true
	}
	return p
}

func (r runbookRenderer) cannotLines(rb runbook.Runbook) []string {
	m := r.msgs
	p := powerOf(rb)
	pick := func(yes bool, a, b string) string {
		if yes {
			return a
		}
		return b
	}
	out := []string{
		pick(p.files, m.RbFilesYes, m.RbFilesNo),
		pick(p.network, m.RbNetYes, m.RbNetNo),
		pick(p.shell != "", fmt.Sprintf(m.RbShellFmt, p.shell), m.RbShellNo),
		m.RbNoOtherMCP,
	}
	if rb.Head.Kind == runbook.KindDiscovery {
		out = append(out, m.RbDiscoveryRO)
	}
	return out
}

// powerShort is items 4 and 5 in short, for a feeds target and the
// summary.
func (r runbookRenderer) powerShort(rb runbook.Runbook) string {
	m := r.msgs
	can := r.canLines(rb, false)
	if len(can) == 0 {
		can = []string{m.RbNone}
	}
	return fmt.Sprintf(m.RbPowerShortFmt, strings.Join(can, m.RbListSep), strings.Join(r.cannotLines(rb), m.RbListSep))
}

// summary is item 11: what the operator decides on, made by the runtime.
func (r runbookRenderer) summary(b *strings.Builder, rb *runbook.Runbook, set *runbook.Set) {
	m := r.msgs
	fmt.Fprintf(b, "  "+m.RbHeadFmt+"\n", rb.Name, r.kindText(rb.Head.Kind), line(rb.Head.Description))
	b.WriteString("  " + r.whenText(*rb) + "\n")
	if w := r.inputWarning(*rb); w != "" {
		b.WriteString("  " + w + "\n")
	}
	r.where(b, *rb)
	fmt.Fprintf(b, "  "+m.RbCanShortFmt+"\n", strings.Join(r.canLines(*rb, false), m.RbListSep))
	fmt.Fprintf(b, "  "+m.RbCannotShortFmt+"\n", strings.Join(r.cannotLines(*rb), m.RbListSep))
	b.WriteString("  " + r.modelsShort(*rb) + "\n")
	if rb.Head.Kind == runbook.KindDiscovery {
		for _, f := range rb.Head.Feeds {
			if fr := r.runbookOf(set, f); fr != nil {
				fmt.Fprintf(b, "  "+m.RbFeedFmt+"\n", f, r.powerShort(*fr))
				b.WriteString("    " + r.modelsShort(*fr) + "\n")
			}
		}
	}
	if rb.Disabled {
		b.WriteString("  " + m.RbDisabledMark + "\n")
	}
	fmt.Fprintf(b, "  "+m.RbFingerprintFmt+"\n", runbook.Fingerprint(rb.Hash))
}

// confirmLines say, for a runbook not confirmed as it is, why the worker
// holds it and what changed since it was confirmed; on a write that
// confirms, that "yes" does (design §14.13.5, V5, V10).
func (r runbookRenderer) confirmLines(p *runbookPlan, rb runbook.Runbook) []string {
	m := r.msgs
	if p.After == nil || rb.Disabled || (p.Op == opShow && p.After.IsConfirmed(rb)) {
		return nil
	}
	var out []string
	confirms := len(p.Write.Confirm) > 0 && p.Op != opConfirm
	switch c, ok := p.After.Confirmed[rb.Name]; {
	case p.Op == opCreate:
	case !ok && rb.RunsUnapproved():
		out = append(out, m.RbNeverConfirmed)
	case !ok:
		out = append(out, m.RbNeverConfirmedTask)
	case c.Fingerprint == rb.Hash:
	default:
		out = append(out, fmt.Sprintf(m.RbChangedSinceFmt, c.ConfirmedAt.Local().Format(time.DateTime)))
		for _, ch := range runbook.Changes(c.Elements, rb.Elements) {
			out = append(out, "  - "+r.changeText(ch))
		}
	}
	switch {
	case confirms:
		out = append(out, m.RbYesConfirms)
	case p.Op == opShow && rb.RunsUnapproved():
		out = append(out, fmt.Sprintf(m.RbConfirmHintFmt, rb.Name))
	case p.Op == opShow:
		out = append(out, fmt.Sprintf(m.RbConfirmTaskHintFmt, rb.Name))
	}
	return out
}

// unconfirmedMark is what a listing says beside an unconfirmed runbook:
// held, or, for a task without a schedule, that its tasks cannot be
// approved (pre-release pass 2, #7).
func unconfirmedMark(m *uitext.Messages, rb runbook.Runbook) string {
	if rb.RunsUnapproved() {
		return m.RbUnconfirmedMark
	}
	return m.RbUnconfirmedTaskMark
}

func (r runbookRenderer) changeText(c runbook.Change) string {
	m := r.msgs
	switch c.What {
	case "fingerprint_version":
		return m.RbChangeFormat
	case "model_set":
		return fmt.Sprintf(m.RbChangeModelSetFmt, whole(c.Was), whole(c.Now))
	case "dest":
		return fmt.Sprintf(m.RbChangeDestFmt, whole(c.Key), orNone(m, c.Was), orNone(m, c.Now))
	case "tools":
		return m.RbChangeTools
	case "shell_lane":
		return m.RbChangeLane
	case "mcp":
		return fmt.Sprintf(m.RbChangeMCPFmt, whole(c.Key))
	case "intake":
		return fmt.Sprintf(m.RbChangeIntakeFmt, whole(c.Key), orNone(m, c.Was), orNone(m, c.Now))
	case "input":
		return fmt.Sprintf(m.RbChangeInputFmt, whole(c.Key), orNone(m, c.Was), orNone(m, c.Now))
	case "body":
		return m.RbChangeBody
	case "call":
		switch {
		case c.Now == "":
			return m.RbChangeCallOff
		case c.Was != "":
			return fmt.Sprintf(m.RbChangeCallIntervalFmt, whole(c.Was), whole(c.Now))
		}
		return fmt.Sprintf(m.RbChangeCallFmt, whole(c.Now))
	case "head":
		return m.RbChangeHead
	case "rest":
		return m.RbChangeRest
	case "file":
		return m.RbChangeFile
	}
	// A kind with no words of its own is named as it is: never said to be
	// a change of the file alone.
	return whole(strings.TrimSpace(c.What+" "+c.Key)) + ": " + orNone(m, c.Was) + " → " + orNone(m, c.Now)
}

func orNone(m *uitext.Messages, s string) string {
	if s == "" {
		return m.RbNone
	}
	return whole(s)
}

// setName is a model settings file's name as shown: default is the one
// [model] set names.
func (r runbookRenderer) setName(name string) string {
	if name == "" || name == runbook.DefaultModelSet {
		return fmt.Sprintf(r.msgs.RbModelSetFmt, runbook.DefaultModelSet) + " (" + r.msgs.RbModelSetDefault + ")"
	}
	return fmt.Sprintf(r.msgs.RbModelSetFmt, whole(name))
}

// destText is where a use sends data, in words (§14.5): never the
// userinfo, path or query of a base URL, which the destination does not
// hold.
func (r runbookRenderer) destText(d runbook.UseDest) string {
	m := r.msgs
	if d.Kind == "openai" {
		return fmt.Sprintf(m.RbDestOpenAIFmt, whole(d.Origin))
	}
	s := fmt.Sprintf(m.RbDestVertexFmt, whole(d.Project), whole(d.Location))
	if d.Bucket != "" {
		s += fmt.Sprintf(m.RbDestBucketFmt, whole(d.Bucket))
	}
	return s
}

func (r runbookRenderer) useName(use string) string {
	m := r.msgs
	switch use {
	case "main":
		return m.RbUseMain
	case "risk":
		return m.RbUseRisk
	case "summary":
		return m.RbUseSummary
	case "librarian":
		return m.RbUseLibrarian
	}
	return whole(use)
}

// useDest is the named use of rb's set.
func useDest(rb runbook.Runbook, use string) (runbook.UseDest, bool) {
	for _, d := range rb.Dests {
		if d.Use == use {
			return d, true
		}
	}
	return runbook.UseDest{}, false
}

// modelLines is item 4b (§14.7): the set, each use with its model and
// destination, and what follows from them.
func (r runbookRenderer) modelLines(rb runbook.Runbook) []string {
	m := r.msgs
	if len(rb.Dests) == 0 {
		return []string{m.RbModelsUnknown}
	}
	out := []string{r.setName(rb.ModelSet)}
	for _, d := range rb.Dests {
		thinking := m.RbThinkingDefault
		if d.Thinking != "" {
			thinking = whole(d.Thinking)
		}
		out = append(out, fmt.Sprintf(m.RbUseFmt, r.useName(d.Use), whole(d.Profile), whole(d.Kind), whole(d.Model), thinking, r.destText(d)))
	}
	if d, ok := useDest(rb, "risk"); ok && d.Kind == "openai" {
		out = append(out, m.RbRiskOpenAI)
	}
	// Judged on the resolved tools, as item 5 is (D9), by the same
	// function a draft is refused by (design §28.9).
	for _, u := range runbook.UnusableTools(rb) {
		out = append(out, fmt.Sprintf(m.RbWebUnavailableFmt, u.Tool, u.Use))
	}
	return out
}

// intakeLines is item 4c (design §15.3, I16, I17): for a task runbook a
// discovery feeds, which models evaluate its tasks at intake, where its
// text and the two runbooks go, and a model without thinking said so.
func (r runbookRenderer) intakeLines(set *runbook.Set, rb runbook.Runbook) []string {
	m := r.msgs
	if set == nil || rb.Head.Kind != runbook.KindTask || len(set.Intake) == 0 {
		return nil
	}
	fed := false
	for _, x := range set.Runbooks {
		if slices.Contains(x.Head.Feeds, rb.Name) {
			fed = true
		}
	}
	if !fed {
		return nil
	}
	var out []string
	var noThinking []string
	if d, ok := useDest(rb, "risk"); ok {
		thinking := m.RbThinkingDefault
		if d.Thinking != "" {
			thinking = whole(d.Thinking)
		}
		out = append(out, fmt.Sprintf(m.RbIntakeDefaultFmt, r.setName(rb.ModelSet), whole(d.Model), thinking, r.destText(d)))
	}
	added := 0
	for _, p := range set.Intake {
		if !p.Default {
			added++
		}
		risk, ok := runbook.UseDest{}, false
		if p.ModelSet != "" {
			for _, d := range p.Dests {
				if d.Use == "risk" {
					risk, ok = d, true
				}
			}
			if ok {
				out = append(out, fmt.Sprintf(m.RbIntakeOwnFmt, whole(p.Name), whole(p.ModelSet), whole(risk.Model), r.destText(risk)))
			}
		} else {
			risk, ok = useDest(rb, "risk")
		}
		if ok && risk.Thinking == "none" {
			noThinking = append(noThinking, p.Name)
		}
	}
	if added > 0 {
		out = append(out, fmt.Sprintf(m.RbIntakeAddedFmt, added))
	}
	out = append(out, m.RbIntakeSends)
	if set.Decl.Intake.OperatorReview {
		out = append(out, m.RbIntakeOperator)
	} else {
		out = append(out, m.RbIntakeQueue)
	}
	if len(noThinking) > 0 {
		out = append(out, fmt.Sprintf(m.RbIntakeNoThinkingFmt, strings.Join(noThinking, m.RbListSep)))
	}
	return out
}

// modelsShort is item 4b in short, for a feeds target and the summary:
// the set and every distinct destination of its uses.
func (r runbookRenderer) modelsShort(rb runbook.Runbook) string {
	m := r.msgs
	if len(rb.Dests) == 0 {
		return m.RbModelsUnknown
	}
	var dests []string
	for _, d := range rb.Dests {
		if t := r.destText(d); !slices.Contains(dests, t) {
			dests = append(dests, t)
		}
	}
	return fmt.Sprintf(m.RbModelsShortFmt, r.setName(rb.ModelSet), strings.Join(dests, m.RbListSep))
}

// diff writes the line diff of two versions, each line in the gutter
// (item 10, decision Q12-4).
func (r runbookRenderer) diff(b *strings.Builder, old, new []byte) {
	for _, l := range lineDiff(splitLines(old), splitLines(new)) {
		b.WriteString(gutter + tabless(l) + "\n")
	}
}

func splitLines(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	s := strings.TrimSuffix(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	return strings.Split(s, "\n")
}

// maxDiffCells bounds the longest-common-subsequence table; past it the
// diff is the whole old version removed and the whole new one added.
const maxDiffCells = 4 << 20

// lineDiff is a line diff: "  " kept, "- " removed, "+ " added.
func lineDiff(a, b []string) []string {
	var out []string
	if len(a)*len(b) > maxDiffCells {
		for _, l := range a {
			out = append(out, "- "+l)
		}
		for _, l := range b {
			out = append(out, "+ "+l)
		}
		return out
	}
	// lcs[i][j] is the length of the common subsequence of a[i:], b[j:].
	lcs := make([][]int32, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, "  "+a[i])
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, "- "+a[i])
			i++
		default:
			out = append(out, "+ "+b[j])
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, "- "+a[i])
	}
	for ; j < len(b); j++ {
		out = append(out, "+ "+b[j])
	}
	return out
}

// sortedKeys is used by the views below.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
