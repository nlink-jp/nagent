// Package uitext holds the operator-facing UI strings in two complete
// catalogs, Japanese and English (gem-agent ADR-0029). One struct field per
// string keeps the two languages covering the same surface: the
// completeness test fails on any field left empty in either catalog,
// which is the mechanism that stops the historical one-string-at-a-time
// language drift from ever re-accumulating.
//
// Deliberately NOT here (gem-agent ADR-0029 §3): banner labels and "warning:"
// lines (grep-stable log output), cobra --help, model-facing text, and
// Go error chains.
//
// A notice the agent writes mid-turn IS here (gem-agent ADR-0079). Until v0.72.0
// the agent never read this package, so the same event printed Japanese
// when the operator asked for it and English when the runtime decided.
//
// The line between the two is authorship, not the presence of a next
// command: nagent composes the sentence, so it is cataloged, and it
// may quote a cause verbatim — the frame is translated, the cause
// arrives in whatever language it was written in. What stays English is
// a sentence that IS a returned error, because its innards come from
// libraries and a translated frame around them is the mixing §3
// removed. Every operator line should carry a next command; that is a
// rule about wording, and it was never a rule about language.
package uitext

import "strings"

// Lang is a resolved UI language.
type Lang string

const (
	JA Lang = "ja"
	EN Lang = "en"
)

// Resolve turns the configured [tui].language value into a Lang.
// "auto" (and anything unrecognized — config validation rejects it
// earlier) follows the POSIX message-catalog convention: the first
// non-empty of LC_ALL, LC_MESSAGES, LANG decides, and only a "ja"
// prefix selects Japanese — "C" and "POSIX" mean English.
func Resolve(configured string, getenv func(string) string) Lang {
	switch configured {
	case "ja":
		return JA
	case "en":
		return EN
	}
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := getenv(key); v != "" {
			if strings.HasPrefix(v, "ja") {
				return JA
			}
			return EN
		}
	}
	return EN
}

// For returns the catalog for lang. The pointer is shared and the
// catalogs are never mutated.
func For(lang Lang) *Messages {
	if lang == JA {
		return &ja
	}
	return &en
}

