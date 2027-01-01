package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
)

// OpenAI is the backend of a kind=openai profile: any server speaking the
// OpenAI-compatible chat/completions API — LM Studio, mlx-serve, Ollama,
// or another. The HTTP layer is stdlib only and the SSE reader is
// hand-written (the llm-cli approach; org supply-chain policy — no SDK,
// no community client).
//
// Brought over from lagent internal/llm/openai.go at 8c9ad65 (nagent
// ADR-0001), with lagent's later fc8d528 (a call the output limit cut
// before its arguments began is not run on "{}"). What changed on the
// way, all to give it the shape the session holds of a Vertex backend
// (design §3.1, §3.3): the thinking dial and the slots derived from it
// (WithModel, WithThinking), the retry record (gem-agent ADR-0116), the
// thoughts switch, and the trace directory as a profile item instead of
// an environment variable read here.
//
// The provider name selects one thing: where ContextWindow asks. The
// conversation itself is sent the same way to every provider.
type OpenAI struct {
	baseURL  string // ".../v1", no trailing slash
	origin   string // scheme://host[:port], for the provider-native probes
	model    string
	apiKey   string
	provider string
	http     *http.Client
	// observer receives StreamEvents; nil = nobody watching. Set once
	// at startup, before any turn — deliberately immutable.
	observer func(StreamEvent)
	// includeThoughts lets the reasoning deltas reach the observer — the
	// [tui].show_thoughts switch the Vertex backend takes as
	// IncludeThoughts. A server sends them either way; this only says
	// whether anyone is shown them.
	includeThoughts bool
	// retries is the retry recorder, shared with every copy WithModel
	// and WithThinking make, as the Vertex backend's is: a slot's retry
	// is the same wait on the same server (gem-agent ADR-0116).
	retries *atomic.Pointer[func(RetryEvent)]
	// meter receives every call's spend (design §16.2), shared by the
	// copies as retries is; local says the server is this machine.
	meter *meterSink
	local bool
	// traceDir, when set (the profile's trace), receives every request
	// body and the raw SSE reply as files: the only way to read an odd
	// completion — an empty one, a swallowed tool call — as the server
	// sent it. Off by default; a trace write failure is reported as the
	// turn's error rather than silently dropping the trace. The files
	// are the whole conversation as sent, reasoning deltas included
	// (lagent ADR-0009 keeps those out of everything else), so the directory
	// is 0700 and each file 0600, as the transcript is.
	traceDir string
	// traceSeq numbers the trace files. A pointer, shared by the copies
	// WithModel and WithThinking make, and by every client in the process
	// (traceCounter): two profiles may name the same directory, and two
	// files must never share a name (pre-release review).
	traceSeq *atomic.Int64
	// thinking is the dial: its level rides every request as
	// `reasoning_effort` when set (lagent ADR-0009, design §2.3), and
	// "" sends nothing. The same type and the same swap-as-a-whole as
	// the Vertex backend's, so /thinking turns either.
	thinking *atomic.Pointer[thinkingSetting]
}

// A trace is private to the operator: the same modes the transcript
// uses (internal/session), because the trace holds strictly more — the
// system prompt with the instruction files, every tool result, and the
// reasoning deltas no other file keeps. An existing directory or file
// keeps its mode; these apply to what the runtime creates.
const (
	traceDirMode   = 0o700
	traceFileMode  = 0o600
	traceFileFlags = os.O_WRONLY | os.O_CREATE | os.O_EXCL // never over another call's record
)

// Providers ContextWindow knows how to ask.
const (
	ProviderLMStudio = "lmstudio"
	ProviderMLXServe = "mlxserve"
	ProviderOllama   = "ollama"
	ProviderOpenAI   = "openai"
)

