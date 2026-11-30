package cmd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/llm"
)

// windowAsker is the one call checkRiskModel needs from a backend.
type windowAsker interface {
	ContextWindow(ctx context.Context) (int, error)
}

// checkRiskModel refuses a risk slot on an mlx-serve profile whose model
// mlx-serve does not list (lagent ADR-0032 §4, from lagent 8c9ad65
// cmd/risktier.go:23; design §3.3): mlx-serve answers any model name with
// the model it has loaded, so an unlisted judge would run on — and be
// recorded as — a model the operator did not name. Only a risk slot of
// its own is checked (lagent checked only an explicit risk_model); a
// server that cannot be asked is not a startup failure, since every
// judgment then fails, escalates and says so.
func checkRiskModel(ctx context.Context, b windowAsker, risk backend.Use) error {
	if !risk.Own || risk.Profile.Kind != backend.OpenAI || risk.Profile.Provider != llm.ProviderMLXServe {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := b.ContextWindow(cctx); errors.Is(err, llm.ErrModelNotListed) {
		return fmt.Errorf("[model.risk] on profile %q: %w", risk.Profile.Name, err)
	}
	return nil
}
