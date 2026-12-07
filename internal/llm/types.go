// Package llm defines the backend abstraction and the Vertex AI Gemini
// implementation. The agent loop depends only on the Backend interface so
// tests can drive it with a scripted mock.
package llm

import (
	"context"
	"time"
)

// Role identifies who produced a message.
type Role string

// Message roles. The system prompt travels separately (SystemInstruction),
// not as a message.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolCall is one function call requested by the model.
//
// The JSON tags are load-bearing, not decoration: a Message is written
// verbatim to the session transcript and read back to resume a session
// (gem-agent ADR-0005), so these names are a persisted format. []byte fields
// round-trip as base64 through encoding/json.
type ToolCall struct {
	ID   string         `json:"id,omitempty"`
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
	// ThoughtSignature is the Gemini 3 opaque continuation token attached
	// to the function-call part. It must be echoed back on the same part
	// shape in the next request or the API fails with 400 (gem-agent ADR-0009
	// pattern, ported from shell-agent-v2).
	ThoughtSignature []byte `json:"thought_signature,omitempty"`
	// ArgsError is set when the model's arguments were not a JSON
	// object: the raw text could not be parsed, so Args is nil and the
	// executor returns this error to the model instead of running the
	// tool (design §3.2; from lagent 8c9ad65 internal/llm/types.go). Only
	// the kind=openai backend sets it: Gemini sends arguments already
	// parsed.
	ArgsError string `json:"args_error,omitempty"`
	// Via is the name the model called when routing replaced Name with
	// the tool it reaches (mcp_call, nagent design §18.7); "" otherwise.
	// Set by the executor's loop, after the assistant message was
	// recorded, so it is never persisted or sent.
	Via string `json:"-"`
}

// ArgsNotBegun is the ArgsError of a last call that a response cut by
// the output limit (finish_reason "length") stopped after its name and
// before any argument text: parsing it as "{}" would run the tool on its
// defaults. The executor keys its route on this exact text (lagent
// fc8d528).
const ArgsNotBegun = "arguments are not a JSON object: the output ended before the arguments began"

// Attachment is file or directory content pulled in by an @-reference.
// It is stored apart from Content because it is untrusted data: the
// agent wraps it in the turn's nonce tag, exactly like a tool result.
type Attachment struct {
	Ref     string `json:"ref"`
	Kind    string `json:"kind"`
	Content string `json:"content,omitempty"`
	// Data and MIME carry binary content — images (gem-agent ADR-0012),
	// documents (gem-agent ADR-0026), inline media (gem-agent ADR-0027). []byte round-trips
	// as base64 through the transcript, so a resumed session keeps the
	// screenshots it was looking at.
	Data []byte `json:"data,omitempty"`
	MIME string `json:"mime,omitempty"`
	// URI references bucket-routed media (gem-agent ADR-0027): the transcript
	// stores the gs:// URI, not the bytes — resume stays cheap, and
	// re-reading the media works while the object exists (retention is
	// the operator's bucket lifecycle).
	URI string `json:"uri,omitempty"`
}