// NewOpenAI creates the backend. baseURL is the API root the server
// documents (LM Studio: http://localhost:1234/v1); a base without the
// /v1 suffix is accepted and completed. apiKey may be empty — local
// servers need none. provider is one of the Provider constants.
// traceDir is the profile's trace directory ("" = no trace), thinking
// the level sent as reasoning_effort ("" = none sent), and
// includeThoughts whether reasoning deltas reach the observer.
func NewOpenAI(baseURL, model, apiKey, provider, traceDir, thinking string, includeThoughts bool) (*OpenAI, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		// Not the value: it may hold a password or a key.
		return nil, errors.New("llm: base_url is not an absolute URL")
	}
	switch provider {
	case ProviderLMStudio, ProviderMLXServe, ProviderOllama, ProviderOpenAI:
	default:
		return nil, fmt.Errorf("llm: provider %q is not one of lmstudio, mlxserve, ollama, openai", provider)
	}
	if model == "" {
		return nil, errors.New("llm: model is empty")
	}
	base := u.String()
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return &OpenAI{
		baseURL:  base,
		origin:   u.Scheme + "://" + u.Host,
		model:    model,
		apiKey:   apiKey,
		provider: provider,
		// No client-wide timeout: a turn legitimately runs for minutes
		// on a local model, and the context carries the cancel. Dial
		// and header timeouts still bound a server that never answers.
		http: &http.Client{Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			ResponseHeaderTimeout: 10 * time.Minute,
		}},
		traceDir:        traceDir,
		traceSeq:        &traceCounter,
		thinking:        newThinking(thinking, mainThinkingKey),
		includeThoughts: includeThoughts,
		retries:         &atomic.Pointer[func(RetryEvent)]{},
		meter:           &meterSink{},
		local:           loopbackHost(base),
	}, nil
}

// Thinking returns the level in force ("" = none sent).
func (o *OpenAI) Thinking() string { return o.thinkingNow().level }

// SetThinking turns this backend's dial (gem-agent ADR-0098), from the
// next request. Only the main backend is turned; the slots hold dials
// of their own.
func (o *OpenAI) SetThinking(level string) {
	o.thinking.Store(&thinkingSetting{level: level, key: liveThinkingKey})
}

func (o *OpenAI) thinkingNow() thinkingSetting {
	if o.thinking == nil {
		return thinkingSetting{key: mainThinkingKey}
	}
	return *o.thinking.Load()
}

// WithModel returns a backend on the same server, key and trace
// addressing another model — a slot on main's profile. As the Vertex
// backend's WithModel (gem-agent ADR-0025 §2, gem-agent ADR-0033 §3): the dial is
// not inherited, and neither are the thoughts nor the observer, since a
// side call's stream has no audience. The retry recorder is shared.
// Compose WithThinking after this (gem-agent ADR-0082 §3).
func (o *OpenAI) WithModel(name string) *OpenAI {
	out := *o
	out.model = name
	out.thinking = newThinking("", mainThinkingKey)
	out.includeThoughts, out.observer = false, nil
	return &out
}

// WithThinking returns a copy at the given level with a dial of its own
// (gem-agent ADR-0098 §5); key is the config key that set it.
func (o *OpenAI) WithThinking(level, key string) *OpenAI {
	out := *o
	out.thinking = newThinking(level, key)
	return &out
}

// SetRetryRecorder installs the sink for retries on this backend and on
// every copy of it, made before or after (gem-agent ADR-0116). fn runs on
// whichever goroutine made the call.
func (o *OpenAI) SetRetryRecorder(fn func(RetryEvent)) {
	if o.retries != nil {
		o.retries.Store(&fn)
	}
}

// retried reports that attempt (1-based, the one about to start) was
// scheduled after delay. Status stays "": an OpenAI-compatible server
// sends no machine-readable status token, and its body is free text this
// runtime does not keep (gem-agent ADR-0116).
func (o *OpenAI) retried(ctx context.Context, attempt int, err error, delay time.Duration) {
	if o.retries == nil {
		return
	}
	if fn := o.retries.Load(); fn != nil && *fn != nil {
		(*fn)(RetryEvent{Model: o.model, Source: sourceOf(ctx), Attempt: attempt, Max: maxStreamAttempts,
			Cause: openaiRetryCause(err), DelayMS: int(delay.Milliseconds())})
	}
}

