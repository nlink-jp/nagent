package cmd

import (
	"context"
	"fmt"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/llm"
)

// modelClient is what a session needs of its model client: the chat call,
// the thinking dial, the slots derived from it, the observer and retry
// recorder, and the context window lookup (gem-agent ADR-0124 §2.2). The
// binary's is a *llm.Vertex or a *llm.OpenAI, by the profile's kind; a
// test that runs the whole startup passes a scripted one. The two digest
// calls the web tools make are not part of it: only a kind=vertex client
// has them (design §3.3), and the startup asks for them by kind.
type modelClient interface {
	llm.Backend
	thinkingDial
	WithModel(name string) modelClient
	WithThinking(level, key string) modelClient
	SetObserver(fn func(llm.StreamEvent))
	SetRetryRecorder(fn func(llm.RetryEvent))
	SetMeter(fn func(llm.Spend))
	ContextWindow(ctx context.Context) (int, error)
}

// childMeter, set in a worker's child before its session starts, is
// handed the spend of every model call the session makes (design §16.2):
// meterClient puts it on each client built at the seam, and a slot
// derived from one shares it. nil in every other session.
var childMeter func(llm.Spend)

// meterClient puts the child's meter on a client newModelClient built.
func meterClient(c interface{ SetMeter(func(llm.Spend)) }) {
	if childMeter != nil {
		c.SetMeter(childMeter)
	}
}

// newMeteredClient is newModelClient with the child's meter on what it
// built: every client a session builds comes through here, so no model
// call goes around the meter (design §16.2, J3).
func newMeteredClient(ctx context.Context, use backend.Use, showThoughts bool) (modelClient, error) {
	c, err := newModelClient(ctx, use, showThoughts)
	if err != nil {
		return nil, err
	}
	meterClient(c)
	return c, nil
}

// vertexClient adapts *llm.Vertex to modelClient. It EMBEDS the client so
// ChatStream is promoted, not forwarded: a forwarding call would be a
// `.ChatStream(` in cmd/ that names no source, which the architecture
// test of gem-agent ADR-0116 §1 refuses — rightly, since a forward has no source of
// its own to name. Only the two methods that derive a slot are wrapped,
// so the slot is a modelClient too.
type vertexClient struct{ *llm.Vertex }

func (v vertexClient) WithModel(name string) modelClient {
	return vertexClient{v.Vertex.WithModel(name)}
}

func (v vertexClient) WithThinking(level, key string) modelClient {
	return vertexClient{v.Vertex.WithThinking(level, key)}
}

// openaiClient adapts *llm.OpenAI to modelClient the same way: embedded,
// with only the two slot-deriving methods wrapped.
type openaiClient struct{ *llm.OpenAI }

func (o openaiClient) WithModel(name string) modelClient {
	return openaiClient{o.OpenAI.WithModel(name)}
}

func (o openaiClient) WithThinking(level, key string) modelClient {
	return openaiClient{o.OpenAI.WithThinking(level, key)}
}

// newModelClient builds the client one use runs on, from its resolved
// profile (internal/backend). It is the one seam the startup has for a
// test (gem-agent ADR-0124 §2.2): the characterization tests replace it
// with a scripted model and nothing else.
var newModelClient = func(ctx context.Context, use backend.Use, showThoughts bool) (modelClient, error) {
	switch use.Profile.Kind {
	case backend.Vertex:
		p := use.Profile
		v, err := llm.NewVertex(ctx, p.Project, p.Location, use.Model, p.Safety, use.Thinking, showThoughts)
		if err != nil {
			return nil, err
		}
		return vertexClient{v}, nil
	case backend.OpenAI:
		p := use.Profile
		o, err := llm.NewOpenAI(p.BaseURL, use.Model, p.APIKey, p.Provider, p.Trace, use.Thinking, showThoughts)
		if err != nil {
			return nil, err
		}
		return openaiClient{o}, nil
	default:
		return nil, fmt.Errorf("profile %q has kind %q, which no client reaches", use.Profile.Name, use.Profile.Kind)
	}
}

// openaiEmptyReasks is how many times an empty response is asked again
// on a profile of kind k: lagent's measured two on kind=openai
// (lagent ADR-0007; design B-agent-19), gem-agent's none on kind=vertex.
func openaiEmptyReasks(k backend.Kind) int {
	if k == backend.OpenAI {
		return 2
	}
	return 0
}

// slotClient is the client of a use with a slot of its own (design §2.2).
// On main's profile it is derived from main's client, as gem-agent derives
// its slots (WithModel resets the thinking dial, the thoughts and the
// observer; WithThinking then gives the slot its own level —
// gem-agent ADR-0082 §3). On another profile it is a client of its own, put through
// the same two calls so it carries the same resets and the slot's key.
//
// A client of its own has its own retry record, so onNew gets it to
// record there too: a derived client shares main's, and a slot on another
// profile otherwise retried unrecorded (pre-release review).
func slotClient(ctx context.Context, main modelClient, mainUse, use backend.Use, key string, onNew func(modelClient)) (modelClient, error) {
	if use.Profile.Name == mainUse.Profile.Name {
		return main.WithModel(use.Model).WithThinking(use.Thinking, key), nil
	}
	c, err := newMeteredClient(ctx, use, false)
	if err != nil {
		return nil, fmt.Errorf("[model.%s] on profile %q: %w", use.Purpose, use.Profile.Name, err)
	}
	if onNew != nil {
		onNew(c)
	}
	return c.WithModel(use.Model).WithThinking(use.Thinking, key), nil
}
