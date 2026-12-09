//go:build live

package agent

import (
	"context"

	"github.com/nlink-jp/nagent/internal/llm"
)

// evaluateRisk asks the model tier one judgment, built and asked in one
// step, for the live measurements. The ladder no longer calls it: it
// builds both requests first and asks them together (nagent ADR-0005).
func (a *Agent) evaluateRisk(ctx context.Context, tc llm.ToolCall, withContext bool) (riskVerdict, error) {
	system, user, err := a.riskRequest(tc, withContext)
	if err != nil {
		return riskVerdict{}, err
	}
	return a.askRisk(ctx, system, user)
}
