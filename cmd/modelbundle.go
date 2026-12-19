package cmd

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/mediastore"
	"github.com/nlink-jp/nagent/internal/tools"
)

// models is what the session builds from its assignment (design §30.6):
// the clients and model names of the four uses, the media upload, and the
// web clients. Startup and /model build it the same way
// (buildModelBundle), and the session points at the one in use
// (sess.models), so nothing holds a copy from the start.
type models struct {
	main           modelClient
	riskBackend    llm.Backend
	riskModel      string
	summaryModel   string
	summaryBackend modelClient
	// librarianModel and librarianBackend are find_tools' slot: its own
	// when named, otherwise the backend the model tier resolves to.
	librarianModel   string
	librarianBackend llm.Backend
	searcher         webSearcher
	fetcher          urlFetcher
	// webNotes say which web tool was left out and what stands in.
	webNotes    []string
	mediaUpload func(callCtx context.Context, f *os.File, name, mime string) (string, error)
	// sideLog and tally are the session's, not the model's: a bundle
	// built for /model carries the same ones.
	sideLog liveLog
	tally   *usageTally
}

// modelToolNames are the tools that hold a model's client from their
// registration (design §30.6): /model registers them again.
var modelToolNames = []string{"summarize_file", "web_search", "web_fetch", FindToolsName, "agentic_file_search"}