// Messages is one language's worth of interactive chrome. Every field
// must be non-empty in both catalogs (enforced by test); fields whose
// name ends in Fmt are fmt.Sprintf patterns and both catalogs must use
// the same verbs in the same order.
type Messages struct {
	// --- approval dialog (TUI) ---
	ApprovalTitleFmt  string // dialog title: %s = tool name
	ApproveAllow      string // dialog answer: allow once
	ApproveDeny       string // dialog answer: deny
	ApproveDenyReason string // dialog answer: deny with a typed reason (gem-agent ADR-0060)
	ApproveAlways     string // dialog answer: allow for the session
	ApprovePersist    string // dialog answer: persist never-ask (gem-agent ADR-0009 §5)
	ApprovalHint      string // key help under the dialog
	// ApprovalHintNoStanding is the same help for a call no standing
	// answer may settle: the two keys it drops are the two the dialog
	// does not offer.
	ApprovalHintNoStanding string
	// Reason field (gem-agent ADR-0060): the label above the input, its
	// placeholder, and the key help while it is open.
	ApprovalReasonPrompt      string
	ApprovalReasonPlaceholder string
	ApprovalReasonHint        string
	// ApprovalHiddenFmt warns that %d detail lines were clipped
	// (gem-agent ADR-0021: never approve what you have not seen).
	ApprovalHiddenFmt string
	// ApprovalScrollFmt marks a detail longer than the box: first line,
	// last line, total, hidden lines (gem-agent ADR-0112).
	ApprovalScrollFmt string
	// ApprovalCutFmt leads a detail the size limit shortened: bytes left
	// out (gem-agent ADR-0112).
	ApprovalCutFmt string
	// PurposePrefix marks the model's declared purpose (gem-agent ADR-0047), and
	// PurposeNone stands in its place when the model declared none —
	// "it did not say" and "there is nothing to say" must not look the
	// same on an approval prompt.
	PurposePrefix   string
	PurposeNone     string
	VerdictApproved string
	VerdictDenied   string
	// VerdictDeniedReasonFmt echoes a reasoned denial: %s = the reason
	// (clipped for display; the transcript keeps it whole).
	VerdictDeniedReasonFmt string
	VerdictAlways          string
	VerdictPersist         string
	// AutoApprovedFmt echoes an unattended approval: tier, reason.
	AutoApprovedFmt string
	CtrlCHint       string // "(interrupt with Ctrl+C)" while running

	// --- input chrome (TUI) ---
	Placeholder  string // empty input box hint
	QueueRefused string // ! and / cannot be queued mid-turn (gem-agent ADR-0021)
	QueuedPrefix string // prefix before an echoed queued message
	// QueueHandback explains a queued message returning unsent after a
	// failed or interrupted turn (gem-agent ADR-0007).
	QueueHandback string
	// Notices from behind the conversation (design §20.4, §20.6, §20.12).
	// NoticeHeldFmt: held notices wait for the operator's next message
	// (after an interrupted or failed turn); count.
	NoticeHeldFmt string
	// NoticeBoundFmt: notices started the bound's turns since the
	// operator's last message; the bound.
	NoticeBoundFmt string
	// NoticeNeverStarts: [background].notice_turns is 0.
	NoticeNeverStarts string
	// StatusNotice: a turn a notice started is running.
	StatusNotice string
	// StatusClearing: /clear is asking what to do with what runs behind.
	StatusClearing string
	// QuitBusyFmt: alarms or jobs are held; the key that quits.
	QuitBusyFmt string
	// /jobs and /clear with something behind (design §20.10, §20.11).
	JobsNone         string
	JobsAlarmFmt     string // id, time left
	JobsPrevious     string // marks an alarm set in the previous conversation
	JobsUsage        string
	JobsUnavailable  string
	JobsCancelledFmt string // id
	// JobsJobFmt is a background job's line: id, state, lane, command.
	JobsJobFmt          string
	JobsOutputFileFmt   string // path
	JobsLeftBehind      string // follows a path /clear could not move
	JobsPreviousJob     string // marks a job started in the previous conversation
	JobStateRunningFmt  string // time
	JobStateExitedFmt   string // exit status, time
	JobStateSignalFmt   string // signal, time
	JobStateTimedOutFmt string // time
	JobStateStoppedFmt  string // time
	JobStateFailedFmt   string // time
	JobsOutputHeadFmt   string // id, bytes shown, bytes in all
	JobsNoOutputFmt     string // id
	JobsStoppedFmt      string // id
	JobsSweptFmt        string // jobs stopped
	// /title (design §26.4).
	TitleNone          string
	TitleNowFmt        string // title
	TitleSetFmt        string // title
	TitleEmpty         string
	TitleTooLongFmt    string // limit in characters
	TitleAutoFailedFmt string // one of the three reasons below
	TitleFailedError   string
	TitleFailedEmpty   string
	TitleFailedTimeout string
	ClearAskFmt        string // jobs, alarms, held notices
	ClearCancel        string
	ClearContinue      string
	ClearStop          string
	ClearCancelled     string
	Interrupted        string // "(interrupted)" marker
	ErrorPrefix        string // prefix before a turn/shell error
	Bye                string // parting word on quit
	// ConnectionLost ends a turn whose connection the transport's
	// health check gave up on (gem-agent ADR-0100 §3): what happened and the
	// next step, never how it was detected.
	ConnectionLost string

	// --- settings panel (TUI) ---
	SettingsHint            string // key help in the /settings title row
	SettingsTitle           string // panel title
	SettingsMoreAboveFmt    string // "… %d more above" scroll marker
	SettingsMoreBelowFmt    string // "… %d more below" scroll marker
	SettingsImmutable       string // a read-only row was activated
	SettingsTooShort        string // the terminal cannot hold the panel
	SettingsSavedTo         string // label before the policy scope
	SettingsScopeGlobal     string // the global policy file
	SettingsScopeProjectFmt string // the project policy file (%s = project dir)
	SettingsUnavailable     string // /settings in a mode without the panel
	NoOutput                string // a shell command printed nothing

	// --- running-status chrome (TUI, gem-agent ADR-0033) ---
	StatusThinking     string
	StatusCompacting   string
	StatusInterrupting string
	StatusToolWait     string
	StatusRunningFmt   string // %s = tool name
	StatusShellFmt     string // %s = command (clipped)
	// HeartbeatFmt: elapsed, chunk count, seconds since last chunk.
	HeartbeatFmt string
	// StallFmt: seconds with no data on a kind=openai session — the
	// connection may be dead (from lagent 8c9ad65; design §3.3).
	StallFmt string
	// RetryFmt: attempt, max, cause token (429/503/error), wait seconds.
	RetryFmt string
	// ThoughtPrefix marks a live thought-summary line.
	ThoughtPrefix string
	// InterruptStuckWarn: the second Ctrl+C while already
	// interrupting — the next one quits (gem-agent ADR-0034 §3).
	InterruptStuckWarn string
	// AskTitleFmt / AskHint: the ask_user dialog (gem-agent ADR-0036).
	AskTitleFmt string // %s = the model's question
	AskHint     string
	// AskHintStrict: a question whose "yes" writes, answered by the arrows and Enter only.
	AskHintStrict string
	// AskHiddenFmt discloses %d wrapped question lines the box could
	// not show (review round 3 — never answer what you have not read).
	AskHiddenFmt string
	// Round-limit intervention (gem-agent ADR-0040): the dialog question, the
	// review verdict shown as evidence, and the two answers.
	RoundLimitAskFmt        string // %d rounds used, %d hard cap, %s verdict
	RoundLoopAskFmt         string // %s repeated call, %s verdict
	RoundRecentCallsFmt     string // %s = the turn's recent calls, one per line (from lagent)
	RoundVerdictProgressFmt string // %s = reviewer's reason
	RoundVerdictStuckFmt    string // %s = reviewer's reason
	RoundVerdictErrFmt      string // %s = review error
	RoundContinue           string
	RoundStop               string

	// --- /riskbook (gem-agent ADR-0050) ---
	// RiskbookStatusLearning is the running-status line while the
	// summary model drafts.
	RiskbookStatusLearning string
	// running-status line while a /runbook, /ledger or /worker command runs
	StatusSlashWorking string
	WorkerTitle        string
	WorkerHint         string
	WorkerTooShort     string // the worker screen in a terminal of too few rows
	WorkerLoading      string
	WorkerConfirmFmt   string // %s action, %s what
	WorkerUnavailable  string
	WorkerSecRunbooks  string
	WorkerSecLedger    string
	WorkerSecWorker    string
	WorkerEnabled      string
	WorkerDisabled     string
	WorkerActView      string
	WorkerActDisable   string
	WorkerActEnable    string
	WorkerActHistory   string
	WorkerActConfirm   string
	WorkerActApprove   string
	WorkerActReject    string
	WorkerActCancel    string
	WorkerActRetry     string
	WorkerActOverrule  string
	WorkerActPause     string
	WorkerActResume    string
	WorkerActReload    string
	WorkerRowFmt       string // %s state, %s desired, %s next, %s set
	WorkerSetMatches   string
	WorkerTokensFmt    string // %d used, %d limit
	WorkerHeldFmt      string // %s the held calls, "; "-separated
	WorkerUndoneFmt    string // %s the counts, "; "-separated
	WorkerDetailCut    string // the last line of a detail the screen is too short for
	WorkerBreakerFmt   string // %s runbook
	WorkerSetDiffers   string
	WorkerSetUnknown   string
	// RiskbookNoDataFmt: %d sessions scanned, no gate decisions found.
	// Saying how much was read distinguishes "nothing yet" from
	// "nothing looked at".
	RiskbookNoDataFmt string
	// RiskbookScannedFmt: %d sessions, %d gate decisions — drafting.
	RiskbookScannedFmt string
	// RiskbookUnreadableFmt: %d transcripts skipped as unreadable.
	RiskbookUnreadableFmt string
	// RiskbookPartialFmt: the session listing was cut at %d files.
	RiskbookPartialFmt string
	// RiskbookDraftHeader precedes the full draft — everything below it
	// is byte-for-byte what would be stored.
	RiskbookDraftHeader string
	// RiskbookAskSave is the review question; Accept/Discard the answers.
	RiskbookAskSave string
	RiskbookAccept  string
	RiskbookDiscard string
	// RiskbookSavedFmt: %s = the project layer's path.
	RiskbookSavedFmt  string
	RiskbookDiscarded string
	// RiskbookStopped: interrupted or declined; nothing was stored.
	RiskbookStopped string
	// RiskbookProvenanceFmt heads a stored draft: date, sessions,
	// decisions — the document says what it was built from.
	RiskbookProvenanceFmt string
	// RiskbookShowBaseFmt / RiskbookShowProjectFmt head the layers in
	// /riskbook show: %s = path — the path IS the provenance; labels
	// restating what the operator already knows are noise (the
	// status-output-is-not-documentation rule). ShowNoneFmt names where
	// the base would be read from: an empty state is the one place
	// teaching belongs, because it is where the operator actually asks
	// "so what do I do?".
	RiskbookShowBaseFmt    string
	RiskbookShowProjectFmt string
	RiskbookShowNoneFmt    string
	RiskbookReloaded       string
	// RiskbookClearedFmt: %s = the removed project layer's path.
	RiskbookClearedFmt string
	RiskbookClearNone  string
	RiskbookUsage      string

	// --- exit summary (cmd) ---
	// Printed once, on the way out — the last thing in the scrollback
	// answers "how do I get back to this?". Skipped when there was no
	// conversation: a resume hint for an empty session would be wrong.
	// ExitSessionFmt: %s = session id (twice).
	ExitSessionFmt string
	// ExitUsageFmt: rounds, prompt tokens, output tokens.
	ExitUsageFmt string
	// ExitAbandonedFmt: %d = tool calls the gem-agent ADR-0065 floor abandoned
	// that are still running at exit — their effect may land after
	// the process is gone, so the operator hears it.
	ExitAbandonedFmt string
	// ExitFlushing precedes the bounded audit-event flush on the way
	// out (gem-agent ADR-0065 §4): a silent wait reads as a hang.
	ExitFlushing string

	// --- slash command feedback (cmd) ---
	Help    string // the full /help text
	AutoOn  string
	AutoOff string
	// AutoUsage: /auto takes on|off as well as toggling, the same
	// grammar /readonly uses. An ignored argument is how `/auto on`
	// came to toggle instead.
	AutoUsage string
	// /thinking (gem-agent ADR-0098): ThinkingNowFmt takes the level and its
	// source, ThinkingSetFmt the level just set.
	ThinkingNowFmt string
	// ThinkingNowDefault is the bare line when nothing set a level:
	// "default (default)" said nothing about whose default.
	ThinkingNowDefault string
	ThinkingSetFmt     string
	ThinkingUsage      string
	// ReadOnlyOn/Off is the ceiling and ReadOnlyAuto is the watcher —
	// two independent settings, so /readonly prints one line each and
	// the watcher line only when it is armed (gem-agent ADR-0080 §1).
	// They describe the state, not a transition, and
	// only the states that constrain explain themselves: OFF is the
	// default, so "this session may change things" said something
	// obvious in a way that read as a puzzle (operator report).
	// ReadOnlyOn/Off/Auto describe the state, not a transition:
	// /readonly shows the current state as well as setting one, so a
	// transition verb ("…に戻りました") is a lie on the showing path.
	// Operator report, 2026-09-09.
	// The lift question (gem-agent ADR-0080 §4) is a mode change, not a tool
	// approval: its own title, its own consequence line, and only
	// y/n/N, because "allow for this session" and "always allow" are
	// answers to a question nobody asked here.
	CeilingLiftTitle       string
	CeilingLiftConsequence string
	CeilingLiftHint        string
	CeilingShellFmt        string
	// CeilingUnboundedReason explains why a call the ceiling cannot
	// bound is asked about anyway, every time.
	CeilingUnboundedReason string
	CeilingStateFmt        string
	CeilingMemoryFmt       string
	ReadOnlyOn             string
	// ReadOnlyOnUnconfined is the same state under --no-sandbox, where
	// the refusal still reaches the file tools and a write- or
	// operator-declaring shell call but nothing bounds a command that
	// declares the read lane — so the plain sentence would promise what
	// only the lanes can give (independent review).
	ReadOnlyOnUnconfined string
	ReadOnlyOff          string
	ReadOnlyAuto         string
	ReadOnlyUsage        string
	// ReadOnlyAutoOnFmt: %s = the operator's own words that decided it.
	// This one IS a transition, unlike the state lines above, so it
	// reads as one. Cause, change, way back — and nothing else: saying
	// what read-only then prevents repeated what the mode's own name
	// already says (operator report).
	ReadOnlyAutoOnFmt   string
	ReadOnlyAutoOnPlain string
	// CeilingRefusedAgainFmt: %s = the tool. The lift dialog is asked
	// once a turn — a model that keeps trying is not worth re-asking
	// about. But the refusals kept happening with nothing on screen, so
	// in one-shot only the first denial was ever printed and in the TUI
	// the operator watched the model stall for no stated reason
	// (independent review). This is the line the suppressed dialog owes
	// them.
	CeilingRefusedAgainFmt string
	// ArgsRefusedFmt: %s = the tool. The call was shown as it arrived
	// and then not run, because its arguments did not parse; without
	// this line the operator watched the model retry with nothing said
	// (lagent 20d4bae, design §3.2).
	ArgsRefusedFmt string
	// ContextWindowUnknownFmt: a kind=openai server did not answer the
	// context-length lookup; %s = the error. Nothing is assumed for a
	// local model (design B-cmd-22): the gauge and automatic compaction
	// stay off until the key it names is set (from lagent 8c9ad65).
	ContextWindowUnknownFmt string
	// WebLeftOutFmt: a built-in web tool is not registered because its
	// use runs on a profile other than kind=vertex, and the MCP server
	// that stands in is not connected (design §3.3); %s tool, %s use,
	// %q profile, %s kind, %s server. When the server is connected the
	// note is not printed: nothing is left for the operator to do.
	WebLeftOutFmt string
	// RiskReviewFailedFmt: the model tier's judgment failed; said once a
	// session, since a server that rejects the judge's model or level
	// fails every judgment. %v = the error (design B-agent-08, from
	// lagent 8c9ad65).
	RiskReviewFailedFmt string
	// CompactingFmt is said before the summariser call, which with the
	// cold request after it is a silent wait (design B-agent-32, from
	// lagent 8c9ad65). %d = the window share that triggered it.
	CompactingFmt string
	// CompactNoRoomFmt: the share that triggered it, and the share the
	// system prompt and tool definitions take — a compaction that cannot
	// get under the threshold is declined once (design B-agent-28).
	CompactNoRoomFmt string
	// EmptyRetried: the model returned nothing and the same request is
	// sent once more (design B-agent-19; lagent ADR-0007).
	EmptyRetried     string
	HistoryCleared   string
	NothingToCompact string
	// CompactedFmt reports a /compact: messages summarised, kept.
	CompactedFmt string

	// The notices the agent writes mid-turn. They were English-only
	// until v0.72.0 — the same compaction printed Japanese when the
	// operator asked for it and English when the runtime decided — and
	// they belong here by §3's own reading: a sentence carrying the
	// operator's next command is chrome, whatever wrote it.
	//
	// AutoCompactedFmt: window %, messages summarised, kept verbatim.
	AutoCompactedFmt string
	// CompactNothingFmt: window %, with nothing safe to summarise.
	CompactNothingFmt string
	// CompactFailedFmt: the cause.
	CompactFailedFmt string
	// CompactOffSuffix is appended to CompactFailedFmt once automatic
	// compaction gives up for the session.
	CompactOffSuffix string
	// TranscriptFailedFmt: the cause. What reached the disk still
	// resumes; what follows the failure does not.
	TranscriptFailedFmt string
	// FilterRetryFmt: the provider's block reason; one retry follows.
	FilterRetryFmt string
	// TruncatedFmt: why generation stopped early.
	TruncatedFmt string
	// RemoteFaultFmt: server, tool, identical failures in a row.
	RemoteFaultFmt string
	// RoundLimitContinuedFmt / RoundLoopContinuedFmt: the progress
	// review extended the turn without asking. Two strings, not one:
	// the round limit and the loop guard are different events, and a
	// loop waved through announced as a round count told the operator
	// nothing about the repeat that triggered it. Neither names the
	// hard cap — it is not the number that stops them next, and
	// "round 20 of 200" read as 180 rounds of headroom when the next
	// check was at 30.
	RoundLimitContinuedFmt string // %d = the limit that fired
	RoundLoopContinuedFmt  string // %s = the repeated call
	// PromptHookAttachedFmt: bytes a prompt hook attached as data. It
	// reaches the operator through onNotice rather than notify, which
	// is how a sweep that grepped for notify missed it.
	PromptHookAttachedFmt string
	// UnknownCommandFmt: %s = the input that matched no command.
	UnknownCommandFmt string
	MCPNone           string // /mcp with nothing connected
	// On-request advertisement (gem-agent ADR-0083): /mcp load's answers and the
	// withheld line of /mcp's listing.
	MCPAllAdvertised string // /mcp load under [mcp].advertise = "all"
	MCPLoadedFmt     string // %s = server name
	MCPWithheldFmt   string // %s = tool name, %s = the librarian's reason
	// Integration reload results (gem-agent ADR-0039).
	MCPDisabled       string // /mcp reload while [mcp].enabled=false / --mcp off
	MCPReloadedFmt    string // fmt: servers (int), tools (int)
	SkillsReloadedFmt string // fmt: skill count (int)

	// --- startup safety (gem-agent ADR-0023, cmd) ---
	// TrustHeaderFmt opens the first-run prompt: project dir.
	TrustHeaderFmt string
	// TrustItem*Fmt describe what the project provides, naming what
	// each item implies (a server entry is a child process).
	TrustItemInstructionsFmt string // %s = file names
	TrustItemMCPFmt          string // %d = server count
	TrustItemSkillsFmt       string // %d = skill count
	TrustQuestion            string // the [y/N] question
	// Content pins (gem-agent ADR-0074).
	PinRecordedFmt         string // %d = files recorded, %s = their names
	PinNonePending         string // no pins yet, non-interactive: loaded as before
	PinChangeFmt           string // %s name, %s kind (PinKindChanged/PinKindAdded), %s size — one described change
	PinKindChanged         string // the kind word of a changed file
	PinKindAdded           string // the kind word of a new file
	PinChangedFmt          string // %s = PinChangeFmt result; the prompt line
	PinQuestion            string // the [y/N] question for one changed file
	PinNotLoadedFmt        string // %s = PinChangeFmt result — not loaded
	PinAcceptedFmt         string // %s = name
	PinRemovedFmt          string // %s = name — gone since trusted; pin kept
	PinPendingFmt          string // %s = PinChangeFmt results after an operator command
	PinStaleWriteFmt       string // %s = name — had drifted before the approved write; not re-pinned
	PersistentSinceLastFmt string // %s = comma list — changed since the previous session
	PersistentSessionFmt   string // %s = comma list — added/changed by this session
	// The same for an added write directory (gem-agent ADR-0099 §10): the first %s
	// is the directory, the second the comma list.
	AddedPersistentSinceLastFmt string
	AddedPersistentSessionFmt   string
	AddedPersistentCutFmt       string // %d = the walk's cap, %s = the directory
	AddedSkippedFmt             string // %s = the configured list, the path and why it does not apply
	// A directory added during the session (gem-agent ADR-0099 §11, §12): the
	// operator's /add-dir, /read-dir and /dirs, and the model's approved
	// request. Each says what changed, or why nothing did and what to type.
	GrantNotFoundFmt   string // %s = the path
	GrantCannotOpenFmt string // %s = the path, %v = why
	// GrantLinkFmt: the typed path, its real path, the command, the real
	// path again — the line to type.
	GrantLinkFmt        string
	GrantCoveredFmt     string // %s = the path, %s = the root, %s = its level
	GrantChangedFmt     string // %s = the path, %s = what it is now
	GrantNotAddedFmt    string // %s = the path, %v = why
	GrantStateFmt       string // %s = the path — the sandbox would not set up as it is
	GrantAddedFmt       string // %s = the path, %s = its level
	GrantAbsorbedFmt    string // %s = an added directory now inside the new one
	GrantUnconfined     string // appended: shell commands still ask
	GrantThisProcessFmt string // appended to a typed one; %s = the flag to keep it
	AccessWrite         string
	AccessRead          string
	DirsProjectFmt      string // %s = the project, %s = AccessWrite
	DirsWorkFmt         string // %s = the work directory, %s = AccessWrite
	DirsAddedFmt        string // %s = the directory, %s = its level, %s = where it came from
	DirsNone            string
	SourceFlag          string
	SourceConfig        string
	SourceSlash         string
	SourceRequest       string
	// TrustDeclinedFmt is the banner note after declining: policy path.
	TrustDeclinedFmt string
	TrustUndecided   string // non-interactive, undecided: ran bare
	// Broad-root gate (gem-agent ADR-0023 §1). Reasons name what projectDir is.
	ReasonFSRoot        string
	ReasonHome          string
	ReasonHomeAncestor  string
	BroadRootPromptFmt  string // %s dir, %s reason
	BroadRootRefusedFmt string // non-interactive refusal: %s dir, %s reason
	BroadRootAbortFmt   string // declined: %s dir

	// --- moving a conversation to another model (nagent design §30) ---
	SwitchNewDestsFmt         string // %s model settings file
	SwitchDestLineFmt         string // %s uses, %s destination
	SwitchDestVertexFmt       string // %s project, %s location
	SwitchDestBucketFmt       string // %s bucket, %s project
	SwitchDestOpenAIFmt       string // %s origin
	ResumeSwitchPrompt        string
	ResumeSwitchAbortFmt      string // %s session, %s the model settings file it was on
	ResumeSwitchAbortBareFmt  string // %s session
	ResumeSwitchRefusedFmt    string // %s session, %s destinations
	ResumeModelChangedFmt     string // %s session, %s now, %s before
	ResumeNoRoomFmt           string // %d estimate, %s model, %d window
	ResumeCannotFitFmt        string // %s model, %d window, %d percent
	ModelSwitchInterruptedFmt string // %s model settings file still in use
	ModelShowFmt              string // %s name, %s path
	ModelAvailableFmt         string // %s names
	ModelUsage                string
	ModelSameFmt              string // %s name
	ModelSwitchQuestion       string
	ModelSwitchNo             string
	ModelSwitchYes            string
	ModelSwitchDeclinedFmt    string // %s model settings file in use
	ModelRefusedOffFmt        string // %d estimate, %s model, %d window
	ModelRefusedCannotFmt     string // %s model, %d window, %d percent
	ModelRefusedRecentFmt     string // %d estimate, %s model, %d window
	ResumeRecentFmt           string // %d estimate, %s model, %d window
	ModelSwitchedFmt          string // %s name
	ModelWindowUnknownFmt     string // %s model
	ModelToolsGoneFmt         string // %s names
	ModelToolsAddedFmt        string // %s names
	ModelThinkingResetFmt     string // %s use, %s before, %s now
	ModelSwitchFailedFmt      string // %v error

	// --- runbooks (nagent design §12.5) ---
	RbHeadFmt            string // %s name, %s kind, %s description
	RbKindDiscovery      string
	RbKindTask           string
	RbKindIdle           string
	RbNew                string
	RbChanging           string
	RbEnabling           string
	RbRestoring          string
	RbWhen               string
	RbWhere              string
	RbCan                string
	RbCannot             string
	RbFeeds              string
	RbLimits             string
	RbDone               string
	RbBody               string
	RbDiff               string
	RbSummary            string
	RbCronFmt            string // %s words, %s expression
	RbCronOther          string
	RbEveryMinutesFmt    string // %d minutes
	RbEveryHourFmt       string // %d minute
	RbEveryDayFmt        string // %s time
	RbWeekdaysFmt        string // %s days, %s time
	RbWeekdays           string // Sunday to Saturday, comma-separated
	RbListSep            string
	RbEveryFmt           string // %s interval
	RbIdleFmt            string // %s idle time
	RbLedger             string
	RbLedgerAndFmt       string // %s timed
	RbNoCatchUp          string
	RbExternalFmt        string // %s minimum interval
	RbOrFmt              string // %s timed, %s external
	RbInputs             string
	RbInputFmt           string // %s name, %s type, %s required or optional, %s description
	RbInputTextFmt       string // %d bytes
	RbInputRequired      string
	RbInputOptional      string
	RbInputNone          string
	RbInputTextWarnFmt   string // %s the text inputs
	RbCallLineFmt        string // %s the command line
	RbProjectFmt         string // %s project
	RbWriteDirsFmt       string // %s dirs
	RbReadDirsFmt        string // %s dirs
	RbCanReadProject     string
	RbCanEditProject     string
	RbCanRunReadCommands string
	RbCanRunCommands     string
	RbCanSearchWeb       string
	RbCanFetchWeb        string
	RbCanUseSkills       string
	RbOtherToolsFmt      string // %s tools
	RbMCPFmt             string // %s server, %s function
	RbMCPAllFmt          string // %s server
	RbMCPWhereGlobalFmt  string // %s command
	RbMCPWhereProjectFmt string // %s command
	RbMCPUndefined       string
	RbMCPDescFmt         string // %s description
	RbMCPDiffers         string
	RbFilesYes           string
	RbFilesNo            string
	RbNetYes             string
	RbNetNo              string
	RbShellFmt           string // %s lane
	RbShellNo            string
	RbNoOtherMCP         string
	RbDiscoveryRO        string
	RbFeedFmt            string // %s runbook, %s power
	// RbOthersChanged heads the tasks a change unconfirms;
	// RbFeedUnconfirmsFmt is one of them (design §28.8, §28.17). %s
	// name, %s name.
	RbOthersChanged      string
	RbFeedUnconfirmsFmt  string
	RbPowerShortFmt      string // %s can, %s cannot
	RbCanShortFmt        string // %s list
	RbCannotShortFmt     string // %s list
	RbRunLimitsFmt       string // %s awake, %d turns, %d attempts, %d tokens
	RbDailyFmt           string // %d tokens, %d runs
	RbTaskWaitsForTokens string
	RbNeverStartsFmt     string // %d tokens_per_run, %d daily_tokens
	RbNeverStartsNameFmt string // %s runbook, %d tokens_per_run, %d daily_tokens
	RbFingerprintFmt     string // %s fingerprint head
	// The model set and where data goes (nagent design §14.7).
	RbModels              string
	RbModelSetFmt         string // %s set name
	RbModelSetDefault     string
	RbUseFmt              string // %s use, %s profile, %s kind, %s model, %s thinking, %s destination
	RbUseMain             string
	RbUseRisk             string
	RbUseSummary          string
	RbUseLibrarian        string
	RbThinkingDefault     string
	RbDestVertexFmt       string // %s project, %s location
	RbDestBucketFmt       string // %s bucket
	RbDestOpenAIFmt       string // %s origin
	RbRiskOpenAI          string
	RbIntake              string
	RbIntakeQueuesNote    string
	RbIntakeDefaultFmt    string // %s set, %s model, %s thinking, %s destination
	RbIntakeOwnFmt        string // %s perspective, %s set, %s model, %s destination
	RbIntakeAddedFmt      string // %d added perspectives
	RbIntakeSends         string
	RbIntakeQueue         string
	RbIntakeOperator      string
	RbIntakeNoThinkingFmt string // %s perspectives
	RbWebUnavailableFmt   string // %s tool, %s use
	RbModelsShortFmt      string // %s set, %s destinations
	RbModelsUnknown       string
	// Confirming a runbook (nagent design §14.13).
	RbConfirming            string
	RbNeverConfirmed        string
	RbNeverConfirmedTask    string
	RbChangedSinceFmt       string // %s date
	RbChangeFormat          string
	RbChangeModelSetFmt     string // %s was, %s now
	RbChangeDestFmt         string // %s use, %s was, %s now
	RbChangeTools           string
	RbChangeLane            string
	RbChangeMCPFmt          string // %s server
	RbChangeIntakeFmt       string // %s perspective, %s was, %s now
	RbChangeInputFmt        string // %s input, %s was, %s now
	RbChangeBody            string
	RbChangeHead            string
	RbChangeCallFmt         string
	RbChangeCallOff         string
	RbChangeCallIntervalFmt string
	RbChangeRest            string
	RbChangeFile            string
	RbYesConfirms           string
	RbConfirmHintFmt        string // %s name
	RbConfirmTaskHintFmt    string // %s name
	RbAskConfirm            string
	RbDontConfirm           string
	RbConfirmIt             string
	RbAlreadyConfirmedFmt   string // %s name
	RbConfirmDisabledFmt    string // %s name, %s name
	RbNothingToConfirm      string
	RbUnconfirmedMark       string
	RbUnconfirmedTaskMark   string
	RbUnconfirmedCountFmt   string // %d count
	RbDisabledMark          string
	RbRemoveFmt             string // %s name, %s name
	RbDisableFmt            string // %s name
	RbBudgetFmt             string // %s before, %s after
	RbBudgetKeeps           string
	RbBudgetRewrites        string
	RbBudgetValFmt          string // %d tokens, %d runs
	RbNone                  string
	RbAskSave               string
	RbAskChange             string
	RbDontSave              string
	RbSave                  string
	RbDontChange            string
	RbChangeIt              string
	RbNotChanged            string
	RbNotWrittenFmt         string // %v reason
	RbWrittenFmt            string // %s what, %s fingerprint
	RbInEffect              string
	RbNotInEffectFmt        string // %s reason
	RbSetName               string
	RbAsItIs                string
	RbNotAtTerminal         string
	RbUsage                 string
	// RbNewUsage and RbNewNoDesk answer /runbook new (design §28.6).
	RbNewUsage                string
	RbNewNoDesk               string
	LedgerUsage               string
	LedgerRejectedByIntakeFmt string // %s id, %s reason
	LedgerAskOverrule         string
	LedgerDontOverrule        string
	LedgerOverrule            string
	WorkerUsage               string
	RbOtherConfigFmt          string // %s config, %s its set, %s the worker's set
	RbNoSetFmt                string // %s dir
	RbSetInvalidFmt           string // %s dir
	RbSetFmt                  string // %s dir, %d runbooks, %d tokens, %d runs
	RbListLineFmt             string // %s name, %s kind, %s model set, %s when, %s fingerprint, %s state
	RbNoDraftFmt              string // %d number
	RbNoRunbookFmt            string // %s name
	RbNoDrafts                string
	RbDraftLineFmt            string // %d number, %s name, %d bytes
	RbNoHistoryFmt            string // %s name
	RbHistoryLineFmt          string // %d number, %s time, %s version
	RbRestoreHintFmt          string // %s name
	RbRestoringFmt            string // %d number, %s version, %s name

	// --- the worker's notifications (design §16.4) ---
	NotifyTitle                   string
	NotifyBreakerFmt              string // %s runbook, %s reason
	NotifyBudgetTokens            string
	NotifyBudgetRuns              string
	NotifyBudgetIntake            string
	NotifyIntakeRejectedFmt       string // %s id, %s runbook
	NotifyEvaluatorUnavailableFmt string // %s id, %s runbook
	NotifyFailedFmt               string // %s id, %s runbook, %s reason
	NotifyNeverStartsFmt          string // %s id, %s runbook
	NotifyNextNeverStartsFmt      string // %s id
	NotifyMoreFmt                 string // %d how many more
	NotifyNextBreaker             string
	NotifyNextBudget              string
	NotifyNextBudgetIntake        string
	NotifyNextShowFmt             string // %s id
	NotifyTest                    string
}