// Message is one turn in the conversation history.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content,omitempty"`
	// Attachments accompany a user message (@-references).
	Attachments []Attachment `json:"attachments,omitempty"`

	// Assistant-role fields.
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	// ThoughtPartSigs holds signatures of thought parts (text filtered
	// out at parse time; the signature is the load-bearing payload).
	ThoughtPartSigs [][]byte `json:"thought_part_sigs,omitempty"`
	// TextPartSig holds the signature attached to the text part, if any.
	TextPartSig []byte `json:"text_part_sig,omitempty"`

	// Tool-role fields.
	ToolName   string `json:"tool_name,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	// RoutedTo is the registered name a call through mcp_call was routed
	// to (nagent design §18.7). ToolName stays the name the model called,
	// since Vertex needs a function's answer under its call's name; this
	// is the record of what actually ran. Never sent to a model.
	// Additive: an old build resuming a transcript that carries it
	// ignores it.
	RoutedTo string `json:"routed_to,omitempty"`
	// Notice marks a user-role message the runtime wrote: an alarm's
	// notice, or an abandoned call's late return (design §20.3). Set
	// only by the agent's notice builders; read to keep a summary and
	// the session list from taking it for the operator's words. It
	// grants no trust: the send-time wrap does not read it. Additive:
	// an old build resuming a transcript that carries it ignores it.
	Notice bool `json:"notice,omitempty"`
	// Denial marks a gate-denial result (gem-agent ADR-0060): content authored by
	// nagent and the operator, no one else — so the send-time wrap
	// treats it as trusted. Set in exactly one place, the executor's
	// denial path; recognizing denials by content instead would let any
	// tool output shaped like one ride unwrapped. Additive field: old
	// builds resuming a transcript that carries it just wrap the denial
	// as before.
	Denial bool `json:"denial,omitempty"`
	// RuntimeNote is nagent's own words appended to a tool result
	// outside the nonce tag (gem-agent ADR-0075 §3): what the runtime measured
	// about a remote tool's repeated identical failure, and the action
	// to take. Trusted by provenance exactly like Denial — set in one
	// place, the executor — never recognized by content. Additive: an
	// old build resuming a transcript that carries it drops the note
	// from the replay and nothing else.
	RuntimeNote string `json:"runtime_note,omitempty"`
	// Saved lists the files the runtime wrote for this result — every
	// MCP text block, whatever its size (gem-agent ADR-0105 §1). It is the record
	// evidence is checked against: set by the executor from what the
	// intake reported, never parsed out of the result text, which a
	// server writes. The model reads it as nagent's own note outside
	// the nonce tag. Additive: an old build resuming a transcript that
	// carries it ignores it.
	Saved []SavedFile `json:"saved,omitempty"`
}

// SavedFile is one entry of Message.Saved.
type SavedFile struct {
	Path   string `json:"path,omitempty"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256,omitempty"`
	// Error says why the block was not saved; Path is empty then.
	Error string `json:"error,omitempty"`
}

// ToolDef describes one tool to the model.
type ToolDef struct {
	Name        string
	Description string
	Parameters  map[string]any
}

// Usage is one model call's token spend, in the buckets billing uses
// (gem-agent ADR-0057). Thoughts are NOT part of Output — the API reports them
// separately and bills them as output — and Cached is a discounted
// SHARE of Prompt, not an addition to it. Both measured live. ToolPrompt
// is the fourth addend of the API's total (gem-agent ADR-0066): the results of
// the provider's built-in tools (search grounding, URL context) fed
// back to the model as input, billed as input and never cached — zero
// everywhere but the web side calls. Total is the API's own
// totalTokenCount, kept so an aggregator can check itself instead of
// undercounting quietly: prompt + output + thoughts + tool_prompt.
//
// CacheWrite is what the call wrote to the destination's prompt cache
// (design §21.4): the count a kind=openai server returns as
// prompt_tokens_details.cache_write_tokens, kept as it came. On the one
// destination measured (Amazon Bedrock, 22 answers) it was a share of
// Prompt that did not overlap Cached; that is a measured fact, not a
// definition, and nothing here computes with it — the checksum above is
// unchanged. Zero means the destination returned 0 or did not return the
// count: Vertex AI never does.
//
// Every field is a token count. The three operations on them — to a usage
// record, back from one, and adding two — are session.UsageRecord's
// SetTokens and Tokens, and Add below; a count added here reaches every
// record through them, and a test walks the fields by reflection so that
// one left out of any of the three fails.
type Usage struct {
	Prompt     int `json:"prompt"`
	Output     int `json:"output"`
	Thoughts   int `json:"thoughts"`
	Cached     int `json:"cached"`
	CacheWrite int `json:"cache_write"`
	ToolPrompt int `json:"tool_prompt"`
	Total      int `json:"total"`
}

