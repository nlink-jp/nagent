package cmd

import "github.com/nlink-jp/nagent/internal/backend"

// riskInOrder reports whether the review's two judgments run one after
// the other rather than together (nagent ADR-0005): on a kind=openai
// backend, where a local server answered the two no sooner at once —
// 6% sooner for both, the first's answer later (design §25.7, measured
// 2026-12-10). Decided by the kind of the backend the review's use
// resolved to, which is main's when the review rides main: a use that
// rides another carries that use's profile.
func riskInOrder(uses backend.Assignment) bool {
	return uses.Risk.Profile.Kind == backend.OpenAI
}