// BroadReason maps a broadRoot key ("root", "home", "home-ancestor")
// to its localized description.
func (m *Messages) BroadReason(key string) string {
	switch key {
	case "root":
		return m.ReasonFSRoot
	case "home":
		return m.ReasonHome
	case "home-ancestor":
		return m.ReasonHomeAncestor
	}
	return key
}

var en = Messages{
	ApprovalTitleFmt:          "approval required: %s",
	ApproveAllow:              "allow (y)",
	ApproveDeny:               "deny (n)",
	ApproveDenyReason:         "deny with reason (N)",
	ApproveAlways:             "allow this session (a)",
	ApprovePersist:            "allow permanently (p)",
	ApprovalScrollFmt:         "⚠ lines %d–%d of %d (+%d hidden) · ↑↓ PgUp PgDn Home End",
	ApprovalCutFmt:            "⚠ too long to show in full: %d bytes are left out, marked in the text",
	ApprovalHint:              "←→/Tab select · Enter confirm · y/n/N/a/p direct · Esc denies",
	ApprovalHintNoStanding:    "←→/Tab select · Enter confirm · y/n/N direct · Esc denies",
	ApprovalReasonPrompt:      "deny reason:",
	ApprovalReasonPlaceholder: "why this call should not run, or what to do instead…",
	ApprovalReasonHint:        "Enter send · empty Enter denies without a reason · Esc back",
	ApprovalHiddenFmt:         "⚠ +%d lines do not fit — do not approve what you have not read: enlarge the terminal, or deny and inspect it",
	PurposePrefix:             "↪ ",
	PurposeNone:               "(no purpose declared)",
	VerdictApproved:           "approved",
	VerdictDenied:             "denied",
	VerdictDeniedReasonFmt:    "denied — reason: %s",
	VerdictAlways:             "approved (always this session)",
	VerdictPersist:            "approved (and this tool will not ask again)",
	AutoApprovedFmt:           "  ↳ auto-approved (%s): %s",
	CtrlCHint:                 "  (Ctrl+C interrupts)",

	Placeholder:         "message…  Enter send · Ctrl+J newline · /help · !shell",
	QueueRefused:        "⚠ ! and / commands cannot run mid-turn (except /jobs) — interrupt with Ctrl+C first (your input is preserved)",
	QueuedPrefix:        "⏎ queued: ",
	QueueHandback:       "⚠ the queued message was not sent — the turn did not finish. It is back in the input box; Enter sends it",
	NoticeHeldFmt:       "◇ %d notice(s) held — they go to the model with your next message",
	NoticeBoundFmt:      "◇ notices have started %d turns since your last message, the limit ([background].notice_turns) — held ones go with your next message",
	NoticeNeverStarts:   "◇ held — notices go with your next message ([background].notice_turns = 0)",
	StatusNotice:        "answering a notice…",
	StatusClearing:      "deciding what happens to alarms…",
	QuitBusyFmt:         "⚠ alarms or background jobs are held — press %s again within 3 seconds to stop them and quit",
	JobsNone:            "no alarms or background jobs",
	JobsAlarmFmt:        "%s  alarm, fires in %s",
	JobsPrevious:        " (set in the previous conversation)",
	JobsUsage:           "usage: /jobs | output <id> | stop <id>",
	JobsUnavailable:     "/jobs is available in the TUI only: alarms and background jobs are not offered here",
	JobsCancelledFmt:    "alarm %s cancelled — the model hears of it with the next turn",
	JobsJobFmt:          "%s  %s  [%s] %s",
	JobsOutputFileFmt:   "    output: %s",
	JobsLeftBehind:      " (left in the previous conversation's work directory)",
	JobsPreviousJob:     " (started in the previous conversation)",
	JobStateRunningFmt:  "running %s",
	JobStateExitedFmt:   "exited %d after %s",
	JobStateSignalFmt:   "ended by signal %s after %s",
	JobStateTimedOutFmt: "timed out after %s",
	JobStateStoppedFmt:  "stopped after %s",
	JobStateFailedFmt:   "failed inside nagent after %s",
	JobsOutputHeadFmt:   "%s — the last %d of %d bytes:",
	JobsNoOutputFmt:     "%s has printed nothing yet",
	JobsStoppedFmt:      "background job %s stopped — the model hears of it with the next turn",
	JobsSweptFmt:        "stopped %d background job(s) left running by a nagent that ended without cleaning up",
	TitleNone:           "this session has no title — /title <text> sets one",
	TitleNowFmt:         "title: %s",
	TitleSetFmt:         "title set: %s",
	TitleEmpty:          "the title is empty — /title <text> sets one",
	TitleTooLongFmt:     "the title is too long: at most %d characters",
	TitleAutoFailedFmt:  "the automatic title was not set in this run: %s",
	TitleFailedError:    "the model call failed",
	TitleFailedEmpty:    "the model returned no title",
	TitleFailedTimeout:  "the model did not answer in time",
	ClearAskFmt:         "%d background job(s) running, %d alarm(s) set, %d notice(s) held. /clear starts a new conversation and reconnects the MCP servers — an asynchronous job an alarm waits for may be lost; kept jobs' output files move to the new conversation's work directory. What happens to them?",
	ClearCancel:         "cancel (keep this conversation)",
	ClearContinue:       "keep them (their notices reach the new conversation)",
	ClearStop:           "stop them, then clear",
	ClearCancelled:      "/clear cancelled — the conversation is kept",
	Interrupted:         "(interrupted)",
	ErrorPrefix:         "✗ error: ",
	ConnectionLost:      "the connection to Vertex AI was lost — send a message to continue from here",
	Bye:                 "bye",

	SettingsHint:            "  ↑↓ select · ←→ change · Enter open/close a server · s scope · Esc close",
	SettingsTitle:           "settings",
	SettingsMoreAboveFmt:    "  … %d more above",
	SettingsMoreBelowFmt:    "  … %d more below",
	SettingsImmutable:       "this setting cannot change mid-session — edit the config file and restart",
	SettingsTooShort:        "  terminal too short — resize, or edit the config file directly",
	SettingsSavedTo:         "  policy changes are saved to: ",
	SettingsScopeGlobal:     "global (~/.config/nagent/policy.toml)",
	SettingsScopeProjectFmt: "this project only — %s",
	SettingsUnavailable:     "✗ settings are unavailable in this mode — edit ~/.config/nagent/config.toml",
	NoOutput:                "(no output)",

	StatusThinking:          "thinking…",
	StatusCompacting:        "compacting the conversation…",
	StatusInterrupting:      "interrupting…",
	StatusToolWait:          "waiting for the tool…",
	StatusRunningFmt:        "running %s",
	StatusShellFmt:          "shell: %s",
	HeartbeatFmt:            "%s · %d chunks · last %ds",
	StallFmt:                "no data for %ds — the stream may be stalled",
	RetryFmt:                "retry %d/%d (%s) — waiting %ds",
	ThoughtPrefix:           "✦ ",
	InterruptStuckWarn:      "⚠ tool ignores cancel — one more Ctrl+C quits nagent (the session is saved)",
	AskTitleFmt:             "question: %s",
	AskHint:                 "←→/Tab select · 1-9 pick directly · Enter confirm · Esc declines",
	AskHintStrict:           "←→/Tab select · Enter confirm · Esc declines",
	AskHiddenFmt:            "⚠ +%d lines hidden — enlarge the terminal, or Esc to decline (the model can re-ask briefly)",
	RoundLimitAskFmt:        "round limit reached: the model has used %d rounds on this turn (%d at most, however often it is extended) — %s. Continue?",
	RoundLoopAskFmt:         "possible loop: the same call keeps repeating (%s) — %s. Continue?",
	RoundRecentCallsFmt:     "\nrecent calls:\n  %s\n",
	RoundVerdictProgressFmt: "progress review: progressing (%s)",
	RoundVerdictStuckFmt:    "progress review: possibly stuck (%s)",
	RoundVerdictErrFmt:      "progress review unavailable (%s)",
	RoundContinue:           "continue",
	RoundStop:               "stop here",

	RiskbookStatusLearning: "drafting project risk rules from your decision record…",
	StatusSlashWorking:     "working on the runbook set…",
	WorkerTitle:            "Worker",
	WorkerHint:             "  ↑↓ move · the row's key acts · Esc closes",
	WorkerTooShort:         "  terminal too short — enlarge it, or run `nagent worker status` in a shell",
	WorkerLoading:          "loading…",
	WorkerConfirmFmt:       "%s %s? y = yes, any other key = no",
	WorkerUnavailable:      "the worker screen is not available in this session — run `nagent worker status` in a shell",
	WorkerSecRunbooks:      "Runbooks",
	WorkerSecLedger:        "Ledger",
	WorkerSecWorker:        "Worker",
	WorkerEnabled:          "enabled",
	WorkerDisabled:         "disabled",
	WorkerActView:          "view",
	WorkerActDisable:       "disable",
	WorkerActEnable:        "enable",
	WorkerActHistory:       "earlier versions",
	WorkerActConfirm:       "confirm",
	WorkerActApprove:       "approve",
	WorkerActReject:        "reject",
	WorkerActCancel:        "cancel",
	WorkerActRetry:         "retry",
	WorkerActOverrule:      "overturn",
	WorkerActPause:         "pause",
	WorkerActResume:        "resume",
	WorkerActReload:        "reload",
	WorkerRowFmt:           "%s · asked to be %s · next %s · %s",
	WorkerSetMatches:       "runs the set on disk",
	WorkerTokensFmt:        "%d/%d tokens today",
	WorkerHeldFmt:          "calls held: %s",
	WorkerDetailCut:        "… more in nagent worker runbooks and status",
	WorkerUndoneFmt:        "calls with inputs not done in the last 24 hours: %s",
	WorkerBreakerFmt:       "BREAKER tripped on %s — u resumes",
	WorkerSetDiffers:       "runs another set than the one on disk (reload, or see why it did not)",
	WorkerSetUnknown:       "which set it runs is not known (the worker is not running, or the set does not load)",
	RiskbookNoDataFmt:      "read %d sessions — no gate decisions recorded yet. The rulebook learns from your own answers at the approval gate; you can also write ~/.config/nagent/risk-rules.md by hand.",
	RiskbookScannedFmt:     "read %d sessions / %d gate decisions — drafting…",
	RiskbookUnreadableFmt:  "%d sessions could not be read and were skipped",
	RiskbookPartialFmt:     "more than %d sessions — only the first were scanned",
	RiskbookDraftHeader:    "proposed project risk rules — review every line; this exact text is what would be stored:",
	RiskbookAskSave:        "Save these project risk rules? They will inform every auto-approve risk review in this project.",
	RiskbookAccept:         "save",
	RiskbookDiscard:        "discard",
	RiskbookSavedFmt:       "saved to %s — in force now",
	RiskbookDiscarded:      "discarded — nothing was stored",
	RiskbookStopped:        "stopped — nothing was stored",
	RiskbookProvenanceFmt:  "(learned %s from %d sessions / %d gate decisions — operator-reviewed)",
	RiskbookShowBaseFmt:    "base rules — %s:",
	RiskbookShowProjectFmt: "project rules — %s:",
	RiskbookShowNoneFmt:    "no risk rules in force. Write %s by hand, or run /riskbook learn to draft project rules from your decision record.",
	RiskbookReloaded:       "risk rules reloaded from disk",
	RiskbookClearedFmt:     "project risk rules removed (%s)",
	RiskbookClearNone:      "no project risk rules to remove",
	RiskbookUsage:          "usage: /riskbook [show|learn|reload|clear]",
	ExitSessionFmt:         "session %s — resume: nagent -c (or --resume %s)",
	ExitUsageFmt:           "%d rounds · prompt %s · output %s",
	ExitAbandonedFmt:       "%d abandoned tool call(s) still running — an effect may still land after this exit; check the outcome",
	ExitFlushing:           "sending audit events… (up to 3s)",

	Help: `commands:
  /help      show this help
  /tools     list tools and each one's current approval gate
  /mcp       list connected MCP servers (/mcp reload reconnects · /mcp load <server> loads one)
  /auto      auto-approve: on|off, or bare to toggle (shift+tab too)
  /readonly  read-only: on|off · auto on|off arms the watcher · bare shows both
  /thinking  thinking level for this session: minimal|low|medium|high|xhigh|default · bare shows it
  /model     the model settings file in use · /model <name> moves the conversation to another
  /add-dir <path>   add a directory outside the project, written like the project (this process only)
  /read-dir <path>  add a directory outside the project, read only (this process only)
  /dirs      list the project, the work directory and the added directories
  /compact   summarise the older part of the conversation
  /settings  view and edit settings, with provenance
  /riskbook  view the risk rules; /riskbook learn drafts them from your answers
  /runbook   the worker's runbooks: list, show, save a draft, disable, enable, remove, history, restore, budget
  /runbook new <job>  have the model draft a runbook for a job (TUI); you save it
  /ledger    the worker's ledger: list, show, approve, reject, cancel, retry
  /worker    the worker's state (in the TUI, its screen); /worker pause|resume|reload
  /jobs      alarms the model set (TUI): /jobs stop <id> cancels one; runs mid-turn too
  /show <path>   draw an image in this terminal (the model uses show_image for the same thing)
  /usage     token statement for this session
  /memory    list persisted memories
  /remember [global] <name> <fact>   save a memory (project scope unless global)
  /forget [global] <name>            remove a memory
  /skills    list installed skills (/skills reload re-discovers)
  /skill <name> [args]   invoke a skill directly
  /title     show this session's title; /title <text> sets it
  /version   version and platform
  /clear     reset the conversation
  /quit      exit (/exit and Ctrl+D too)

attach:
  @<path>      a project file or directory (Tab completes)
  @<image>     images may also use absolute or ~ paths (@~/Desktop/shot.png)
  @clipboard   the clipboard image

shell:
  !<command>   run directly — sandboxed, no approval, output shared with the model

keys:
  Enter send · up/down history · Ctrl+C interrupt/clear · Ctrl+D quit
  Ctrl+J or a trailing \ inserts a newline; a multi-line paste stays one message
  typing during a turn queues the text (! and / cannot be queued)
  approval dialog: arrows/Tab select · Enter confirm · y/n/N/a/p direct (N = deny with a reason)
`,
	AutoOn:                  "auto-approve: ON — safe changes run unattended; risky ones still ask\n",
	AutoOff:                 "auto-approve: OFF — every change asks\n",
	AutoUsage:               "usage: /auto on|off (no argument toggles)\n",
	ThinkingNowFmt:          "thinking level: %s (%s)\n",
	ThinkingNowDefault:      "thinking level: default (the model's own)\n",
	ThinkingSetFmt:          "thinking level: %s — from the next request, this session only\n",
	ThinkingUsage:           "usage: /thinking minimal|low|medium|high|xhigh|default, and none or max on a kind=openai profile (no argument shows the level; default is the model's own)\n",
	CeilingLiftTitle:        "Lift read-only?",
	CeilingLiftConsequence:  "Yes lifts read-only for the rest of this session.",
	CeilingLiftHint:         "←→/Tab to choose · Enter to answer · y/n/N direct · Esc refuses",
	CeilingShellFmt:         "this session is capped at the %s lane, and the command declared %s",
	CeilingUnboundedReason:  "read-only is on, and read-only cannot restrict this tool, which runs on another server — so your answer covers this call only, and every later call is asked about too",
	CeilingStateFmt:         "this session is capped at the %s lane, and this tool changes state outside the session scratch",
	CeilingMemoryFmt:        "this session is capped at the %s lane, and a memory write changes what every later session trusts",
	ReadOnlyOn:              "read-only mode: ON — nothing outside the session scratch changes; /readonly off lifts it\n",
	ReadOnlyOnUnconfined:    "read-only mode: ON — but the sandbox is off, so a shell command declaring the read lane is bounded by nothing; /readonly off lifts the rest\n",
	ReadOnlyOff:             "read-only mode: OFF\n",
	ReadOnlyAuto:            "auto read-only: ON — it turns read-only on by itself when you ask for a read-only session\n",
	ReadOnlyUsage:           "usage: /readonly on|off (the ceiling) · /readonly auto on|off (the watcher) · no argument shows both\n",
	ReadOnlyAutoOnFmt:       "You asked for %q, so this session is now read-only. /readonly off lifts it",
	ReadOnlyAutoOnPlain:     "This reads as a read-only session, so it is now read-only. /readonly off lifts it",
	CeilingRefusedAgainFmt:  "%s refused: read-only is still on. You declined to lift it this turn, so this one was not asked; /readonly off lifts it",
	ArgsRefusedFmt:          "%s was not run: the model's arguments were not a JSON object. The model was told why",
	ContextWindowUnknownFmt: "context window unknown (%v) — if the server cannot be reached, start it first; otherwise set context_window in [model.main] to show the gauge and compact automatically",
	WebLeftOutFmt:           "%s is not registered: it runs on %s's profile %q, which is kind=%s, and only a kind=vertex profile has it. Connect the %s MCP server to stand in",
	RiskReviewFailedFmt:     "risk evaluation failed, so the calls it would have judged are asked about (check [model.risk]: its backend, name and thinking): %v",
	CompactingFmt:           "context is heading for %d%% of the window — summarising the older part of the conversation (the next request re-reads the rest and may take a while)",
	CompactNoRoomFmt:        "context is heading for %d%% of the window, and summarising cannot bring it under the threshold: the system prompt and tool definitions alone take about %d%%, and the recent messages are kept verbatim — /clear starts a fresh conversation",
	EmptyRetried:            "the model returned an empty response — sending the same request again",
	HistoryCleared:          "history cleared — the next message starts a fresh conversation\n",
	NothingToCompact:        "nothing to compact yet — the conversation is still short",
	CompactedFmt:            "compacted %d earlier messages into a summary; %d kept verbatim. Detail from the summarised part is now second-hand",

	AutoCompactedFmt:       "context reached %d%% of the window — compacted %d earlier messages into a summary; %d kept verbatim. Detail from the summarised part is now second-hand",
	CompactNothingFmt:      "context is at %d%% of the window and nothing can be summarised yet — /clear starts a fresh conversation",
	CompactFailedFmt:       "context compaction failed: %s",
	CompactOffSuffix:       " — automatic compaction is off for this session; /compact retries by hand",
	TranscriptFailedFmt:    "session transcript write failed (%s) — recording stopped, so this session can no longer be resumed in full; restart nagent to record again",
	FilterRetryFmt:         "the provider's content filter blocked the response (%s) — retrying once",
	TruncatedFmt:           "the response was cut off mid-generation (%s) — ask for the rest, or narrow the request",
	RemoteFaultFmt:         "MCP server %q: %s failed %d times in a row with the same error — /mcp reload, or fix the server",
	RoundLimitContinuedFmt: "round limit reached at %d rounds — the progress review continued the turn",
	RoundLoopContinuedFmt:  "the same call repeated (%s) — the progress review continued the turn",
	PromptHookAttachedFmt:  "user_prompt_submit hook attached %d bytes of context as data",
	UnknownCommandFmt:      "unknown command %q — /help lists commands\n",
	MCPNone:                "no MCP servers connected — define them in ~/.config/nagent/mcp.json (global) or the project's .mcp.json (project; wins name collisions)\n",
	MCPAllAdvertised:       "every MCP tool is already in the model's tool list ([mcp].advertise = \"all\") — nothing to load\n",
	MCPLoadedFmt:           "%s loaded — the model can call its tools through mcp_call from the next turn\n",
	MCPWithheldFmt:         "  withheld: %s — %s (/mcp load <server> overrides)\n",
	MCPDisabled:            "MCP is disabled for this session ([mcp].enabled=false or --mcp off) — restart to enable it\n",
	MCPReloadedFmt:         "mcp reloaded: %d server(s), %d tool(s)\n",
	SkillsReloadedFmt:      "skills reloaded: %d found\n",

	TrustHeaderFmt:              "\nnew project: %s\nthis project provides:\n",
	TrustItemInstructionsFmt:    "%s (loaded as your instructions)",
	TrustItemMCPFmt:             ".mcp.json (%d server(s) — will be started)",
	TrustItemSkillsFmt:          ".claude/skills/ (%d skill(s) — loaded as your instructions)",
	TrustQuestion:               "trust this project? These files will be treated as YOUR instructions and its MCP servers will run. [y/N]: ",
	PinRecordedFmt:              "project trust: %d file(s) recorded as trusted: %s",
	PinNonePending:              "project trust: no trusted files recorded yet — start interactively once, or run `nagent trust --accept`",
	PinChangeFmt:                "%s %s %s",
	PinKindChanged:              "changed",
	PinKindAdded:                "added",
	PinChangedFmt:               "\n%s since you trusted it.",
	PinQuestion:                 "trust the new content? [y/N]: ",
	PinNotLoadedFmt:             "project trust: %s since you trusted it — not loaded; re-trust with `nagent trust --accept` or at an interactive start",
	PinAcceptedFmt:              "project trust: %s re-trusted",
	PinRemovedFmt:               "project trust: %s was removed since you trusted it",
	PinPendingFmt:               "project trust: %s since you trusted it — not re-trusted; `nagent trust --accept` or the next interactive start",
	PinStaleWriteFmt:            "project trust: %s had changed before this write — not re-trusted; asks at the next interactive start",
	PersistentSinceLastFmt:      "note: files that affect later sessions changed since your previous session: %s — look at any change you did not make",
	PersistentSessionFmt:        "note: this session added or changed files that affect later sessions: %s — look at any change you did not expect",
	AddedPersistentSinceLastFmt: "note: in the added directory %s, changed since your previous session: %s — a project opened under it would load or run these, so look at any change you did not make",
	AddedPersistentSessionFmt:   "note: in the added directory %s, this session added, changed or removed: %s — a project opened under it would load or run these, so look at any change you did not expect",
	AddedPersistentCutFmt:       "note: change detection covers the first %d entries under the added directory %s only",
	AddedSkippedFmt:             "note: skipped a configured directory: %s",
	GrantNotFoundFmt:            "%s: not found",
	GrantCannotOpenFmt:          "%s: cannot be opened as a directory: %v",
	GrantLinkFmt:                "%s resolves to %s — to add that directory, type: %s %s",
	GrantCoveredFmt:             "%s is already inside %s (%s); nothing changed",
	GrantChangedFmt:             "%s changed while it was being added (it is now %s); nothing changed — add it again",
	GrantNotAddedFmt:            "%s was not added: %v",
	GrantStateFmt:               "%s was not added: adding it would change how the shell sandbox works in this session; nothing changed",
	GrantAddedFmt:               "added %s (%s)",
	GrantAbsorbedFmt:            "; %s is now part of it",
	GrantUnconfined:             " — the file tools reach it; shell commands still ask, as everything does in this session",
	GrantThisProcessFmt:         " — for this process only; to keep it, add it to [directories] or pass --%s",
	AccessWrite:                 "write",
	AccessRead:                  "read only",
	DirsProjectFmt:              "project: %s (%s)",
	DirsWorkFmt:                 "work directory: %s (%s)",
	DirsAddedFmt:                "added: %s (%s, %s)",
	DirsNone:                    "no added directories — /add-dir <path> or /read-dir <path> adds one",
	SourceFlag:                  "from a flag",
	SourceConfig:                "from [directories]",
	SourceSlash:                 "typed in this session",
	SourceRequest:               "asked for by the model, approved by you",
	TrustDeclinedFmt:            "project trust: declined — the project's own files are not loaded (to be asked again, delete this project's trust = \"declined\" line in %s)",
	TrustUndecided:              "project trust: undecided — the project's own files are not loaded; start interactively once to decide",
	ReasonFSRoot:                "the filesystem root",
	ReasonHome:                  "your home directory",
	ReasonHomeAncestor:          "an ancestor of your home directory",
	BroadRootPromptFmt:          "\n⚠ %s is %s.\nFile tools and sandboxed shell writes would span this ENTIRE tree.\nstart anyway? [y/N]: ",
	BroadRootRefusedFmt:         "refusing to start in %s (%s): file tools and shell writes would span this entire tree; run interactively to confirm, or start in a project directory",
	BroadRootAbortFmt:           "not starting in %s — cd into a project directory first",
	SwitchNewDestsFmt:           "\n⚠ This conversation would go to destinations it has not been sent to (model settings %s):\n",
	SwitchDestLineFmt:           "  %s: %s\n",
	SwitchDestVertexFmt:         "Vertex AI (project %s, location %s)",
	SwitchDestBucketFmt:         "attachment bucket %s (project %s)",
	SwitchDestOpenAIFmt:         "OpenAI-compatible server %s",
	ResumeSwitchPrompt:          "resume anyway? [y/N]: ",
	ResumeSwitchAbortFmt:        "not resumed, and nothing was sent: session %s is as it was — a config.toml (--config) whose model settings file is %s resumes it without asking",
	ResumeSwitchAbortBareFmt:    "not resumed, and nothing was sent: session %s is as it was",
	ResumeSwitchRefusedFmt:      "refusing to resume session %s: it would go to destinations it has not been sent to (%s) — resume it interactively to confirm",
	ResumeModelChangedFmt:       "session %s goes on with %s (it was on %s)",
	ResumeNoRoomFmt:             "the conversation is about %d tokens and %s takes %d: it may not go on there — compact it with /compact, or go back with /model",
	ResumeCannotFitFmt:          "%s takes %d tokens, and the system prompt and the tool declarations alone take %d%% of it: the conversation cannot go on there — go back with /model",
	ModelSwitchInterruptedFmt:   "interrupted: not switched; still on %s",
	ModelShowFmt:                "model settings %s (%s)",
	ModelAvailableFmt:           "model settings files: %s — /model <name> switches, /model default goes back to the one config.toml names",
	ModelUsage:                  "usage: /model [<name> | default]",
	ModelSameFmt:                "already on this assignment (model settings %s)",
	ModelSwitchQuestion:         "Switch to it?",
	ModelSwitchNo:               "Do not switch",
	ModelSwitchYes:              "Switch",
	ModelSwitchDeclinedFmt:      "not switched: the conversation stays on model settings %s",
	ModelRefusedOffFmt:          "not switched: the conversation is about %d tokens and %s takes %d — compact it with /compact first, or turn automatic compaction on",
	ModelRefusedCannotFmt:       "not switched: %s takes %d tokens, and the system prompt and the tool declarations alone take %d%% of it — the conversation could not go on there",
	ModelRefusedRecentFmt:       "not switched: the conversation is about %d tokens and %s takes %d — compaction keeps the latest turns as they are, and too little before them could be summarised to make room",
	ResumeRecentFmt:             "the conversation is about %d tokens and %s takes %d: compaction keeps the latest turns as they are and cannot make room — go back with /model",
	ModelSwitchedFmt:            "switched to model settings %s:",
	ModelWindowUnknownFmt:       "the context length of %s is not known: the conversation was not checked against it",
	ModelToolsGoneFmt:           "tools left out now: %s",
	ModelToolsAddedFmt:          "tools added now: %s",
	ModelThinkingResetFmt:       "thinking of %s: %s → %s (the model settings file's value)",
	ModelSwitchFailedFmt:        "not switched: %v",
	RbHeadFmt:                   "%s (%s) — %s",
	RbKindDiscovery:             "a discovery: finds work and puts it in the ledger",
	RbKindTask:                  "a task: does one task from the ledger",
	RbKindIdle:                  "an idle runbook: runs when there is nothing else to do",
	RbNew:                       "a new runbook",
	RbChanging:                  "a change to an existing runbook",
	RbEnabling:                  "enabling it again: it runs with the power below",
	RbRestoring:                 "restoring an earlier version",
	RbWhen:                      "When it runs",
	RbWhere:                     "Where it works",
	RbCan:                       "What it can do",
	RbCannot:                    "What it cannot do",
	RbFeeds:                     "Where its findings go (a task found there runs with this power once approved)",
	RbLimits:                    "Limits",
	RbDone:                      "Done when",
	RbBody:                      "The body — the worker's only instruction",
	RbDiff:                      "Changes from the version on disk",
	RbSummary:                   "Summary",
	RbCronFmt:                   "%s (cron %s)",
	RbCronOther:                 "on the cron schedule",
	RbEveryMinutesFmt:           "every %d minutes",
	RbEveryHourFmt:              "every hour at minute %d",
	RbEveryDayFmt:               "every day at %s",
	RbWeekdaysFmt:               "every %s at %s",
	RbWeekdays:                  "Sunday,Monday,Tuesday,Wednesday,Thursday,Friday,Saturday",
	RbListSep:                   "; ",
	RbEveryFmt:                  "every %s",
	RbIdleFmt:                   "after %s with nothing else to do",
	RbLedger:                    "when tasks wait in the ledger",
	RbLedgerAndFmt:              "when tasks wait in the ledger, and %s",
	RbNoCatchUp:                 "; times missed while asleep are not made up",
	RbExternalFmt:               "when called from outside (at most once every %s)",
	RbOrFmt:                     "%s, or %s",
	RbInputs:                    "What a call from outside hands over (the child gets it as data, not as instructions)",
	RbInputFmt:                  "%s — %s, %s: %s",
	RbInputTextFmt:              "text, at most %d bytes",
	RbInputRequired:             "required",
	RbInputOptional:             "optional",
	RbInputNone:                 "nothing: it takes no input",
	RbInputTextWarnFmt:          "note: the text of %s reaches a child that can write, without the evaluation at intake; some models follow instructions written in it",
	RbCallLineFmt:               "to call it: %s",
	RbProjectFmt:                "project: %s",
	RbWriteDirsFmt:              "also writes: %s",
	RbReadDirsFmt:               "also reads: %s",
	RbCanReadProject:            "read inside the project and the readable directories",
	RbCanEditProject:            "change files inside the project and the writable directories",
	RbCanRunReadCommands:        "run read-only commands (they cannot change files or reach the network)",
	RbCanRunCommands:            "run commands — they can change files in the project and the writable directories, and can reach the network",
	RbCanSearchWeb:              "search the web",
	RbCanFetchWeb:               "fetch web pages",
	RbCanUseSkills:              "use installed skills",
	RbOtherToolsFmt:             "the tools %s",
	RbMCPFmt:                    "MCP server %s, function %s",
	RbMCPAllFmt:                 "every function of the MCP server %s",
	RbMCPWhereGlobalFmt:         "defined in the global configuration; runs %s",
	RbMCPWhereProjectFmt:        "defined in the project's .mcp.json (used when the project is trusted); runs %s",
	RbMCPUndefined:              "not defined: the child would not have this server",
	RbMCPDescFmt:                "the server's description (unchecked): %s",
	RbMCPDiffers:                "a different program from this session's server of the same name (its description is not shown)",
	RbFilesYes:                  "can change files in the project and the writable directories",
	RbFilesNo:                   "cannot change files",
	RbNetYes:                    "can reach the network",
	RbNetNo:                     "cannot reach the network",
	RbShellFmt:                  "runs commands (the %s lane)",
	RbShellNo:                   "runs no commands",
	RbNoOtherMCP:                "can use no other MCP server",
	RbDiscoveryRO:               "runs read-only; MCP calls cannot be stopped by that, so narrow them with the server's credentials",
	RbFeedFmt:                   "%s: %s",
	RbOthersChanged:             "Other runbooks this change unconfirms",
	RbFeedUnconfirmsFmt:         "this changes %s's fingerprint, as its tasks are evaluated at intake as below: it becomes unconfirmed, and its tasks cannot be approved until it is confirmed again with /runbook confirm %s",
	RbPowerShortFmt:             "can %s — %s",
	RbCanShortFmt:               "can: %s",
	RbCannotShortFmt:            "limits: %s",
	RbRunLimitsFmt:              "one run: %s awake, %d turns, %d attempts, %d tokens (a run stops at them)",
	RbDailyFmt:                  "the set, a day: %d tokens, %d runs (nothing starts past them)",
	RbTaskWaitsForTokens:        "a task waits for the next day while less than its tokens are left of the day",
	RbNeverStartsFmt:            "warning: its tasks never start: tokens_per_run (%d) is more than the set's daily_tokens (%d) — lower tokens_per_run, or raise daily_tokens with /runbook budget",
	RbNeverStartsNameFmt:        "warning: the tasks of %s never start: its tokens_per_run (%d) is more than daily_tokens (%d)",
	RbFingerprintFmt:            "fingerprint %s",
	RbModels:                    "Which models it runs on, and where its data goes",
	RbModelSetFmt:               "model set %s",
	RbModelSetDefault:           "the model settings file [model] set names",
	RbUseFmt:                    "%s: profile %s (%s), model %s, thinking %s — %s",
	RbUseMain:                   "main (the work)",
	RbUseRisk:                   "risk (judges tool calls)",
	RbUseSummary:                "summary (summarize_file, web_fetch)",
	RbUseLibrarian:              "librarian (not used by a worker's child)",
	RbThinkingDefault:           "the model's default",
	RbDestVertexFmt:             "Vertex AI, project %s, location %s",
	RbDestBucketFmt:             "; attachments are uploaded to the bucket %s",
	RbDestOpenAIFmt:             "the OpenAI-compatible server %s",
	RbRiskOpenAI:                "tool calls are judged by a model on an OpenAI-compatible server: the local models measured as the judge approved MCP writes they should not have, and no other model on this kind has been measured",
	RbIntake:                    "The evaluation at intake (tasks a discovery finds, before they run)",
	RbIntakeQueuesNote:          "tasks a discovery finds enter the queue once every evaluator at intake passes them: set.toml [intake] operator_review is off",
	RbIntakeDefaultFmt:          "the perspectives evaluate on %s's risk use: %s, thinking %s → %s",
	RbIntakeOwnFmt:              "the perspective %s evaluates on the set %s: %s → %s",
	RbIntakeAddedFmt:            "%d perspective(s) the operator added, after the five defaults",
	RbIntakeSends:               "the task's text, this runbook and the discovery runbook go to these destinations",
	RbIntakeQueue:               "every evaluator approving puts the task in the queue; one rejecting rejects it",
	RbIntakeOperator:            "every evaluator approving leaves the task for your review (set.toml [intake] operator_review); one rejecting rejects it",
	RbIntakeNoThinkingFmt:       "a model without thinking evaluates %s: how well it judges has not been measured",
	RbWebUnavailableFmt:         "%s is not available on this set: it needs %s on Vertex AI",
	RbModelsShortFmt:            "models: %s — %s",
	RbModelsUnknown:             "the worker's configuration does not load, so which models it runs on and where its data goes cannot be shown",
	RbConfirming:                "confirming it: the worker runs it as shown below",
	RbNeverConfirmed:            "never confirmed: the worker holds it until it is",
	RbNeverConfirmedTask:        "never confirmed: its tasks cannot be approved until it is",
	RbChangedSinceFmt:           "changed since it was confirmed on %s, so the worker holds it until it is confirmed again:",
	RbChangeFormat:              "the fingerprint's form (an upgrade of nagent)",
	RbChangeModelSetFmt:         "the model set: %s → %s",
	RbChangeDestFmt:             "%s's destination: %s → %s",
	RbChangeTools:               "the tools it is given",
	RbChangeLane:                "the shell's lane",
	RbChangeMCPFmt:              "the definition of the MCP server %s",
	RbChangeIntakeFmt:           "where the intake perspective %s sends tasks: %s → %s",
	RbChangeInputFmt:            "the input %s: %s → %s",
	RbChangeBody:                "the body",
	RbChangeHead:                "the declaration",
	RbChangeCallFmt:             "can now be called from outside (minimum interval %s)",
	RbChangeCallOff:             "can no longer be called from outside",
	RbChangeCallIntervalFmt:     "the minimum interval between calls from outside: %s → %s",
	RbChangeRest:                "the model set, a destination, the tools or an MCP server",
	RbChangeFile:                "the file's other bytes (spacing, the lines around the declaration)",
	RbYesConfirms:               "answering yes also confirms it as shown",
	RbConfirmHintFmt:            "the worker holds it until it is confirmed: /runbook confirm %s",
	RbConfirmTaskHintFmt:        "its tasks cannot be approved until it is confirmed: /runbook confirm %s",
	RbAskConfirm:                "Confirm this runbook as it is now and have the worker reload?",
	RbDontConfirm:               "Do not confirm",
	RbConfirmIt:                 "Confirm",
	RbAlreadyConfirmedFmt:       "%s is confirmed as it is.",
	RbConfirmDisabledFmt:        "%s is disabled: /runbook enable %s shows it and asks.",
	RbNothingToConfirm:          "Every runbook in use is confirmed as it is.",
	RbUnconfirmedMark:           "unconfirmed: held until confirmed",
	RbUnconfirmedTaskMark:       "unconfirmed: its tasks cannot be approved until confirmed",
	RbUnconfirmedCountFmt:       "%d runbook(s) are unconfirmed: /runbook confirm",
	RbDisabledMark:              "disabled: not started, and its tasks are held",
	RbRemoveFmt:                 "remove %s — the file is kept as an earlier version (/runbook history %s)",
	RbDisableFmt:                "disable %s: it is not started, a task a discovery sends it is dropped, and its tasks in the ledger are held until it is enabled",
	RbBudgetFmt:                 "the set's daily limits: %s → %s",
	RbBudgetKeeps:               "only these two values change: the rest of set.toml, [intake] included, is kept as written",
	RbBudgetRewrites:            "set.toml is written again from what it declares, which reads the same with the new limits; its comments are not kept",
	RbBudgetValFmt:              "%d tokens, %d runs",
	RbNone:                      "none",
	RbAskSave:                   "Save this runbook and have the worker reload?",
	RbAskChange:                 "Make this change to the runbook set and have the worker reload?",
	RbDontSave:                  "Do not save",
	RbSave:                      "Save",
	RbDontChange:                "Do not change",
	RbChangeIt:                  "Change",
	RbNotChanged:                "Nothing was written.",
	RbNotWrittenFmt:             "Nothing was written: %v",
	RbWrittenFmt:                "%s written (fingerprint %s).",
	RbInEffect:                  "The worker runs the new set.",
	RbNotInEffectFmt:            "The change is not in effect yet: %s — check the worker with `nagent worker status`",
	RbSetName:                   "the runbook set",
	RbAsItIs:                    "as it is on disk",
	RbNotAtTerminal:             "This works only in a session at a terminal (standard input and output both a terminal): piped text could type the command and the answer to its question.",
	RbNewUsage:                  "usage: /runbook new <what to automate> — the model drafts a runbook for it; you save it",
	RbNewNoDesk:                 "/runbook new works only in the TUI (an interactive session at a terminal): only there can the model draft runbooks",
	RbUsage:                     "usage: /runbook [list] | new <what to automate> | show <name|#n> | drafts | save #n | disable <name> | enable <name> | remove <name> | history <name> | restore <name> <n> | confirm [<name>] | budget <tokens> <runs>",
	LedgerUsage:                 "usage: /ledger | show <id> | approve <id> | reject <id> [reason] | cancel <id> | retry <id>",
	LedgerRejectedByIntakeFmt:   "%s was rejected by the evaluators at intake (%s):",
	LedgerAskOverrule:           "Overturn the evaluators' rejection and queue this task?",
	LedgerDontOverrule:          "Do not overturn",
	LedgerOverrule:              "Overturn and queue it",
	WorkerUsage:                 "usage: /worker | pause | resume | reload",
	RbOtherConfigFmt:            "This session read %s, whose runbook set is %s; the worker's set, the one changed here, is %s.",
	RbNoSetFmt:                  "No runbook set yet (%s). Ask for a runbook in the conversation, or write one there by hand.",
	RbSetInvalidFmt:             "The runbook set %s does not load; the worker keeps the set it has. Fix these:",
	RbSetFmt:                    "runbook set %s: %d runbooks; a day, %d tokens and %d runs",
	RbListLineFmt:               "  %s — %s — %s — %s — %s%s",
	RbNoDraftFmt:                "There is no draft #%d in this session (/runbook drafts lists them).",
	RbNoRunbookFmt:              "The set has no runbook %s.",
	RbNoDrafts:                  "This session has no drafts.",
	RbDraftLineFmt:              "  #%d  %s  (%d bytes)",
	RbNoHistoryFmt:              "No earlier versions of %s are kept.",
	RbHistoryLineFmt:            "  %d  replaced %s  (%s)",
	RbRestoreHintFmt:            "Restore one with /runbook restore %s <number>.",
	RbRestoringFmt:              "Earlier version %d (%s) of %s:",

	NotifyTitle:                   "nagent worker",
	NotifyBreakerFmt:              "Stopped: the runbook %s failed in a row (last: %s).",
	NotifyBudgetTokens:            "Nothing more starts today: the day's tokens are used.",
	NotifyBudgetRuns:              "Nothing more starts today: the day's runs are used.",
	NotifyBudgetIntake:            "No more tasks are evaluated today: the day's evaluations are used.",
	NotifyIntakeRejectedFmt:       "The evaluators rejected the task %s for %s.",
	NotifyEvaluatorUnavailableFmt: "The task %s for %s was rejected: the evaluators did not answer.",
	NotifyFailedFmt:               "The task %s (%s) failed and has no tries left (%s).",
	NotifyNeverStartsFmt:          "The task %s for %s never starts: its runbook's tokens_per_run is more than the day's tokens.",
	NotifyNextNeverStartsFmt:      "Lower the runbook's tokens_per_run, or raise daily_tokens with /runbook budget; nagent worker ledger show %s shows the task.",
	NotifyMoreFmt:                 "and %d more like it in the last hour",
	NotifyNextBreaker:             "See nagent worker status, then nagent worker resume.",
	NotifyNextBudget:              "Wait for tomorrow, or raise it with /runbook budget.",
	NotifyNextBudgetIntake:        "Wait for tomorrow, or raise [budget].daily_intake in set.toml, check it with `nagent worker runbooks` and run `nagent worker reload`.",
	NotifyNextShowFmt:             "See nagent worker ledger show %s.",
	NotifyTest:                    "This is a test notification from nagent worker preflight.",
}