// Empty reports a call that spent nothing — nothing to account for.
func (u Usage) Empty() bool { return u.Prompt == 0 && u.Output == 0 && u.Thoughts == 0 }

// Add returns the sum of two spends, count by count: the one place token
// counts are added (the main loop's running total and the sum of a child
// agent's rounds).
func (u Usage) Add(v Usage) Usage {
	return Usage{
		Prompt:     u.Prompt + v.Prompt,
		Output:     u.Output + v.Output,
		Thoughts:   u.Thoughts + v.Thoughts,
		Cached:     u.Cached + v.Cached,
		CacheWrite: u.CacheWrite + v.CacheWrite,
		ToolPrompt: u.ToolPrompt + v.ToolPrompt,
		Total:      u.Total + v.Total,
	}
}

// Response is the parsed result of one model turn.
type Response struct {
	Content         string
	ToolCalls       []ToolCall
	ThoughtPartSigs [][]byte
	TextPartSig     []byte
	PromptTokens    int
	OutputTokens    int
	// CachedTokens counts prompt tokens served from the implicit cache
	// (gem-agent ADR-0018) — the measured answer to "is caching actually firing".
	CachedTokens int
	// CacheWriteTokens counts prompt tokens the call wrote to the
	// destination's prompt cache (design §21.4): read only from a
	// kind=openai usage object's prompt_tokens_details.cache_write_tokens,
	// and 0 when the destination does not return it.
	CacheWriteTokens int
	// FinishReason and BlockReason explain a response that carries no
	// text — without them, "the model returned nothing" is untriageable
	// (MAX_TOKENS spent on thinking reads exactly like a safety block).
	FinishReason string
	BlockReason  string
	// ThoughtTokens counts reasoning tokens, which are billed as output
	// and consume the output budget on thinking models.
	ThoughtTokens int
	// ToolPromptTokens counts built-in tool results fed back as input
	// (gem-agent ADR-0066) — the fourth addend of TotalTokens, structurally zero
	// on the main loop, which enables no provider tool.
	ToolPromptTokens int
	// TotalTokens is the API's own totalTokenCount — the checksum for
	// the buckets above (gem-agent ADR-0057, gem-agent ADR-0066).
	TotalTokens int
	// Timing is how long the call took (design §19.5). Not part of
	// Usage: the accounting shape stays tokens only.
	Timing Timing
}

// Timing is one model call's times (design §19.5).
type Timing struct {
	// Call runs from the start of the call to its return, retries and
	// their waits included.
	Call time.Duration
	// Attempt runs from the start of the last attempt to the return.
	Attempt time.Duration
	// FirstChunk runs from the start of the last attempt to its first
	// chunk of any kind — when the server began to answer. 0 when no
	// chunk arrived, and for a call that does not stream.
	FirstChunk time.Duration
}

// callClock takes a call's times as it runs.
type callClock struct {
	start, attempt, first time.Time
}

func startCall() *callClock { return &callClock{start: time.Now()} }

// newAttempt marks an attempt's start, forgetting the previous one's
// first chunk.
func (c *callClock) newAttempt() {
	c.attempt = time.Now()
	c.first = time.Time{}
}

// chunk marks a chunk; only the attempt's first counts.
func (c *callClock) chunk() {
	if c.first.IsZero() {
		c.first = time.Now()
	}
}

func (c *callClock) timing() Timing {
	now := time.Now()
	t := Timing{Call: now.Sub(c.start), Attempt: now.Sub(c.attempt)}
	if !c.first.IsZero() {
		t.FirstChunk = c.first.Sub(c.attempt)
	}
	return t
}

// Usage returns the call's spend as the accounting record shape.
func (r *Response) Usage() Usage {
	if r == nil {
		return Usage{}
	}
	return Usage{Prompt: r.PromptTokens, Output: r.OutputTokens,
		Thoughts: r.ThoughtTokens, Cached: r.CachedTokens,
		CacheWrite: r.CacheWriteTokens,
		ToolPrompt: r.ToolPromptTokens, Total: r.TotalTokens}
}