// traceFiles opens the request and response trace files for one
// attempt, or returns nils when tracing is off.
func (o *OpenAI) traceFiles() (reqW, respW *os.File, err error) {
	if o.traceDir == "" {
		return nil, nil, nil
	}
	if err := os.MkdirAll(o.traceDir, traceDirMode); err != nil {
		return nil, nil, fmt.Errorf("llm trace: %w", err)
	}
	// The process id makes the name unique across processes too: two
	// sessions may trace into one directory, and O_EXCL would otherwise
	// fail the second's call (pre-release review).
	stamp := fmt.Sprintf("%s-%d-%03d", time.Now().Format("20060102-150405.000"), os.Getpid(), o.traceSeq.Add(1))
	reqW, err = os.OpenFile(filepath.Join(o.traceDir, stamp+"-request.json"), traceFileFlags, traceFileMode)
	if err != nil {
		return nil, nil, fmt.Errorf("llm trace: %w", err)
	}
	respW, err = os.OpenFile(filepath.Join(o.traceDir, stamp+"-response.sse"), traceFileFlags, traceFileMode)
	if err != nil {
		_ = reqW.Close()
		return nil, nil, fmt.Errorf("llm trace: %w", err)
	}
	return reqW, respW, nil
}

// SetObserver installs the turn-observability sink. Call before the
// first turn; events fire from the streaming goroutine.
func (o *OpenAI) SetObserver(fn func(StreamEvent)) { o.observer = fn }

func (o *OpenAI) observe(ev StreamEvent) {
	if o.observer != nil {
		o.observer(ev)
	}
}

// Model names the model every call goes to.
func (o *OpenAI) Model() string { return o.model }

// Provider names the server kind ContextWindow asks.
func (o *OpenAI) Provider() string { return o.provider }

// APIError is a non-2xx answer from the server, body included: a local
// server's 400 names the field it rejected, and that text is the only
// diagnostic there is.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	// Cut on a rune boundary (lagent 0664e9d): a local server's error
	// text can be in any script, and a byte cut could end it inside a
	// character.
	if cut := string(bounded.CutRunes([]byte(body), 600)); len(cut) < len(body) {
		body = cut + "…"
	}
	return fmt.Sprintf("API error %d: %s", e.Status, body)
}

// traceCounter is the one sequence every client numbers its trace files
// from.
var traceCounter atomic.Int64

// --- wire types --------------------------------------------------------

type wireRequest struct {
	Model         string             `json:"model"`
	Messages      []wireMessage      `json:"messages"`
	Tools         []wireTool         `json:"tools,omitempty"`
	Stream        bool               `json:"stream"`
	StreamOptions *wireStreamOptions `json:"stream_options,omitempty"`
	// ReasoningEffort is the use's thinking level, verbatim; absent
	// when unset (lagent ADR-0009, design §2.3).
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

type wireStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// wireMessage serialises content as a string when there are no parts
// and as a part list otherwise (the multimodal shape).
type wireMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"-"`
	Parts      []wirePart     `json:"-"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

func (m wireMessage) MarshalJSON() ([]byte, error) {
	type alias struct {
		Role       string         `json:"role"`
		Content    any            `json:"content"`
		ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
		ToolCallID string         `json:"tool_call_id,omitempty"`
	}
	a := alias{Role: m.Role, ToolCalls: m.ToolCalls, ToolCallID: m.ToolCallID}
	if len(m.Parts) > 0 {
		a.Content = m.Parts
	} else {
		a.Content = m.Content
	}
	return json.Marshal(a)
}

type wirePart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *wireImageURL `json:"image_url,omitempty"`
}

type wireImageURL struct {
	URL string `json:"url"`
}

type wireToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string      `json:"type"`
	Function wireToolDef `json:"function"`
}

type wireToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

// streamChunk is one SSE data payload. Every field is optional on the
// wire; the final usage chunk carries no choices at all.
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
			// LM Studio and vLLM name the reasoning delta
			// reasoning_content; some servers say reasoning. Both are
			// display-only here.
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *wireUsage `json:"usage"`
}

type wireUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	PromptDetails    *struct {
		CachedTokens int `json:"cached_tokens"`
		// CacheWriteTokens is what the call wrote to the server's prompt
		// cache. Amazon Bedrock returns it; with a server that does not,
		// it stays zero (design §21.4).
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

// --- request building --------------------------------------------------

// buildMessages converts the history to the wire shape. Tool-call ids
// pair an assistant's calls with the tool results that follow; a
// history whose ids are empty (a transcript from a server that sent
// none) gets synthetic ids, the same on both sides of the pair.
func buildMessages(system string, messages []Message) ([]wireMessage, error) {
	var out []wireMessage
	if system != "" {
		out = append(out, wireMessage{Role: "system", Content: system})
	}
	var pendingIDs []string // ids of the last assistant turn's calls, consumed in order
	synth := 0
	last := lastUserIndex(messages)
	for i, m := range messages {
		switch m.Role {
		case RoleAssistant:
			pendingIDs = nil
			if m.Content == "" && len(m.ToolCalls) == 0 {
				continue // nothing to say; an empty message is a wasted turn
			}
			w := wireMessage{Role: "assistant", Content: m.Content}
			for _, tc := range m.ToolCalls {
				id := tc.ID
				if id == "" {
					synth++
					id = fmt.Sprintf("call_%d", synth)
				}
				pendingIDs = append(pendingIDs, id)
				args := "{}"
				if tc.Args != nil {
					b, err := json.Marshal(tc.Args)
					if err != nil {
						return nil, fmt.Errorf("llm: tool call %s arguments: %w", tc.Name, err)
					}
					args = string(b)
				}
				w.ToolCalls = append(w.ToolCalls, wireToolCall{ID: id, Type: "function",
					Function: wireFunction{Name: tc.Name, Arguments: args}})
			}
			out = append(out, w)
		case RoleTool:
			id := m.ToolCallID
			if id == "" && len(pendingIDs) > 0 {
				id = pendingIDs[0]
			}
			if len(pendingIDs) > 0 {
				pendingIDs = pendingIDs[1:]
			}
			// The wire has no image slot on a tool message. An image a
			// tool returned (an MCP screenshot) follows as a user
			// message that says where it came from. Any other attachment
			// — a document read on Vertex before a switch (design
			// §30.10) — becomes a note after the result, outside its wrap.
			var parts []wirePart
			content := m.Content
			for _, att := range m.Attachments {
				if p, ok := imagePart(att); ok {
					parts = append(parts, p)
				} else if len(att.Data) > 0 || att.URI != "" {
					content += "\n" + toolAttachmentNote(att)
				}
			}
			out = append(out, wireMessage{Role: "tool", ToolCallID: id, Content: content})
			if len(parts) > 0 {
				label := fmt.Sprintf("[image returned by tool %s]", m.ToolName)
				out = append(out, wireMessage{Role: "user", Parts: append([]wirePart{{Type: "text", Text: label}}, parts...)})
			}
		default: // RoleUser
			pendingIDs = nil
			var parts []wirePart
			text := m.Content
			for _, att := range m.Attachments {
				if p, ok := imagePart(att); ok {
					parts = append(parts, p)
					continue
				}
				// An earlier message's document or bucket object was
				// given to a model before a switch: it is named in a note
				// instead, so the conversation can go on here (design
				// §30.10). In the newest message it is a fault — the new
				// input is narrowed to images before it gets here.
				switch {
				case i < last && (len(att.Data) > 0 || att.URI != ""):
					text = joinNote(text, userAttachmentNote(att))
				case len(att.Data) == 0:
					// text attachments are flattened into Content by the
					// agent; a bucket object in the newest message cannot
					// be sent and is left out, as it always was
				default:
					return nil, fmt.Errorf("llm: attachment %s (%s) is not an image; this backend sends images only", att.Ref, att.MIME)
				}
			}
			if text != "" {
				parts = append([]wirePart{{Type: "text", Text: text}}, parts...)
			}
			if len(parts) == 0 {
				continue
			}
			if len(parts) == 1 && parts[0].Type == "text" {
				out = append(out, wireMessage{Role: "user", Content: parts[0].Text})
			} else {
				out = append(out, wireMessage{Role: "user", Parts: parts})
			}
		}
	}
	return out, nil
}

// lastUserIndex is the index of the newest user message, -1 if none.
func lastUserIndex(messages []Message) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == RoleUser {
			return i
		}
	}
	return -1
}

// userAttachmentNote names an attachment the operator gave with @ to a
// model before a switch (design §30.10): the name and the type are the
// operator's own.
func userAttachmentNote(att Attachment) string {
	what := fmt.Sprintf("%q", att.Ref)
	if m := noteMIME(att.MIME); m != "" {
		what += " (" + m + ")"
	}
	return "[attachment " + what + " was given to an earlier model only; it cannot be sent to this one]"
}