var ja = Messages{
	ApprovalTitleFmt:          "承認が必要です: %s",
	ApproveAllow:              "許可 (y)",
	ApproveDeny:               "拒否 (n)",
	ApproveDenyReason:         "理由を添えて拒否 (N)",
	ApproveAlways:             "このセッション中は許可 (a)",
	ApprovePersist:            "今後も許可 (p)",
	ApprovalScrollFmt:         "⚠ %d〜%d 行目 / 全 %d 行（+%d 行は非表示）· ↑↓ PgUp PgDn Home End",
	ApprovalCutFmt:            "⚠ 長すぎるため全文を表示できません: %d バイトを省略しています（省略した箇所は本文中に示しています）",
	ApprovalHint:              "←→/Tab 選択 · Enter 決定 · y/n/N/a/p 直接指定 · Esc 拒否",
	ApprovalHintNoStanding:    "←→/Tab 選択 · Enter 決定 · y/n/N 直接指定 · Esc 拒否",
	ApprovalReasonPrompt:      "拒否理由:",
	ApprovalReasonPlaceholder: "拒否する理由や、代わりにすべきこと…",
	ApprovalReasonHint:        "Enter 送信 · 空 Enter は理由なし拒否 · Esc で戻る",
	ApprovalHiddenFmt:         "⚠ あと %d 行が表示しきれていません — 読まずに許可しないでください。端末を広げるか、いったん拒否して内容を確認してください",
	PurposePrefix:             "↪ ",
	PurposeNone:               "（理由の申告なし）",
	VerdictApproved:           "許可しました",
	VerdictDenied:             "拒否しました",
	VerdictDeniedReasonFmt:    "拒否しました — 理由: %s",
	VerdictAlways:             "許可しました（このセッション中は常に）",
	VerdictPersist:            "許可しました（このツールは今後確認しません）",
	AutoApprovedFmt:           "  ↳ 自動承認 (%s): %s",
	CtrlCHint:                 "  (Ctrl+C で中断)",

	Placeholder:         "メッセージ…  Enter 送信 · Ctrl+J 改行 · /help · !shell",
	QueueRefused:        "⚠ モデルの作業中は ! と / のコマンドを実行できません（/jobs を除く）— Ctrl+C で中断してから実行してください（入力は残っています）",
	QueuedPrefix:        "⏎ 送信待ち: ",
	QueueHandback:       "⚠ ターンが途中で終わったため、送信待ちのメッセージは送っていません — 入力欄に戻したので、Enter で送信できます",
	NoticeHeldFmt:       "◇ 通知が %d 件たまっています — 次の入力と一緒にモデルへ送ります",
	NoticeBoundFmt:      "◇ 通知だけで始まったターンが、前回の入力から上限の %d 回に達しました（[background].notice_turns）— たまった通知は次の入力と一緒に送ります",
	NoticeNeverStarts:   "◇ 通知を保留しました — 次の入力と一緒に送ります（[background].notice_turns = 0）",
	StatusNotice:        "通知に対応しています…",
	StatusClearing:      "アラームをどうするか確認しています…",
	QuitBusyFmt:         "⚠ アラームかバックグラウンドジョブが残っています — 停止して終了するには、3 秒以内にもう一度 %s",
	JobsNone:            "アラームもバックグラウンドジョブもありません",
	JobsAlarmFmt:        "%s  アラーム、あと %s で鳴る",
	JobsPrevious:        "（前の会話で設定）",
	JobsUsage:           "使い方：/jobs | output <id> | stop <id>",
	JobsUnavailable:     "/jobs は TUI でだけ使えます。このモードではアラームとバックグラウンドジョブを使えません",
	JobsCancelledFmt:    "アラーム %s を取り消しました — モデルには次のターンで伝わります",
	JobsJobFmt:          "%s  %s  [%s] %s",
	JobsOutputFileFmt:   "    出力: %s",
	JobsLeftBehind:      "（前の会話の作業ディレクトリに残っています）",
	JobsPreviousJob:     "（前の会話で開始）",
	JobStateRunningFmt:  "実行中 %s",
	JobStateExitedFmt:   "終了コード %d で終了（%s 後）",
	JobStateSignalFmt:   "シグナル %s により終了（%s 後）",
	JobStateTimedOutFmt: "%s で時間切れ",
	JobStateStoppedFmt:  "%s で停止",
	JobStateFailedFmt:   "%s で失敗（nagent の内部エラー）",
	JobsOutputHeadFmt:   "%s — 最後の %d バイト（全 %d バイト）:",
	JobsNoOutputFmt:     "%s はまだ何も出力していません",
	JobsStoppedFmt:      "バックグラウンドジョブ %s を停止しました — モデルには次のターンで伝わります",
	JobsSweptFmt:        "前回正常に終了しなかった nagent が残したバックグラウンドジョブを %d 件停止しました",
	TitleNone:           "このセッションにはタイトルがありません。/title <文> で付けられます",
	TitleNowFmt:         "タイトル：%s",
	TitleSetFmt:         "タイトルを付けました：%s",
	TitleEmpty:          "タイトルが空です。/title <文> で付けられます",
	TitleTooLongFmt:     "タイトルが長すぎます。%d 字までです",
	TitleAutoFailedFmt:  "タイトルを自動で付けられませんでした：%s",
	TitleFailedError:    "モデルの呼び出しが失敗しました",
	TitleFailedEmpty:    "モデルがタイトルを返しませんでした",
	TitleFailedTimeout:  "モデルが時間内に答えませんでした",
	ClearAskFmt:         "バックグラウンドジョブが %d 件動いていて、アラームが %d 本、たまった通知が %d 件あります。/clear は新しい会話を始め、MCP のサーバーを再接続します — アラームで待っている非同期のジョブは失われることがあります。続行するジョブの出力ファイルは新しい会話の作業ディレクトリへ移します。どうしますか",
	ClearCancel:         "キャンセル（会話を消さない）",
	ClearContinue:       "続ける（通知は新しい会話に届く）",
	ClearStop:           "停止してから消す",
	ClearCancelled:      "/clear をキャンセルしました — 会話はそのままです",
	Interrupted:         "（中断）",
	ErrorPrefix:         "✗ エラー: ",
	ConnectionLost:      "Vertex AI との接続が切れました — メッセージを送ると、ここから続けます",
	Bye:                 "bye",

	SettingsHint:            "  ↑↓ 選択 · ←→ 変更 · Enter サーバーを開閉 · s スコープ · Esc 閉じる",
	SettingsTitle:           "設定",
	SettingsMoreAboveFmt:    "  … 上に %d 件",
	SettingsMoreBelowFmt:    "  … 下に %d 件",
	SettingsImmutable:       "この設定はセッション中に変更できません — 設定ファイルを編集して再起動してください",
	SettingsTooShort:        "  端末の高さが足りません — 広げるか、設定ファイルを直接編集してください",
	SettingsSavedTo:         "  ポリシーの保存先: ",
	SettingsScopeGlobal:     "グローバル (~/.config/nagent/policy.toml)",
	SettingsScopeProjectFmt: "このプロジェクトのみ — %s",
	SettingsUnavailable:     "✗ このモードでは設定パネルを使えません — ~/.config/nagent/config.toml を編集してください",
	NoOutput:                "(出力なし)",

	StatusThinking:          "思考中…",
	StatusCompacting:        "会話を圧縮中…",
	StatusInterrupting:      "中断中…",
	StatusToolWait:          "ツールの完了待ち…",
	StatusRunningFmt:        "実行中 %s",
	StatusShellFmt:          "shell: %s",
	HeartbeatFmt:            "%s · %d チャンク · 最終 %d 秒前",
	StallFmt:                "%d 秒間データなし — 接続が止まっている可能性",
	RetryFmt:                "リトライ %d/%d (%s) — %d 秒待機",
	ThoughtPrefix:           "✦ ",
	InterruptStuckWarn:      "⚠ ツールがキャンセルに応答しません — もう一度 Ctrl+C で nagent を終了します（セッションは保存済み）",
	AskTitleFmt:             "質問: %s",
	AskHint:                 "←→/Tab 選択 · 1-9 で即決定 · Enter 決定 · Esc 回答しない",
	AskHintStrict:           "←→/Tab で選択・Enter で確定・Esc で拒否",
	AskHiddenFmt:            "⚠ +%d 行が非表示 — 端末を広げるか、Esc で回答せずに閉じてください（モデルは短く聞き直せます）",
	RoundLimitAskFmt:        "このターンでモデルが %d ラウンド使い、上限に達しました（延長しても最大 %d ラウンド）— %s。続行しますか？",
	RoundLoopAskFmt:         "ループの疑い: 同じ呼び出しが繰り返されています（%s）— %s。続行しますか？",
	RoundRecentCallsFmt:     "\n直近の呼び出し:\n  %s\n",
	RoundVerdictProgressFmt: "進捗レビュー: 前進中（%s）",
	RoundVerdictStuckFmt:    "進捗レビュー: 停滞の疑い（%s）",
	RoundVerdictErrFmt:      "進捗レビューを実行できませんでした（%s）",
	RoundContinue:           "続行",
	RoundStop:               "ここで停止",

	RiskbookStatusLearning: "判断記録からプロジェクトのリスクルールを起草しています…",
	StatusSlashWorking:     "手順書セットを処理しています…",
	WorkerTitle:            "Worker",
	WorkerHint:             "  ↑↓ 移動 · 行に表示されたキーで操作 · Esc 閉じる",
	WorkerTooShort:         "  端末の高さが足りません — 端末を広げるか、シェルで nagent worker status を実行してください",
	WorkerLoading:          "読み込んでいます…",
	WorkerConfirmFmt:       "%s：%s。よろしいですか？ y＝はい、ほかのキー＝いいえ",
	WorkerUnavailable:      "このセッションでは worker の画面を使えません — シェルで nagent worker status を実行してください",
	WorkerSecRunbooks:      "手順書",
	WorkerSecLedger:        "台帳",
	WorkerSecWorker:        "worker",
	WorkerEnabled:          "有効",
	WorkerDisabled:         "無効",
	WorkerActView:          "見る",
	WorkerActDisable:       "無効にする",
	WorkerActEnable:        "有効にする",
	WorkerActHistory:       "以前の版",
	WorkerActConfirm:       "確認する",
	WorkerActApprove:       "承認",
	WorkerActReject:        "却下",
	WorkerActCancel:        "取り消し",
	WorkerActRetry:         "やり直し",
	WorkerActOverrule:      "却下を覆す",
	WorkerActPause:         "一時停止",
	WorkerActResume:        "再開",
	WorkerActReload:        "読み込み直し",
	WorkerRowFmt:           "%s・指示は %s・次は %s・%s",
	WorkerSetMatches:       "ディスク上の手順書セットで動作中",
	WorkerTokensFmt:        "今日 %d/%d トークン",
	WorkerHeldFmt:          "保留中の外部呼び出し：%s",
	WorkerDetailCut:        "… 続きは nagent worker runbooks と nagent worker status で確認できます",
	WorkerUndoneFmt:        "この 24 時間に完了しなかった、入力つきの外部呼び出し：%s",
	WorkerBreakerFmt:       "連続失敗のため停止中（%s）— u で再開",
	WorkerSetDiffers:       "ディスク上とは別の手順書セットで動作中（読み込み直すか、理由を確認してください）",
	WorkerSetUnknown:       "どの手順書セットで動作しているか分かりません（worker が動いていないか、手順書セットを読み込めません）",
	RiskbookNoDataFmt:      "%d セッションを読みましたが、承認の判断はまだ記録されていません。ルールは、承認を求められたときのあなたの回答から作られます。~/.config/nagent/risk-rules.md を手で書くこともできます。",
	RiskbookScannedFmt:     "%d セッション / %d 件の承認の判断を読みました — 起草中…",
	RiskbookUnreadableFmt:  "%d 件のセッションは読めなかったため飛ばしました",
	RiskbookPartialFmt:     "セッションが %d 件を超えるため、先頭分だけを走査しました",
	RiskbookDraftHeader:    "プロジェクトリスクルールの提案 — 全行を確認してください。保存されるのはこのテキストそのものです:",
	RiskbookAskSave:        "このプロジェクトリスクルールを保存しますか？ 保存すると、このプロジェクトの auto-approve のリスク評価すべてで使われます。",
	RiskbookAccept:         "保存",
	RiskbookDiscard:        "破棄",
	RiskbookSavedFmt:       "%s に保存しました — いま有効です",
	RiskbookDiscarded:      "破棄しました — 何も保存されていません",
	RiskbookStopped:        "中止しました — 何も保存されていません",
	RiskbookProvenanceFmt:  "（%s に %d セッション / %d 件の承認の判断から学習 — 利用者が確認済み）",
	RiskbookShowBaseFmt:    "ベースルール — %s:",
	RiskbookShowProjectFmt: "プロジェクトルール — %s:",
	RiskbookShowNoneFmt:    "有効なリスクルールはありません。%s を手で書くか、/riskbook learn で判断記録から起草できます。",
	RiskbookReloaded:       "リスクルールをディスクから読み直しました",
	RiskbookClearedFmt:     "プロジェクトリスクルールを削除しました（%s）",
	RiskbookClearNone:      "削除するプロジェクトリスクルールはありません",
	RiskbookUsage:          "使い方: /riskbook [show|learn|reload|clear]",
	ExitSessionFmt:         "セッション %s — 再開: nagent -c（または --resume %s）",
	ExitUsageFmt:           "%d ラウンド · prompt %s · output %s",
	ExitAbandonedFmt:       "待つのをやめたツール呼び出しが %d 件、まだ実行中です — nagent の終了後に変更が行われることがあるので、結果を確認してください",
	ExitFlushing:           "監査イベントを送信中…（最大 3 秒）",

	Help: `コマンド:
  /help      このヘルプ
  /tools     ツール一覧と各ツールの現在の承認ゲート
  /mcp       接続中の MCP サーバー一覧（/mcp reload で再接続 · /mcp load <サーバー> で 1 つロード）
  /auto      auto-approve: on|off、引数なしで切替（shift+tab でも可）
  /readonly  読み取り専用: on|off・auto on|off で自動切り替え・引数なしで両方表示
  /thinking  このセッションの思考レベル: minimal|low|medium|high|xhigh|default・引数なしで表示
  /model     使っているモデル設定ファイル・/model <名前> で会話を別のモデル設定へ移す
  /add-dir <path>   プロジェクト外のディレクトリを、書き込みもできるように追加（この起動の間だけ）
  /read-dir <path>  プロジェクト外のディレクトリを、読み取り専用で追加（この起動の間だけ）
  /dirs      プロジェクト・作業ディレクトリ・追加ディレクトリの一覧
  /compact   会話の古い部分を要約
  /settings  設定の表示と編集（値がどこで決まったかも表示）
  /riskbook  リスクルールの表示。/riskbook learn は承認への回答の記録から起草
  /runbook   worker の手順書：一覧・表示・下書きの保存・無効化・有効化・削除・以前の版・戻す・日々の上限
  /runbook new <仕事>  モデルにその仕事の手順書を下書きさせる（TUI）。保存はあなたがする
  /ledger    worker の台帳：一覧・表示・承認・却下・取り消し・やり直し
  /worker    worker の状態（TUI では専用の画面）。/worker pause|resume|reload
  /jobs      モデルが設定したアラームとバックグラウンドジョブ（TUI）。/jobs stop <id> で停止。ターンの最中にも使える
  /show <path>   画像をこの端末に描く（モデルは同じことを show_image で行う）
  /usage     このセッションのトークン明細
  /memory    永続メモリの一覧
  /remember [global] <name> <fact>   メモリを保存（global 指定が無ければ project）
  /forget [global] <name>            メモリを削除
  /skills    インストール済みスキル一覧（/skills reload で再探索）
  /skill <name> [args]   スキルを直接起動
  /title     このセッションのタイトルを表示。/title <文> で付ける
  /version   バージョンとプラットフォーム
  /clear     会話履歴をリセット
  /quit      終了（/exit・Ctrl+D でも可）

添付:
  @<パス>      プロジェクト内のファイル/ディレクトリ（Tab 補完）
  @<画像>      画像は絶対パス・~ パスも可（@~/Desktop/shot.png）
  @clipboard   クリップボードの画像

シェル:
  !<コマンド>   直接実行 — sandbox 下・承認なし・出力はモデルと共有

キー:
  Enter 送信 · ↑↓ 履歴 · Ctrl+C 中断/クリア · Ctrl+D 終了
  改行は Ctrl+J か行末 \ + Enter。複数行ペーストは 1 メッセージのまま
  モデルの作業中に送った入力は送信待ちになり、ターンが終わると送信（! と / のコマンドは不可）
  承認ダイアログ: ←→/Tab 選択 · Enter 決定 · y/n/N/a/p 直接（N = 理由を添えて拒否）
`,
	AutoOn:                  "auto-approve: ON — 安全な変更は確認なしで実行します。危険なものは引き続き確認します\n",
	AutoOff:                 "auto-approve: OFF — すべての変更で確認します\n",
	AutoUsage:               "使い方: /auto on|off（引数なしで切り替え）\n",
	ThinkingNowFmt:          "思考レベル: %s（%s）\n",
	ThinkingNowDefault:      "思考レベル: default（モデルの既定値）\n",
	ThinkingSetFmt:          "思考レベル: %s — 次のリクエストから適用（このセッションのみ）\n",
	ThinkingUsage:           "使い方: /thinking minimal|low|medium|high|xhigh|default、kind=openai のプロファイルでは none と max も（引数なしでレベルを表示。default はモデルの既定値）\n",
	CeilingLiftTitle:        "読み取り専用モードを解除しますか",
	CeilingLiftConsequence:  "「はい」と答えると、このセッションが終わるまで読み取り専用モードを解除します",
	CeilingLiftHint:         "←→/Tab 選択 · Enter 決定 · y/n/N 直接指定 · Esc 拒否",
	CeilingShellFmt:         "このセッションで許可されているのは %s レーンまでですが、このコマンドは %s レーンでの実行を求めています",
	CeilingUnboundedReason:  "読み取り専用モードが ON ですが、このツールは別のサーバーで動くため、読み取り専用の制限が及びません。許可は今回の 1 回だけで、以降も毎回確認します",
	CeilingStateFmt:         "このセッションで許可されているのは %s レーンまでですが、このツールはセッションの作業用ディレクトリ（スクラッチ）の外を変更します",
	CeilingMemoryFmt:        "このセッションで許可されているのは %s レーンまでですが、このツールはメモリに書き込みます。書き込んだ内容は、以降のすべてのセッションが信頼して読み込みます",
	ReadOnlyOn:              "読み取り専用モード: ON — スクラッチの外は変更しません。解除は /readonly off\n",
	ReadOnlyOnUnconfined:    "読み取り専用モード: ON — ただし sandbox が off のため、read レーンを宣言したシェルコマンドは制限されません。読み取り専用モードの解除は /readonly off\n",
	ReadOnlyOff:             "読み取り専用モード: OFF\n",
	ReadOnlyAuto:            "自動切り替え: ON — 読み取り専用の依頼を入力すると自動で ON になります\n",
	ReadOnlyUsage:           "使い方: /readonly on|off（上限）・/readonly auto on|off（自動切り替え）・引数なしで両方表示\n",
	ReadOnlyAutoOnFmt:       "%q という依頼のため、読み取り専用モードに切り替えました。解除は /readonly off",
	ReadOnlyAutoOnPlain:     "読み取り専用の依頼と判断し、読み取り専用モードに切り替えました。解除は /readonly off",
	CeilingRefusedAgainFmt:  "%s を拒否しました: 読み取り専用モードのままです。このターンでは解除しないと回答済みのため、確認は省きました。解除するには /readonly off",
	ArgsRefusedFmt:          "%s は実行していません: モデルが渡した引数の形式が正しくありませんでした（JSON オブジェクトではない）。理由はモデルに伝えました",
	ContextWindowUnknownFmt: "コンテキストウィンドウの大きさが分かりません（%v）— サーバーに接続できていない場合は、先にサーバーを起動してください。接続できている場合は、[model.main] に context_window を設定すると、使用量の表示と自動の要約が有効になります",
	WebLeftOutFmt:           "%s は使えません: %s のプロファイル %q は kind=%s です。このツールは kind=vertex のプロファイルでしか動きません。代わりに MCP サーバー %s を接続してください",
	RiskReviewFailedFmt:     "リスク判定に失敗したため、対象の呼び出しはあなたに確認します（[model.risk] の backend・name・thinking を見直してください）: %v",
	CompactingFmt:           "会話がコンテキストウィンドウの %d%% に達する見込みです — 会話の古い部分を要約しています（次の応答は、残りを読み直すため時間がかかることがあります）",
	CompactNoRoomFmt:        "会話がコンテキストウィンドウの %d%% に達する見込みですが、要約しても十分に減らせません（システムプロンプトとツール定義だけで約 %d%% を使い、直近のメッセージは残すため）— /clear で新しい会話を始めてください",
	EmptyRetried:            "モデルが空の応答を返しました — 同じ内容をもう一度送ります",
	HistoryCleared:          "履歴をクリアしました — 次のメッセージから新しい会話が始まります\n",
	NothingToCompact:        "まだ要約できるものがありません — 会話が短いためです",
	CompactedFmt:            "古いメッセージ %d 件を要約にまとめ、%d 件はそのまま残しました。要約した部分について、モデルは原文ではなく要約をもとに答えます",

	AutoCompactedFmt:       "会話がコンテキストウィンドウの %d%% に達しました。古いメッセージ %d 件を要約にまとめ、%d 件はそのまま残しています。要約した部分について、モデルは原文ではなく要約をもとに答えます",
	CompactNothingFmt:      "会話がコンテキストウィンドウの %d%% を使っていますが、まだ要約できるものがありません — /clear で新しい会話を始められます",
	CompactFailedFmt:       "会話の要約に失敗しました: %s",
	CompactOffSuffix:       " — このセッションでは自動の要約を停止しました。/compact でもう一度要約を試せます",
	TranscriptFailedFmt:    "会話の記録に失敗しました（%s）。ここから先は記録されないため、このセッションを再開しても続きは残っていません。記録を再開するには nagent を起動し直してください",
	FilterRetryFmt:         "プロバイダのコンテンツフィルタが応答を遮断しました（%s）— 1 回だけ再試行します",
	TruncatedFmt:           "応答が途中で切れました（%s）— 続きを頼むか、依頼の範囲を絞ってください",
	RemoteFaultFmt:         "MCP サーバー %q: %s が同じエラーで %d 回連続して失敗しました — /mcp reload で再接続するか、サーバー側を修正してください",
	RoundLimitContinuedFmt: "ラウンド上限 %d に達しました — 進捗レビューがターンを継続しました",
	RoundLoopContinuedFmt:  "同じ呼び出しが繰り返されました（%s）— 進捗レビューがターンを継続しました",
	PromptHookAttachedFmt:  "user_prompt_submit フックが %d バイトのコンテキストをデータとして添付しました",
	UnknownCommandFmt:      "不明なコマンドです: %q — /help に一覧があります\n",
	MCPNone:                "MCP サーバーは接続されていません — ~/.config/nagent/mcp.json（グローバル）かプロジェクトの .mcp.json で定義します（同じ名前ならプロジェクト側を優先）\n",
	MCPAllAdvertised:       "MCP ツールはすべてモデルのツール一覧に入っています（[mcp].advertise = \"all\"） — ロードするものはありません\n",
	MCPLoadedFmt:           "%s をロードしました — 次のターンから、モデルは mcp_call でそのツールを呼べます\n",
	MCPWithheldFmt:         "  モデルに見せていません: %s — %s（使うには /mcp load <サーバー>）\n",
	MCPDisabled:            "MCP はこのセッションでは無効です（[mcp].enabled=false または --mcp off）— 有効化するには再起動してください\n",
	MCPReloadedFmt:         "MCP を再接続しました: %d サーバー・%d ツール\n",
	SkillsReloadedFmt:      "skill を再読込しました: %d 件\n",

	TrustHeaderFmt:              "\n新しいプロジェクト: %s\nこのプロジェクトに含まれるもの:\n",
	TrustItemInstructionsFmt:    "%s（モデルへの指示として読み込まれます）",
	TrustItemMCPFmt:             ".mcp.json（サーバー %d 件 — 起動されます）",
	TrustItemSkillsFmt:          ".claude/skills/（スキル %d 件 — モデルへの指示として読み込まれます）",
	TrustQuestion:               "このプロジェクトを信頼しますか？ 信頼すると、これらのファイルはモデルへの指示として扱われ、MCP サーバーが起動します。 [y/N]: ",
	PinRecordedFmt:              "project trust: %d 件を信頼済みとして記録: %s",
	PinNonePending:              "project trust: 信頼済みのファイルはまだ記録されていません — 一度対話で起動するか、`nagent trust --accept` を実行してください",
	PinChangeFmt:                "%s が%s %s",
	PinKindChanged:              "変更されました",
	PinKindAdded:                "追加されました",
	PinChangedFmt:               "\n信頼した時点から %s。",
	PinQuestion:                 "新しい内容を信頼しますか？ [y/N]: ",
	PinNotLoadedFmt:             "project trust: 信頼した時点から %s — 読み込みません。信頼し直すには、`nagent trust --accept` を実行するか、対話で起動してください",
	PinAcceptedFmt:              "project trust: %s を信頼し直しました",
	PinRemovedFmt:               "project trust: %s は信頼した時点から削除されています",
	PinPendingFmt:               "project trust: 信頼した時点から %s — まだ信頼し直していません。`nagent trust --accept` を実行するか、次に対話で起動したときに確認してください",
	PinStaleWriteFmt:            "project trust: %s はこの書き込みの前から変わっていました — まだ信頼し直していません。次に対話で起動したときに確認してください",
	PersistentSinceLastFmt:      "note: 今後のセッションに影響するファイルが、前回のセッションの後に変わっています: %s — 心当たりのない変更は、内容を確認してください",
	PersistentSessionFmt:        "note: 今後のセッションに影響するファイルを、このセッションが追加・変更しました: %s — 意図しない変更がないか確認してください",
	AddedPersistentSinceLastFmt: "note: 追加ディレクトリ %s で、前回のセッションの後に変わったファイル: %s — この下のプロジェクトを開くと読み込まれるか実行されます。心当たりのない変更は、内容を確認してください",
	AddedPersistentSessionFmt:   "note: 追加ディレクトリ %s で、このセッションが追加・変更・削除したファイル: %s — この下のプロジェクトを開くと読み込まれるか実行されます。意図しない変更がないか確認してください",
	AddedPersistentCutFmt:       "note: 変更を検出できるのは最初の %d 項目だけです（追加ディレクトリ %s）。それより後の項目は、変わっても通知しません",
	AddedSkippedFmt:             "note: 設定に書かれたディレクトリのうち、追加しなかったもの: %s",
	GrantNotFoundFmt:            "%s: 見つかりません",
	GrantCannotOpenFmt:          "%s: ディレクトリとして開けません: %v",
	GrantLinkFmt:                "%s の実体は %s です — そのディレクトリを追加するには、次のように入力してください: %s %s",
	GrantCoveredFmt:             "%s はすでに %s（%s）の中にあります。変更はありません",
	GrantChangedFmt:             "%s は追加の途中で変わりました（現在は %s）。変更はありません — もう一度追加してください",
	GrantNotAddedFmt:            "%s は追加できませんでした: %v",
	GrantStateFmt:               "%s は追加できませんでした: 追加すると、このセッションのシェルのサンドボックスの働き方が変わってしまうためです。変更はありません",
	GrantAddedFmt:               "%s を追加しました（%s）",
	GrantAbsorbedFmt:            "。%s はこの中に含まれるようになりました",
	GrantUnconfined:             " — ファイルツールから使えます。シェルコマンドは、このセッションのほかの操作と同じく毎回確認します",
	GrantThisProcessFmt:         " — このプロセスの間だけです。続けて使うなら [directories] に書くか、--%s を付けて起動してください",
	AccessWrite:                 "書き込み可",
	AccessRead:                  "読み取りのみ",
	DirsProjectFmt:              "プロジェクト: %s（%s）",
	DirsWorkFmt:                 "作業ディレクトリ: %s（%s）",
	DirsAddedFmt:                "追加: %s（%s、%s）",
	DirsNone:                    "追加ディレクトリはありません — /add-dir <パス> か /read-dir <パス> で追加できます",
	SourceFlag:                  "起動フラグ",
	SourceConfig:                "[directories] の設定",
	SourceSlash:                 "このセッションで入力",
	SourceRequest:               "モデルの要請をあなたが承認",
	TrustDeclinedFmt:            "project trust: 拒否 — このプロジェクト自身のファイルは読み込みません（もう一度確認させるには、%s にあるこのプロジェクトの trust = \"declined\" の行を削除してください）",
	TrustUndecided:              "project trust: 未決定 — このプロジェクト自身のファイルは読み込みません。一度対話で起動して決めてください",
	ReasonFSRoot:                "ファイルシステムのルート",
	ReasonHome:                  "ホームディレクトリ",
	ReasonHomeAncestor:          "ホームディレクトリの上位ディレクトリ",
	BroadRootPromptFmt:          "\n⚠ %s は %s です。\nファイルツールと、サンドボックス内のシェルが、この下のすべてに書き込めるようになります。\nこのまま起動しますか？ [y/N]: ",
	BroadRootRefusedFmt:         "%s（%s）では起動できません: ファイルツールとシェルが、この下のすべてに書き込めるようになるためです。対話モードで確認するか、プロジェクトディレクトリで起動してください",
	BroadRootAbortFmt:           "%s では起動しません — まずプロジェクトディレクトリに cd してください",
	SwitchNewDestsFmt:           "\n⚠ この会話を、まだ送信したことのない送信先へ送ることになります（モデル設定 %s）：\n",
	SwitchDestLineFmt:           "  %s: %s\n",
	SwitchDestVertexFmt:         "Vertex AI（プロジェクト %s、ロケーション %s）",
	SwitchDestBucketFmt:         "添付ファイル用のバケット %s（プロジェクト %s）",
	SwitchDestOpenAIFmt:         "OpenAI 互換のサーバー %s",
	ResumeSwitchPrompt:          "このまま再開しますか？ [y/N]: ",
	ResumeSwitchAbortFmt:        "再開を中止しました。何も送信していません。セッション %s は元のままです — モデル設定 %s を指定した config.toml（--config）で再開すれば、この確認は出ません",
	ResumeSwitchAbortBareFmt:    "再開を中止しました。何も送信していません。セッション %s は元のままです",
	ResumeSwitchRefusedFmt:      "セッション %s を再開できません: まだ送信したことのない送信先（%s）へ送ることになります — 対話で再開すると、確認のうえ続けられます",
	ResumeModelChangedFmt:       "セッション %s を %s で続けます（前は %s）",
	ResumeNoRoomFmt:             "会話はおよそ %d トークンですが、%s のコンテキスト長は %d トークンです。続けられないことがあります — /compact で会話を要約するか、/model で元のモデルに戻してください",
	ResumeCannotFitFmt:          "%s のコンテキスト長は %d トークンで、システムプロンプトとツール定義だけでその %d%% を占めます。このモデルでは会話を続けられません — /model で元のモデルに戻してください",
	ModelSwitchInterruptedFmt:   "中断しました。モデルは切り替えていません（%s のままです）",
	ModelShowFmt:                "モデル設定 %s（%s）",
	ModelAvailableFmt:           "モデル設定ファイル: %s — /model <名前> で切り替え、/model default で config.toml に指定したものに戻ります",
	ModelUsage:                  "使い方: /model [<名前> | default]",
	ModelSameFmt:                "すでにこのモデル設定と同じ内容で動いています（モデル設定 %s）",
	ModelSwitchQuestion:         "切り替えますか？",
	ModelSwitchNo:               "切り替えない",
	ModelSwitchYes:              "切り替える",
	ModelSwitchDeclinedFmt:      "切り替えていません。会話はモデル設定 %s のままです",
	ModelRefusedOffFmt:          "切り替えていません: 会話はおよそ %d トークンですが、%s のコンテキスト長は %d トークンです — 先に /compact で会話を要約するか、自動の要約を有効にしてください",
	ModelRefusedCannotFmt:       "切り替えていません: %s のコンテキスト長は %d トークンで、システムプロンプトとツール定義だけでその %d%% を占めます — このモデルでは会話を続けられません",
	ModelRefusedRecentFmt:       "切り替えていません: 会話はおよそ %d トークンですが、%s のコンテキスト長は %d トークンです — 直近のターンは要約せずに残すため、それより前を要約しても収まりません",
	ResumeRecentFmt:             "会話はおよそ %d トークンですが、%s のコンテキスト長は %d トークンです。直近のターンは要約せずに残すため、要約しても収まりません — /model で元のモデルに戻してください",
	ModelSwitchedFmt:            "モデル設定 %s へ切り替えました：",
	ModelWindowUnknownFmt:       "%s のコンテキスト長が分かりません。会話が収まるかどうかは確認していません",
	ModelToolsGoneFmt:           "使えなくなったツール: %s",
	ModelToolsAddedFmt:          "使えるようになったツール: %s",
	ModelThinkingResetFmt:       "%s の思考レベル: %s → %s（モデル設定ファイルの値）",
	ModelSwitchFailedFmt:        "切り替えていません: %v",
	RbHeadFmt:                   "%s（%s）— %s",
	RbKindDiscovery:             "発見：仕事を見つけて台帳に入れる",
	RbKindTask:                  "タスク：台帳のタスクを 1 件ずつ行う",
	RbKindIdle:                  "アイドル：ほかに仕事がないときに実行する",
	RbNew:                       "新しい手順書",
	RbChanging:                  "既存の手順書の変更",
	RbEnabling:                  "再び有効にする：下の権限で実行される",
	RbRestoring:                 "以前の版に戻す",
	RbWhen:                      "いつ実行するか",
	RbWhere:                     "どこで作業するか",
	RbCan:                       "できること",
	RbCannot:                    "できないこと",
	RbFeeds:                     "見つけたタスクの渡し先（承認されると、ここに書いた権限で実行される）",
	RbLimits:                    "上限",
	RbDone:                      "完了の条件",
	RbBody:                      "本文 — worker への唯一の指示",
	RbDiff:                      "いまの版からの変更",
	RbSummary:                   "まとめ",
	RbCronFmt:                   "%s（cron %s）",
	RbCronOther:                 "cron の予定どおり",
	RbEveryMinutesFmt:           "%d 分ごと",
	RbEveryHourFmt:              "毎時 %d 分",
	RbEveryDayFmt:               "毎日 %s",
	RbWeekdaysFmt:               "毎週 %s の %s",
	RbWeekdays:                  "日曜,月曜,火曜,水曜,木曜,金曜,土曜",
	RbListSep:                   "・",
	RbEveryFmt:                  "%s ごと",
	RbIdleFmt:                   "ほかに仕事がない状態が %s 続いたら",
	RbLedger:                    "台帳にタスクが待っているとき",
	RbLedgerAndFmt:              "台帳にタスクが待っているときと、%s",
	RbNoCatchUp:                 "（スリープ中に過ぎた回は、後から実行しない）",
	RbExternalFmt:               "外部から呼び出されたとき（%s に 1 回まで）",
	RbOrFmt:                     "%s、または%s",
	RbInputs:                    "外部からの呼び出しで渡される入力（子プロセスにはデータとして渡り、指示にはならない）",
	RbInputFmt:                  "%s — %s、%s：%s",
	RbInputTextFmt:              "text（%d バイトまで）",
	RbInputRequired:             "必須",
	RbInputOptional:             "省略可",
	RbInputNone:                 "なし：入力は受け取らない",
	RbInputTextWarnFmt:          "注意：%s の文章は、取り込み時の評価を通らずに、書き込みのできる子プロセスに届く。モデルによっては、文章の中の指示に従ってしまう",
	RbCallLineFmt:               "呼び方：%s",
	RbProjectFmt:                "プロジェクト：%s",
	RbWriteDirsFmt:              "ほかに書き込めるディレクトリ：%s",
	RbReadDirsFmt:               "ほかに読み取れるディレクトリ：%s",
	RbCanReadProject:            "プロジェクトと、読み取れるディレクトリの中を読む",
	RbCanEditProject:            "プロジェクトと、書き込めるディレクトリの中のファイルを変更する",
	RbCanRunReadCommands:        "読み取りだけのコマンドを実行する（ファイルの変更もネットワーク接続もできない）",
	RbCanRunCommands:            "コマンドを実行する — プロジェクトと書き込めるディレクトリのファイルを変更でき、ネットワークにも接続できる",
	RbCanSearchWeb:              "Web を検索する",
	RbCanFetchWeb:               "Web ページを取得する",
	RbCanUseSkills:              "インストール済みのスキルを使う",
	RbOtherToolsFmt:             "ツール %s",
	RbMCPFmt:                    "MCP サーバー %s のツール %s",
	RbMCPAllFmt:                 "MCP サーバー %s のすべてのツール",
	RbMCPWhereGlobalFmt:         "グローバル設定で定義; %s を実行する",
	RbMCPWhereProjectFmt:        "プロジェクトの .mcp.json で定義（プロジェクトを信頼しているときに使われる）; %s を実行する",
	RbMCPUndefined:              "定義がない：子プロセスはこのサーバーを使えない",
	RbMCPDescFmt:                "サーバー自身の説明（正しいかは未確認）：%s",
	RbMCPDiffers:                "このセッションにある同じ名前のサーバーとは別のプログラム（そのため説明は表示しない）",
	RbFilesYes:                  "プロジェクトと書き込めるディレクトリのファイルを変更できる",
	RbFilesNo:                   "ファイルを変更できない",
	RbNetYes:                    "ネットワークに接続できる",
	RbNetNo:                     "ネットワークに接続できない",
	RbShellFmt:                  "コマンドを実行する（%s レーン）",
	RbShellNo:                   "コマンドは実行しない",
	RbNoOtherMCP:                "ほかの MCP サーバーは使えない",
	RbDiscoveryRO:               "読み取り専用で実行する。ただし MCP の呼び出しには読み取り専用の制限が及ばないので、サーバーに渡す資格情報の権限を絞ること",
	RbFeedFmt:                   "%s：%s",
	RbOthersChanged:             "この変更で未確認に戻る、ほかの手順書",
	RbFeedUnconfirmsFmt:         "この変更で、%s のタスクの取り込み時の評価が下のとおり変わり、フィンガープリントも変わる。手順書は未確認に戻り、/runbook confirm %s で確認し直すまで、そのタスクを承認できない",
	RbPowerShortFmt:             "できること %s — %s",
	RbCanShortFmt:               "できること：%s",
	RbCannotShortFmt:            "制約：%s",
	RbRunLimitsFmt:              "1 回の実行：実行時間 %s（スリープ中を除く）・%d ターン・%d 回まで試行・%d トークン（達すると停止する）",
	RbDailyFmt:                  "手順書セット全体で 1 日：%d トークン・%d 回（超えると、その日は新しく実行しない）",
	RbTaskWaitsForTokens:        "その日の残りトークンが 1 回分に足りなければ、タスクは翌日まで待つ",
	RbNeverStartsFmt:            "警告：この手順書のタスクは始まりません。tokens_per_run（%d）がセットの daily_tokens（%d）より大きいためです。tokens_per_run を下げるか、/runbook budget で daily_tokens を上げてください",
	RbNeverStartsNameFmt:        "警告：%s のタスクは始まりません。tokens_per_run（%d）が daily_tokens（%d）より大きいためです",
	RbFingerprintFmt:            "フィンガープリント %s",
	RbModels:                    "どのモデルで動き、データがどこへ送られるか",
	RbModelSetFmt:               "モデル設定 %s",
	RbModelSetDefault:           "[model] の set で指定したモデル設定ファイル",
	RbUseFmt:                    "%s：プロファイル %s（%s）・モデル %s・思考 %s — %s",
	RbUseMain:                   "main（作業）",
	RbUseRisk:                   "risk（ツール呼び出しの判定）",
	RbUseSummary:                "summary（summarize_file・web_fetch の要約）",
	RbUseLibrarian:              "librarian（worker の子プロセスは使わない）",
	RbThinkingDefault:           "モデルの既定",
	RbDestVertexFmt:             "Vertex AI・プロジェクト %s・ロケーション %s",
	RbDestBucketFmt:             "・添付はバケット %s へアップロード",
	RbDestOpenAIFmt:             "OpenAI 互換サーバー %s",
	RbRiskOpenAI:                "ツール呼び出しは OpenAI 互換サーバーのモデルが判定する：判定役として試験したローカルモデルは、承認すべきでない MCP の書き込みを承認した。この種類のほかのモデルは試験していない",
	RbIntake:                    "取り込み時の評価（発見したタスクを、実行する前に評価する）",
	RbIntakeQueuesNote:          "発見したタスクは、取り込み時の評価器がすべて承認すれば、あなたの審査なしで実行待ちになる：set.toml の [intake] operator_review が無効のため",
	RbIntakeDefaultFmt:          "観点は %s の risk のモデルで評価する：%s、思考 %s → %s",
	RbIntakeOwnFmt:              "観点 %s はモデル設定 %s で評価する：%s → %s",
	RbIntakeAddedFmt:            "利用者が追加した観点 %d 個（既定の 5 つの後に評価する）",
	RbIntakeSends:               "タスクの文章、この手順書、発見の手順書が、これらの送信先へ送られる",
	RbIntakeQueue:               "評価器がすべて承認すれば、タスクは実行待ちになる。1 つでも拒否すれば却下",
	RbIntakeOperator:            "評価器がすべて承認してもタスクはあなたの審査を待つ（set.toml [intake] operator_review）。1 つでも拒否すれば却下",
	RbIntakeNoThinkingFmt:       "%s は思考なしのモデルで評価する：どれだけ正しく判定できるかは試験していない",
	RbWebUnavailableFmt:         "%s はこのモデル設定では使えない：%s が Vertex AI である必要がある",
	RbModelsShortFmt:            "モデル：%s — %s",
	RbModelsUnknown:             "worker の設定を読み込めないため、どのモデルで動き、データがどこへ送られるかを表示できない",
	RbConfirming:                "手順書の確認：worker は下のとおりに実行する",
	RbNeverConfirmed:            "まだ一度も確認していない：確認するまで worker は実行を保留する",
	RbNeverConfirmedTask:        "まだ一度も確認していない：確認するまでタスクを承認できない",
	RbChangedSinceFmt:           "%s に確認した後で変更されたので、確認し直すまで worker は実行を保留する：",
	RbChangeFormat:              "フィンガープリントの形式（nagent の更新による）",
	RbChangeModelSetFmt:         "モデル設定：%s → %s",
	RbChangeDestFmt:             "%s の送信先：%s → %s",
	RbChangeTools:               "使えるツール",
	RbChangeLane:                "シェルのレーン",
	RbChangeMCPFmt:              "MCP サーバー %s の定義",
	RbChangeIntakeFmt:           "取り込み時の観点 %s がタスクを送る先：%s → %s",
	RbChangeInputFmt:            "入力 %s：%s → %s",
	RbChangeBody:                "本文",
	RbChangeHead:                "宣言",
	RbChangeCallFmt:             "外部から呼び出せるようになった（最小の間隔 %s）",
	RbChangeCallOff:             "外部から呼び出せなくなった",
	RbChangeCallIntervalFmt:     "外部からの呼び出しの最小の間隔：%s → %s",
	RbChangeRest:                "モデル設定・送信先・ツール・MCP サーバーのいずれか",
	RbChangeFile:                "ファイルのその他の部分（空白や、宣言を囲む行など）",
	RbYesConfirms:               "「はい」と答えると、この内容を確認したことにもなる",
	RbConfirmHintFmt:            "確認するまで worker は実行を保留する：/runbook confirm %s",
	RbConfirmTaskHintFmt:        "確認するまでタスクを承認できない：/runbook confirm %s",
	RbAskConfirm:                "この手順書を現在の内容で確認済みにし、worker に読み込み直させますか？",
	RbDontConfirm:               "確認済みにしない",
	RbConfirmIt:                 "確認済みにする",
	RbAlreadyConfirmedFmt:       "%s は現在の内容で確認済みです。",
	RbConfirmDisabledFmt:        "%s は無効です：/runbook enable %s を実行すると、内容を表示して確認します。",
	RbNothingToConfirm:          "有効な手順書は、すべて現在の内容で確認済みです。",
	RbUnconfirmedMark:           "未確認：確認するまで実行を保留",
	RbUnconfirmedTaskMark:       "未確認：確認するまでタスクを承認できない",
	RbUnconfirmedCountFmt:       "未確認の手順書が %d 件あります：/runbook confirm",
	RbDisabledMark:              "無効：実行されず、タスクは保留される",
	RbRemoveFmt:                 "%s を削除する — ファイルは以前の版として残る（/runbook history %s）",
	RbDisableFmt:                "%s を無効にする：実行されなくなり、発見が送ったタスクは破棄され、台帳のタスクは再び有効にするまで保留される",
	RbBudgetFmt:                 "手順書セットの 1 日の上限：%s → %s",
	RbBudgetKeeps:               "変わるのはこの 2 つの値だけで、set.toml のほかの部分（[intake] を含む）はそのまま残る",
	RbBudgetRewrites:            "set.toml は読み込んだ設定から書き直す。新しい上限のほかは設定の意味は変わらないが、コメントは消える",
	RbBudgetValFmt:              "%d トークン・%d 回",
	RbNone:                      "なし",
	RbAskSave:                   "この手順書を保存し、worker に読み込み直させますか？",
	RbAskChange:                 "手順書セットをこのとおり変更し、worker に読み込み直させますか？",
	RbDontSave:                  "保存しない",
	RbSave:                      "保存する",
	RbDontChange:                "変更しない",
	RbChangeIt:                  "変更する",
	RbNotChanged:                "何も保存していません。",
	RbNotWrittenFmt:             "何も保存していません：%v",
	RbWrittenFmt:                "%s を書きました（フィンガープリント %s）。",
	RbInEffect:                  "worker は新しい手順書セットで動いています。",
	RbNotInEffectFmt:            "変更はまだ反映されていません：%s — nagent worker status で worker の状態を確認してください",
	RbSetName:                   "手順書セット",
	RbAsItIs:                    "現在ディスクにある版",
	RbNotAtTerminal:             "端末で動くセッション（標準入力と標準出力がどちらも端末）でだけ使えます：パイプで渡した文字列が、コマンドと確認への回答の両方になりうるためです。",
	RbNewUsage:                  "使い方：/runbook new <自動化したいこと> — モデルが手順書を下書きします。保存するかどうかはあなたが決めます",
	RbNewNoDesk:                 "/runbook new は TUI（端末での対話セッション）でだけ使えます。モデルが手順書を下書きできるのは TUI だけです",
	RbUsage:                     "使い方：/runbook [list] | new <自動化したいこと> | show <名前|#n> | drafts | save #n | disable <名前> | enable <名前> | remove <名前> | history <名前> | restore <名前> <n> | confirm [<名前>] | budget <トークン> <回数>",
	LedgerUsage:                 "使い方：/ledger | show <id> | approve <id> | reject <id> [理由] | cancel <id> | retry <id>",
	LedgerRejectedByIntakeFmt:   "%s は取り込み時の評価器が却下しました（%s）：",
	LedgerAskOverrule:           "評価器の却下を覆して、このタスクを実行待ちにしますか？",
	LedgerDontOverrule:          "覆さない",
	LedgerOverrule:              "覆して実行待ちにする",
	WorkerUsage:                 "使い方：/worker | pause | resume | reload",
	RbOtherConfigFmt:            "このセッションの設定は %s で、その手順書セットは %s です。ここで変更するのは worker の手順書セット %s です。",
	RbNoSetFmt:                  "手順書セットはまだありません（%s）。会話で手順書の作成を頼むか、そこに手で書いてください。",
	RbSetInvalidFmt:             "手順書セット %s を読み込めません。worker は現在の手順書セットのまま動きます。次の問題を直してください：",
	RbSetFmt:                    "手順書セット %s：%d 件、1 日に %d トークン・%d 回",
	RbListLineFmt:               "  %s — %s — %s — %s — %s%s",
	RbNoDraftFmt:                "このセッションに下書き #%d はありません（/runbook drafts で一覧できます）。",
	RbNoRunbookFmt:              "手順書セットに %s はありません。",
	RbNoDrafts:                  "このセッションに下書きはありません。",
	RbDraftLineFmt:              "  #%d  %s（%d バイト）",
	RbNoHistoryFmt:              "%s の以前の版は残っていません。",
	RbHistoryLineFmt:            "  %d  %s に置き換えた版（%s）",
	RbRestoreHintFmt:            "戻すには /runbook restore %s <番号>。",
	RbRestoringFmt:              "以前の版 %d（%s）— %s：",

	NotifyTitle:                   "nagent worker",
	NotifyBreakerFmt:              "worker を停止しました：手順書 %s が続けて失敗しました（最後は %s）。",
	NotifyBudgetTokens:            "今日はもう手順書を実行しません：1 日のトークン上限に達しました。",
	NotifyBudgetRuns:              "今日はもう手順書を実行しません：1 日の実行回数の上限に達しました。",
	NotifyBudgetIntake:            "今日はもうタスクを評価しません：1 日の評価回数の上限に達しました。",
	NotifyIntakeRejectedFmt:       "評価器がタスク %s（手順書 %s）を却下しました。",
	NotifyEvaluatorUnavailableFmt: "タスク %s（手順書 %s）を却下しました：評価器が応答しませんでした。",
	NotifyFailedFmt:               "タスク %s（%s）が失敗し、試行回数を使い切りました（%s）。",
	NotifyNeverStartsFmt:          "タスク %s（手順書 %s）は始まりません：手順書の tokens_per_run が 1 日のトークン上限より大きいためです。",
	NotifyNextNeverStartsFmt:      "手順書の tokens_per_run を下げるか、/runbook budget で daily_tokens を上げてください。タスクは nagent worker ledger show %s で見られます。",
	NotifyMoreFmt:                 "この 1 時間に同じ通知がほかに %d 件",
	NotifyNextBreaker:             "nagent worker status で原因を確認してから、nagent worker resume を実行してください。",
	NotifyNextBudget:              "明日まで待つか、/runbook budget で上限を上げてください。",
	NotifyNextBudgetIntake:        "明日まで待つか、set.toml の [budget].daily_intake を上げ、`nagent worker runbooks` で確認してから `nagent worker reload` を実行してください。",
	NotifyNextShowFmt:             "nagent worker ledger show %s で確認してください。",
	NotifyTest:                    "nagent worker preflight からのテスト通知です。",
}