// Truncated reports a kind=openai turn cut by the output budget
// (finish_reason "length"; from lagent 8c9ad65, design §3.1): Content
// and ToolCalls are what arrived before it ran out, and the last call
// may be cut. Gemini's MAX_TOKENS is not this: its function calls arrive
// whole, so no call of its can be cut.
func (r *Response) Truncated() bool { return r != nil && r.FinishReason == "length" }

// EndedEarly is why a response ended other than normally, in the
// backend's own word, or "" when it ended normally (gem-agent ADR-0021
// §8: anything but a normal end is said). The two vocabularies do not
// overlap, so one method serves both backends (design B-llm-05): Gemini
// ends normally on STOP, an OpenAI-compatible server on stop or
// tool_calls; a content-filter block reason wins over either.
func (r *Response) EndedEarly() string {
	if r == nil {
		return ""
	}
	if r.BlockReason != "" {
		return r.BlockReason
	}
	switch r.FinishReason {
	case "", "STOP", "stop", "tool_calls":
		return ""
	}
	return r.FinishReason
}

// Backend is one LLM provider. onText receives streamed text deltas as
// they arrive; the returned Response carries the accumulated turn.
type Backend interface {
	ChatStream(ctx context.Context, system string, messages []Message, tools []ToolDef, onText func(string)) (*Response, error)
}

// RetryEvent is one backoff retry a model call scheduled: a wait the
// model did not cause. Unlike a StreamEvent it is meant to be kept
// (gem-agent ADR-0116): from the outside a wait on a 429 and a slow answer are
// the same silence, and afterwards only a record tells which it was.
type RetryEvent struct {
	// Model is the model the failed attempt addressed.
	Model string
	// Source is which kind of call it was, in the words the usage
	// record uses ("main", "risk", "compact", …): the caller's WithSource.
	// "" when the caller did not say.
	Source string
	// Attempt is the attempt about to start (2 is the first retry),
	// out of Max.
	Attempt int
	Max     int
	// Cause is the HTTP status that failed the attempt before it
	// ("429", "503", …).
	Cause string
	// Status is the endpoint's machine-readable status for that attempt
	// ("RESOURCE_EXHAUSTED", "UNAVAILABLE", …), or "" when it sent none
	// that is a plain token. The endpoint's message is not kept: it is
	// free text this runtime does not control.
	Status string
	// DelayMS is the backoff wait before Attempt starts.
	DelayMS int
}

// The sources of the one-shot calls this package makes itself; they are
// the usage record's names for the same calls.
const (
	SourceWebSearch = "web_search"
	SourceWebFetch  = "web_fetch"
)

type sourceKey struct{}

// WithSource names the kind of model call made under ctx, for the retry
// record. The outermost name stands: a call made on behalf of another —
// the agentic search child's own loop — keeps the name of the tool that
// started it, as its usage record does.
func WithSource(ctx context.Context, source string) context.Context {
	if _, ok := ctx.Value(sourceKey{}).(string); ok {
		return ctx
	}
	return context.WithValue(ctx, sourceKey{}, source)
}

func sourceOf(ctx context.Context) string {
	s, _ := ctx.Value(sourceKey{}).(string)
	return s
}

// StreamEvent is turn observability (gem-agent ADR-0033): the backend reports
// stream liveness, retries, and thought summaries to whoever is
// watching (the TUI). Events are display-only — nothing here enters
// the history or the transcript; a retry is also reported as a
// RetryEvent, which is kept (gem-agent ADR-0116).
type StreamEvent struct {
	// Kind: "chunk" (any chunk arrived — liveness), "thought" (a
	// thought-summary delta; Thought carries the text), or "retry"
	// (a backoff retry was scheduled; Attempt/Max/Cause/DelayMS set).
	Kind    string
	Thought string
	Attempt int
	Max     int
	Cause   string
	DelayMS int
}
