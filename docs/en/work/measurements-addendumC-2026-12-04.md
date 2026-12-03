# Measurements for addendum C (2026-12-04)

> The record of the measurements for RFP addendum C. The first measurement was made for the withdrawn grouping design (the first version of design §18, §18.12). How accurately the model picks a server given as an argument also bears on the rewritten addendum C's `mcp_call` (which takes the server name as an argument), so the record is kept.

## 1. Picking when the server is chosen by an argument (2026-12-04)

`tools/work/mcpgroup-pick` built two forms of declarations for the same Slack proxy connected for three workspaces, and had the real model (gemini-4-neon) pick just its first call for the same request. It ran with the user's consent.

- Form A (today's form): declarations per server, 24 tools × 3 = 72 declarations.
- Form B (grouping): 24 declarations, with an argument choosing the server (an enum of three values).
- The declarations were built from the local Slack proxy's `tools/list`. The workspace names are made up (`slack-acme-dev`, `slack-acme-recruit`, `slack-partner-ops`).
- 24 requests (8 per workspace, Japanese and English mixed). Each request once in each form, 48 calls in all.

| Form | Calls | Server right | Tool right | No call | Failed | Input (total) | Of which cached | Output | Thoughts |
|---|---|---|---|---|---|---|---|---|---|
| A | 24 | 24 | 21 | 0 | 0 | 1,379,183 | 196,608 | 1,898 | 11,704 |
| B | 24 | 23 | 22 | 0 | 1 | 493,693 | 114,688 | 1,925 | 9,668 |

What it showed:

- **Picking the server**: neither form picked a wrong server. B's one miss is a failure in which the request to Vertex timed out at 300 seconds, not a wrong pick (form B, `dev-1`). Choosing the server by an argument picks as accurately as choosing among named declarations. This supports `mcp_call` taking the server name as an argument.
- **Tool differences**: the tool differed from the expected one 4 times, each a look-around before the intended tool.
  - A's `dev-1`: searched for the channel by name before reading it.
  - A's `dev-5` and `rec-5`: listed the channels joined before posting.
  - B's `rec-8`: listed the channels joined before searching.
  - These are differences in the first move rather than mistakes, and they appear about equally in both forms.
- **Input size**: the input per call was about 57k tokens for A and about 21k for B (23 calls, the failure excluded). The difference, about 36k tokens, is the duplicated declarations.
- **Cost**: at $3 input, $0.15 cached and $15 output (thoughts included) per million tokens, A was about $3.78 and B about $1.33, about $5.1 in all. Usage was logged to the session record, so gem-usage-lens sees it.

This measurement looks only at which server and tool the first call picks. Whether the model builds `mcp_call`'s arguments correctly by reading a form placed in the conversation (addendum C's C-Q8) is not measured yet. The new form is added to the tool and measured after the cost estimate is shown.