// buildModelBundle builds every client the assignment uses. Nothing is
// registered and nothing of the session changes: a failure leaves the
// session as it was (design §30.5, step 4).
//
// ctx bounds the checks that ask a server (the risk model's listing): the
// turn's at /model, so Ctrl+C reaches them; the clients themselves live on
// the session's.
func buildModelBundle(ctx context.Context, sess *liveSession, uses backend.Assignment, sideLog liveLog, tally *usageTally) (*models, error) {
	main, err := newMeteredClient(sess.ctx, uses.Main, sess.cfg.TUI.ShowThoughts)
	if err != nil {
		return nil, err
	}
	// Retries reach the transcript in use, whichever /clear made it
	// (gem-agent ADR-0071 §2), from the main loop and from every slot below.
	recordRetries(main, sideLog)
	// A slot on another profile is a client of its own: its retries are
	// recorded the same way.
	recordSlot := func(c modelClient) { recordRetries(c, sideLog) }

	b := &models{main: main, sideLog: sideLog, tally: tally}
	// Media uploads (gem-agent ADR-0027): with main's profile's bucket set, audio/video
	// attachments route through the operator's bucket as gs:// URIs.
	if uses.Main.Profile.Bucket != "" {
		b.mediaUpload = mediaUploader(sess, uses.Main.Profile)
	}

	// --- summarize_file: the summary model rides main's client until
	// [model.summary] names a slot (gem-agent ADR-0014; design §2.2) ---
	b.summaryModel, b.summaryBackend = uses.Summary.Model, main
	if uses.Summary.Own {
		if b.summaryBackend, err = slotClient(sess.ctx, main, uses.Main, uses.Summary, "[model.summary].thinking", recordSlot); err != nil {
			return nil, err
		}
	}
	// --- the model tier: risk evaluation, progress review, and the
	// read-only watcher run on their own slot once [model.risk] names one
	// (gem-agent ADR-0082). A nil backend means "ride the main backend",
	// which is what the agent does with it.
	b.riskModel = uses.Risk.Model
	if uses.Risk.Own {
		rb, err := slotClient(sess.ctx, main, uses.Main, uses.Risk, "[model.risk].thinking", recordSlot)
		if err != nil {
			return nil, err
		}
		if err := checkRiskModel(ctx, rb, uses.Risk); err != nil {
			return nil, err
		}
		b.riskBackend = rb
	}
	// Web access (gem-agent ADR-0017): grounded search on the main model,
	// digested fetch on the lightweight one, each only when its use runs on
	// a kind=vertex profile (design §3.3).
	b.searcher, b.fetcher, b.webNotes, err = webClients(uses, main, b.summaryBackend, sess.msgs, func(server string) bool {
		_, ok := sess.mcpInv.Offered[server]
		return ok
	})
	if err != nil {
		return nil, err
	}
	// --- on-request MCP's librarian (gem-agent ADR-0083 §2) ---
	b.librarianModel, b.librarianBackend = b.riskModel, b.riskBackend
	if b.librarianBackend == nil {
		b.librarianBackend = main
	}
	if uses.Librarian.Own {
		b.librarianModel = uses.Librarian.Model
		if b.librarianBackend, err = slotClient(sess.ctx, main, uses.Main, uses.Librarian, "[model.librarian].thinking", recordSlot); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// mediaUploader is the upload to p's bucket. The client is created lazily
// on first use — most sessions attach no media — and only success is
// cached: sync.Once pinned the FIRST construction error (a transient
// DNS/ADC hiccup) for the whole session (review round 2). The client
// rides the session context; each upload rides the TURN context so Ctrl+C
// reaches it.
func mediaUploader(sess *liveSession, p backend.Profile) func(callCtx context.Context, f *os.File, name, mime string) (string, error) {
	var (
		upMu sync.Mutex
		up   *mediastore.Uploader
	)
	return func(callCtx context.Context, f *os.File, name, mime string) (string, error) {
		upMu.Lock()
		if up == nil {
			u, err := mediastore.New(sess.ctx, p.Project, p.Bucket)
			if err != nil {
				upMu.Unlock()
				return "", err
			}
			up = u
		}
		u := up
		upMu.Unlock()
		uri, err := u.UploadFile(callCtx, f, filepath.Ext(name), mime)
		if err == nil {
			var size int64
			if fi, statErr := f.Stat(); statErr == nil {
				size = fi.Size()
			}
			sess.sink.MediaUpload(size, uri)
		}
		return uri, err
	}
}

// registerModelTools registers summarize_file and the web tools on b
// (design §30.6). The caller has removed the earlier ones, at /model.
func registerModelTools(reg *tools.Registry, b *models, main backend.Use) error {
	if err := registerSummarizeTool(reg, b.summaryBackend, b.summaryModel, b.sideLog, b.tally); err != nil {
		return err
	}
	return registerWebTools(reg, b.searcher, b.fetcher, main.Model, b.summaryModel, b.sideLog, b.tally)
}

// registerFindTools registers find_tools on b's librarian, under
// on-request only (gem-agent ADR-0083).
func registerFindTools(reg *tools.Registry, sess *liveSession, b *models, librarianLang string) error {
	if !sess.cfg.MCP.OnRequest() {
		return nil
	}
	return registerFindToolsTool(reg, sess.adv, b.librarianBackend, b.librarianModel, b.sideLog, b.tally, librarianLang)
}

// registerSessionAgenticSearch registers agentic_file_search on b
// (gem-agent ADR-0037): the child explores in its own context; only its
// report enters this conversation. Its tool calls render as "↳ tool" so
// the operator watches the delegation happen instead of a silent pause.
// After summarize_file: the child's tool subset includes it.
func registerSessionAgenticSearch(reg *tools.Registry, sess *liveSession, b *models, main backend.Use) error {
	return registerAgenticSearch(reg, agenticSearchOptions{
		backend:     b.main,
		imagesOnly:  main.Profile.Kind == backend.OpenAI,
		emptyReasks: openaiEmptyReasks(main.Profile.Kind),
		modelName:   main.Model,
		mainUse:     main,
		riskBackend: b.riskBackend,
		riskModel:   b.riskModel,
		log:         b.sideLog,
		tally:       b.tally,
		sink:        sess.sink,
		onToolCall:  func(tc llm.ToolCall) { sess.surf.childToolCall(tc.Name, agent.CallDetail(tc)) },
		onToolDone:  func(tc llm.ToolCall) { sess.surf.childToolDone(tc.Name) },
	})
}

// agentModelSpec is what the agent holds of b and the assignment it was
// built from (design §30.6).
// registerBundleTools registers every tool that holds one of b's clients
// on reg, in startup's order: summarize_file before agentic_file_search,
// whose child includes it.
func registerBundleTools(reg *tools.Registry, sess *liveSession, b *models, main backend.Use) error {
	if err := registerModelTools(reg, b, main); err != nil {
		return err
	}
	if err := registerFindTools(reg, sess, b, sess.librarianLang); err != nil {
		return err
	}
	return registerSessionAgenticSearch(reg, sess, b, main)
}

func agentModelSpec(uses backend.Assignment, b *models, window int) agent.ModelSpec {
	openai := uses.Main.Profile.Kind == backend.OpenAI
	return agent.ModelSpec{
		Backend: b.main, Model: uses.Main.Model,
		RiskBackend: b.riskBackend, RiskModel: b.riskModel, RiskInOrder: riskInOrder(uses),
		ImagesOnly: openai, PredictCompaction: openai, EmptyReasks: openaiEmptyReasks(uses.Main.Profile.Kind),
		MediaUpload:   b.mediaUpload,
		ContextWindow: window,
		WindowLookup:  openai && window <= 0,
	}
}