// toolAttachmentNote is the note for a tool result's attachment. Its name
// and type are the server's, so the name is left out and the type is
// given only in the type/subtype shape.
func toolAttachmentNote(att Attachment) string {
	what := "an attachment"
	if m := noteMIME(att.MIME); m != "" {
		what = "an attachment (" + m + ")"
	}
	return "[this result carried " + what + " that was given to an earlier model only; it cannot be sent to this one]"
}

// mimeShape is a media type's type/subtype, without parameters.
var mimeShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,63}/[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,63}$`)

// noteMIME is a MIME type as a note may carry it: the type/subtype shape,
// or "" (a parameter or anything else is left out).
func noteMIME(m string) string {
	m, _, _ = strings.Cut(m, ";")
	m = strings.TrimSpace(m)
	if !mimeShape.MatchString(m) {
		return ""
	}
	return m
}

func joinNote(text, note string) string {
	if text == "" {
		return note
	}
	return text + "\n\n" + note
}

// SentAsImage reports whether an OpenAI-compatible request carries att
// itself: inline image bytes. Any other attachment is replaced by a note
// (design §30.10).
func SentAsImage(att Attachment) bool {
	return len(att.Data) > 0 && strings.HasPrefix(att.MIME, "image/")
}

func imagePart(att Attachment) (wirePart, bool) {
	if !SentAsImage(att) {
		return wirePart{}, false
	}
	return wirePart{Type: "image_url", ImageURL: &wireImageURL{
		URL: "data:" + att.MIME + ";base64," + base64.StdEncoding.EncodeToString(att.Data)}}, true
}

func buildTools(tools []ToolDef) []wireTool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]wireTool, 0, len(tools))
	for _, t := range tools {
		params := t.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, wireTool{Type: "function", Function: wireToolDef{
			Name: t.Name, Description: t.Description, Parameters: params}})
	}
	return out
}

// --- the turn ----------------------------------------------------------

// The retry loop shares the Vertex backend's attempts and backoff
// (maxStreamAttempts, retryBackoff in vertex.go): the two were the same
// values, ported from one source, and one constructor is what
// TestTheOnlyBackoffIsRetryBackoff pins.

// ChatStream sends the conversation and streams the answer. Text deltas
// go to onText as they arrive; tool calls are assembled from their
// deltas and returned whole. A transient failure (429, 5xx, a dropped
// connection) retries with backoff, but only while nothing has been
// consumed from the stream: a retry after emitted text would duplicate
// output, and after a captured call would duplicate the call.
func (o *OpenAI) ChatStream(ctx context.Context, system string, messages []Message, tools []ToolDef, onText func(string)) (*Response, error) {
	msgs, err := buildMessages(system, messages)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(wireRequest{
		Model:           o.model,
		Messages:        msgs,
		Tools:           buildTools(tools),
		Stream:          true,
		StreamOptions:   &wireStreamOptions{IncludeUsage: true},
		ReasoningEffort: o.thinkingNow().level,
	})
	if err != nil {
		return nil, fmt.Errorf("llm: marshal request: %w", err)
	}

	bo := retryBackoff()
	var lastErr error
	clock := startCall()
	for attempt := 0; attempt < maxStreamAttempts; attempt++ {
		if attempt > 0 {
			delay := bo.Duration(attempt - 1)
			// Deliberate waiting must not look like a hang: the observer
			// shows the retry and its cause.
			o.observe(StreamEvent{Kind: "retry", Attempt: attempt + 1, Max: maxStreamAttempts,
				Cause: openaiRetryCause(lastErr), DelayMS: int(delay.Milliseconds())})
			o.retried(ctx, attempt+1, lastErr, delay)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		clock.newAttempt()
		resp, consumed, streamErr := o.stream(ctx, body, onText, clock)
		if streamErr == nil {
			resp.Timing = clock.timing()
			meterOf(o.meter, Spend{Usage: resp.Usage(), Local: o.local})
			return resp, nil
		}
		if consumed || ctx.Err() != nil || !openaiTransient(streamErr) {
			return nil, fmt.Errorf("llm: %w", streamErr)
		}
		lastErr = streamErr
	}
	return nil, fmt.Errorf("llm: %d attempts exhausted: %w", maxStreamAttempts, o.unreachable(lastErr))
}

// unreachable says what to check when err is a connection that was never
// made: the server is not running, or the address is wrong. Any other
// error is returned as it is.
func (o *OpenAI) unreachable(err error) error {
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		return err
	}
	return fmt.Errorf("cannot connect to the server at %s — check that it is running, and that base_url in the model settings file is right: %w", o.origin, err)
}

// stream performs one attempt. consumed reports whether any
// content-bearing chunk reached the caller — the retry disarm.
func (o *OpenAI) stream(ctx context.Context, body []byte, onText func(string), clock *callClock) (resp *Response, consumed bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
	reqTrace, respTrace, err := o.traceFiles()
	if err != nil {
		return nil, false, err
	}
	if reqTrace != nil {
		_, werr := reqTrace.Write(body)
		if cerr := reqTrace.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			_ = respTrace.Close()
			return nil, false, fmt.Errorf("llm trace: %w", werr)
		}
		defer func() {
			if cerr := respTrace.Close(); err == nil && cerr != nil {
				err = fmt.Errorf("llm trace: %w", cerr)
			}
		}()
	}
	hr, err := o.http.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = hr.Body.Close() }()
	if hr.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(hr.Body, 64<<10))
		if respTrace != nil {
			_, _ = respTrace.Write(b)
		}
		return nil, false, &APIError{Status: hr.StatusCode, Body: string(b)}
	}

	acc := newAccumulator()
	var bodyReader io.Reader = hr.Body
	if respTrace != nil {
		bodyReader = io.TeeReader(hr.Body, respTrace)
	}
	sc := bufio.NewScanner(bodyReader)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20) // a whole write_file argument can ride one line
	read := 0
	for sc.Scan() {
		// Every byte of the stream counts against the cap, before the
		// line is folded: text, names, arguments and reasoning alike, and
		// the lines and chunks that carry none of them (lagent d8fda5c).
		// Counting only what is kept let a server streaming reasoning,
		// or chunks opening ever-new empty tool-call indexes, run on.
		if read += len(sc.Bytes()); read > responseCap {
			return nil, consumed, fmt.Errorf("the server's response passed %d MiB without ending — stopped reading it", responseCap>>20)
		}
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		// Every chunk is a heartbeat: a usage-only or empty chunk
		// proves liveness even though it displays nothing.
		o.observe(StreamEvent{Kind: "chunk"})
		clock.chunk()
		var ch streamChunk
		if err := json.Unmarshal([]byte(payload), &ch); err != nil {
			return nil, consumed, fmt.Errorf("stream chunk: %w", err)
		}
		if acc.fold(ch, onText, o.thoughtSink()) {
			consumed = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, consumed, fmt.Errorf("stream read: %w", err)
	}
	r, err := acc.response()
	if err != nil {
		return nil, consumed, err
	}
	return r, consumed, nil
}

func (o *OpenAI) thoughtSink() func(string) {
	if o.observer == nil || !o.includeThoughts {
		return nil
	}
	return func(s string) { o.observe(StreamEvent{Kind: "thought", Thought: s}) }
}

// accumulator folds stream chunks into one Response. Tool calls arrive
// as indexed deltas — the id and name on the first, the arguments
// possibly split over several — and are assembled by index.
type accumulator struct {
	text   strings.Builder
	calls  []*partialCall
	byIdx  map[int]*partialCall
	finish string
	usage  *wireUsage
}

// responseCap bounds the stream one response is read from. One line is
// already capped at 16 MiB; this caps the lines summed. A server that
// never stops would otherwise grow the response until the operator
// stopped it: its output is untrusted, and no answer a turn can use is
// this large (pre-release review). It counts the stream, not what is
// kept, so reasoning and chunks that add nothing are bounded too. A
// variable so a test can lower it.
var responseCap = 64 << 20

type partialCall struct {
	id   string
	name string
	args strings.Builder
}

func newAccumulator() *accumulator { return &accumulator{byIdx: map[int]*partialCall{}} }

// fold applies one chunk and reports whether it carried content (text
// or a tool-call delta) — metadata-only chunks must not disarm the
// transient-error retry.
func (a *accumulator) fold(ch streamChunk, onText, onThought func(string)) bool {
	content := false
	if ch.Usage != nil {
		a.usage = ch.Usage
	}
	for _, c := range ch.Choices {
		if c.FinishReason != "" {
			a.finish = c.FinishReason
		}
		if t := c.Delta.ReasoningContent + c.Delta.Reasoning; t != "" && onThought != nil {
			onThought(t)
		}
		if c.Delta.Content != "" {
			content = true
			a.text.WriteString(c.Delta.Content)
			if onText != nil {
				onText(c.Delta.Content)
			}
		}
		for _, d := range c.Delta.ToolCalls {
			content = true
			pc, ok := a.byIdx[d.Index]
			if !ok {
				pc = &partialCall{}
				a.byIdx[d.Index] = pc
				a.calls = append(a.calls, pc)
			}
			if d.ID != "" {
				pc.id = d.ID
			}
			if d.Function.Name != "" {
				pc.name += d.Function.Name
			}
			pc.args.WriteString(d.Function.Arguments)
		}
	}
	return content
}

func (a *accumulator) response() (*Response, error) {
	r := &Response{Content: a.text.String(), FinishReason: a.finish}
	for i, pc := range a.calls {
		if pc.name == "" {
			return nil, errors.New("stream: a tool call arrived without a function name")
		}
		tc := ToolCall{ID: pc.id, Name: pc.name}
		raw := strings.TrimSpace(pc.args.String())
		if raw == "" && a.finish == "length" && i == len(a.calls)-1 {
			// The output limit stopped the response after the call's
			// name and before its arguments: "{}" would run the tool on
			// its defaults, the failure ArgsError exists to prevent
			// (lagent fc8d528).
			tc.ArgsError = ArgsNotBegun
			r.ToolCalls = append(r.ToolCalls, tc)
			continue
		}
		if raw == "" {
			raw = "{}"
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			// The model's arguments were not a JSON object. Surface it
			// to the model through the executor rather than guessing.
			tc.ArgsError = fmt.Sprintf("arguments are not a JSON object: %v", err)
		} else if args == nil {
			// "null" decodes into a nil map without an error: the tool
			// would run on its defaults, which ArgsError exists to
			// prevent (pre-release review).
			tc.ArgsError = "arguments are null, not a JSON object"
		} else {
			tc.Args = args
		}
		r.ToolCalls = append(r.ToolCalls, tc)
	}
	if u := a.usage; u != nil {
		r.PromptTokens = u.PromptTokens
		r.OutputTokens = u.CompletionTokens
		r.TotalTokens = u.TotalTokens
		if u.PromptDetails != nil {
			r.CachedTokens = u.PromptDetails.CachedTokens
			// As it came: nothing here is corrected against the prompt
			// count, and nothing computes with it (design §21.4).
			r.CacheWriteTokens = u.PromptDetails.CacheWriteTokens
		}
		if u.CompletionDetails != nil {
			r.ThoughtTokens = u.CompletionDetails.ReasoningTokens
			// The server folds reasoning into completion_tokens; the
			// record keeps the buckets apart so they add up to Total.
			r.OutputTokens -= r.ThoughtTokens
			if r.OutputTokens < 0 {
				r.OutputTokens = 0
			}
		}
	}
	return r, nil
}

// openaiTransient reports whether a failed attempt may be retried: a
// rate-limit or server-side status, or a connection that never
// delivered a response.
func openaiTransient(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case 429, 500, 502, 503, 504:
			return true
		}
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) || errors.Is(err, io.ErrUnexpectedEOF)
}

// openaiRetryCause reduces an error to the short token the status line
// and the retry record show ("429", "503", "connection", or "error").
func openaiRetryCause(err error) string {
	if err == nil {
		return "error"
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return fmt.Sprint(apiErr.Status)
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "connection"
	}
	return "error"
}

// --- context window ----------------------------------------------------

// ContextWindow asks the provider for the loaded model's context length.
// LM Studio answers on its native /api/v0/models/<id> (loaded length
// first, the model's maximum as the fallback); mlx-serve on its
// OpenAI-compatible /v1/models, whose entries carry context_length;
// Ollama on /api/show (num_ctx from the parameters when the model sets
// one, else the architecture's context_length). A plain
// OpenAI-compatible server has no such endpoint: the window must be
// configured.
func (o *OpenAI) ContextWindow(ctx context.Context) (int, error) {
	switch o.provider {
	case ProviderLMStudio:
		return o.lmStudioWindow(ctx)
	case ProviderMLXServe:
		return o.mlxServeWindow(ctx)
	case ProviderOllama:
		return o.ollamaWindow(ctx)
	default:
		return 0, errors.New("llm: provider openai has no context-length endpoint; set context_window in the use's [model.*] table of the model settings file")
	}
}

func (o *OpenAI) getJSON(ctx context.Context, method, u string, body []byte, v any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
	hr, err := o.http.Do(req)
	if err != nil {
		return o.unreachable(err)
	}
	defer func() { _ = hr.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(hr.Body, 4<<20))
	if err != nil {
		return err
	}
	if hr.StatusCode != http.StatusOK {
		return &APIError{Status: hr.StatusCode, Body: string(b)}
	}
	return json.Unmarshal(b, v)
}

func (o *OpenAI) lmStudioWindow(ctx context.Context) (int, error) {
	var info struct {
		Loaded int `json:"loaded_context_length"`
		Max    int `json:"max_context_length"`
	}
	u := o.origin + "/api/v0/models/" + url.PathEscape(o.model)
	if err := o.getJSON(ctx, http.MethodGet, u, nil, &info); err != nil {
		return 0, fmt.Errorf("llm: LM Studio model info: %w", err)
	}
	switch {
	case info.Loaded > 0:
		return info.Loaded, nil
	case info.Max > 0:
		return info.Max, nil
	}
	return 0, fmt.Errorf("llm: LM Studio reports no context length for %s", o.model)
}

// ErrModelNotListed is the model-list lookup's answer for an id the
// server does not carry (mlx-serve), distinguishable from a server that
// could not be asked.
var ErrModelNotListed = errors.New("the server does not list this model")

// mlxServeWindow reads the model's entry in /v1/models. A name the
// list does not carry is an error, not a zero window: mlx-serve answers
// a chat request for any model name with whatever model it has loaded
// (measured, 26.10.1), so this lookup is the one place a mistyped
// model name surfaces.
func (o *OpenAI) mlxServeWindow(ctx context.Context) (int, error) {
	var list struct {
		Data []struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
		} `json:"data"`
	}
	if err := o.getJSON(ctx, http.MethodGet, o.baseURL+"/models", nil, &list); err != nil {
		return 0, fmt.Errorf("llm: mlx-serve model list: %w", err)
	}
	for _, m := range list.Data {
		if m.ID != o.model {
			continue
		}
		if m.ContextLength > 0 {
			return m.ContextLength, nil
		}
		return 0, fmt.Errorf("llm: mlx-serve reports no context length for %s; set context_window in the use's [model.*] table of the model settings file", o.model)
	}
	return 0, fmt.Errorf("llm: mlx-serve does not list model %q, and it answers an unknown name with whatever model it has loaded; use an id from its /v1/models: %w", o.model, ErrModelNotListed)
}

func (o *OpenAI) ollamaWindow(ctx context.Context) (int, error) {
	var info struct {
		Parameters string         `json:"parameters"`
		ModelInfo  map[string]any `json:"model_info"`
	}
	body, _ := json.Marshal(map[string]string{"model": o.model})
	if err := o.getJSON(ctx, http.MethodPost, o.origin+"/api/show", body, &info); err != nil {
		return 0, fmt.Errorf("llm: Ollama model info: %w", err)
	}
	// A model file's num_ctx is the length the server actually loads.
	for _, line := range strings.Split(info.Parameters, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "num_ctx" {
			var n int
			if _, err := fmt.Sscanf(f[1], "%d", &n); err == nil && n > 0 {
				return n, nil
			}
		}
	}
	for k, v := range info.ModelInfo {
		if strings.HasSuffix(k, ".context_length") {
			if n, ok := v.(float64); ok && n > 0 {
				return int(n), nil
			}
		}
	}
	return 0, fmt.Errorf("llm: Ollama reports no context length for %s", o.model)
}
