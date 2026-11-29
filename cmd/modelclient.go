package cmd

import (
	"context"
	"fmt"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/llm"
)

// modelClient is what a session needs of its model client: the chat call
// and the two digest calls the web tools make, the thinking dial, the
// slots derived from it, the observer and retry recorder, and the context
// window lookup (gem-agent ADR-0124 §2.2). The binary's is a *llm.Vertex; a test
// that runs the whole startup passes a scripted one.
type modelClient interface {
	llm.Backend
	webSearcher
	urlFetcher
	thinkingDial
	WithModel(name string) modelClient
	WithThinking(level, key string) modelClient
	SetObserver(fn func(llm.StreamEvent))
	SetRetryRecorder(fn func(llm.RetryEvent))
	ContextWindow(ctx context.Context) (int, error)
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
	default:
		return nil, fmt.Errorf("profile %q is kind=%s, which this build cannot reach yet (development plan, Phase 2 step 4)", use.Profile.Name, use.Profile.Kind)
	}
}

// slotClient is the client of a use with a slot of its own (design §2.2).
// On main's profile it is derived from main's client, as gem-agent derives
// its slots (WithModel resets the thinking dial, the thoughts and the
// observer; WithThinking then gives the slot its own level — gem-agent
// ADR-0082 §3). On another profile it is a client of its own, put through
// the same two calls so it carries the same resets and the slot's key.
func slotClient(ctx context.Context, main modelClient, mainUse, use backend.Use, key string) (modelClient, error) {
	if use.Profile.Name == mainUse.Profile.Name {
		return main.WithModel(use.Model).WithThinking(use.Thinking, key), nil
	}
	c, err := newModelClient(ctx, use, false)
	if err != nil {
		return nil, fmt.Errorf("[model.%s] on profile %q: %w", use.Purpose, use.Profile.Name, err)
	}
	return c.WithModel(use.Model).WithThinking(use.Thinking, key), nil
}
