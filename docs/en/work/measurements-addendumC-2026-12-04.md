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

This measurement looks only at which server and tool the first call picks. Whether the model builds `mcp_call`'s arguments correctly by reading a form placed in the conversation (addendum C's C-Q8) is not measured here. §2 measures it.

## 2. Forms shown as text and called through `mcp_call` (2026-12-04)

The pre-implementation measurement of design §18.12. Design §18's forms were added to `tools/work/mcpgroup-pick` and compared with today's form on the same declarations and the same 24 requests as §1. The texts are the ones the implementation is to use. The cost estimate (about $12–13, at most 150 model calls) was shown, and the run was made after the user consented.

- Form A (today's form): the same 72 declarations as §1. The first call is looked at.
- Form C1 (shown from the start): three declarations, `find_tools`, `mcp_load` and `mcp_call`. Every tool's form for the three servers (72) is placed in the system prompt, inside a delimiter marked as untrusted data.
- Form C2 (shown on request): the same three declarations as C1. The system prompt holds only the server list. `mcp_load` is answered with §18.6's texts, and up to 4 round trips are allowed until a `mcp_call` comes. `find_tools` is not run in this measurement; it is answered with a pointer to `mcp_load` (it was never called).
- Each request is judged in pairs of A and a C form, on the server and on the arguments (whether they fit the picked tool's input form: the required arguments, arguments outside the form, types, enums). C fails if the pairs in which only C is wrong exceed those in which only A is wrong by 2 or more. Calls whose `arguments` is not an object must be 0.

### 2.1 The first checks

Before the main run, three calls checked (about 59k input tokens, about $0.19):

- Vertex accepted `mcp_call`'s declaration (with `arguments` declared as an object with no properties). The first call was `mcp_load`.
- A real call made under today's form (`mcp__slack-acme-dev__slack_search_channels`, with its thought signature) was put in the history and resent under the new declarations only. Vertex accepted it and answered with one call. An old conversation holding a call to a name no longer declared can be continued as it is.

### 2.2 The main run

| Form | Requests | Server right | Tool right | Arguments right | Not an object | Round trips | `mcp_load` | Refusals | Input (total) | Of which cached | Output | Thoughts |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| A | 24 | 24 | 21 | 24 | 0 | 24 | 0 | 0 | 1,379,183 | 461,142 | 1,829 | 19,168 |
| C1 | 24 | 24 | 21 | 24 | 0 | 24 | 0 | 0 | 1,232,711 | 270,492 | 2,113 | 11,346 |
| C2 | 24 | 24 | 22 | 24 | 0 | 72 | 48 | 0 | 139,461 | 0 | 3,868 | 14,220 |

| Pair | Server (only A wrong / only C wrong) | Arguments (only A wrong / only C wrong) |
|---|---|---|
| A / C1 | 0 / 0 | 0 / 0 |
| A / C2 | 0 / 0 | 0 / 0 |

What it showed:

- **Verdict**: C1 and C2 both pass. Every form got the server and the arguments right in all 24 requests, and the pairs differ by 0. No call had `arguments` that was not an object. Reading a form as text, the model builds arguments as correctly as from typed declarations.
- **C2's steps**: in all 24 requests the model took three round trips: get the list, get the forms of the tools it uses, call (48 `mcp_load` calls, 0 refusals, 0 requests that ran out of round trips). It never called without loading and got refused.
- **Tool differences**: as in §1, these were look-arounds before the intended tool. `dev-1` (searching for the channel by name before reading it) and `dev-5` (listing the channels joined before posting) appear in all three forms, and `rec-5` (the same) in A and C1. They are not differences between forms. The difference in how many IDs and timestamps written in the requests the calls carried (11 of 13 for A and C1, 12 for C2) is from these look-arounds too.
- **Input size**: the input per request was about 57k tokens for A, about 51k for C1 and about 5,800 for C2 (about 1,900 per round trip). C1 placed every tool's form for every server from the start, so it is little smaller than A. The real C1 shows from the start only the tools the configuration names, so it is smaller than this.
- **Time**: the median time per request was 17 seconds for A and C1, and 55 seconds for C2 (three round trips). In all, A took 12 minutes, C1 8 and C2 22.
- **Cost**: at the same prices as §1, A was about $3.14, C1 about $3.13 and C2 about $0.69, about $7.2 in all with the first checks (120 calls). This is under the estimate (about $12–13). Usage was logged to the session record, so gem-usage-lens sees it.

What this measurement does not look at: it runs only up to the first intended call of each request. It does not look at what follows a tool's result, at forms loaded again and again in a long conversation, or at a server whose forms change mid-conversation.

## 3. On the real machine, before release (design §18.16, 2026-12-04)

The checks of design §18.16 that the development machine can make. Its configuration is under `advertise = "on-request"` with 18 servers in `preload` and 30 configured. The released v0.7.2 and the build of §18 (`0bf648e`) were run with the same configuration and the same requests, one-shot (`-p`), with Neon as main. The cost estimate (about $2, at most $3) was shown, and the run was made after the user consented.

| Run | Version | Main call | Input | Of which cached |
|---|---|---|---|---|
| `hi` | v0.7.2 | 1 | 37,038 | 0 |
| `hi` | §18 | 1 | 26,876 | 0 |
| two loads | v0.7.2 | 1 (calls `mcp_load`) | 37,099 | 0 |
| | | 2 (after the first load) | 38,918 | 0 |
| | | 3 (after the second load) | 41,780 | 0 |
| two loads | §18 | 1 (calls `mcp_load`) | 26,937 | 0 |
| | | 2 (after the first load) | 27,308 | 24,888 |
| | | 3 (after the second load) | 27,626 | 25,259 |

The two-load request: call `mcp_load` for one server not in `preload`, then for another, then answer one word. Both versions did exactly that.

What it showed:

- **First call**: with the same `preload`, the first call's input is about 27% smaller (37,038 → 26,876). The forms written as text are smaller than the same tools as declarations. How much smaller the field's first call becomes also depends on how far its `preload` is shrunk, now that a load no longer breaks the cache (RFP addendum C.3), which is the operator's call.
- **Cache after a load**: under v0.7.2 each load changed the declarations, and the next call hit nothing (cached 0 twice). Under §18 the calls after each load hit about 91% of their input (24,888 of 27,308; 25,259 of 27,626). The declarations stayed the same, so the prefix up to the load was reused.
- **Cost**: at the prices of §1, about $0.65 (8 main calls). Usage was logged to the session record.

What this does not look at: one run each, so the implicit cache's chance is not measured. The field's first-call p10 before and after, and the per-workspace Slack rule through `mcp_call` (§18.16), need the build on the field machine, and are checked after release. The session records this run wrote on the development machine were removed after the numbers were taken.

### 3.1 The line to collect in the field

Run it on the field machine some time after it moves to v0.8.0. It is the first measurement's line, changed to split sessions by the version in their session record: before (older than v0.8.0) and after (v0.8.0 or later). A session with no version goes to `other`. It prints a few lines and no project paths.

```bash
find ~/.local/state/nagent/sessions/projects -name '*.jsonl' -mtime -31 -exec awk 'function out(){for(i=1;i<=r;i++)print substr(R[i],1,2) (g==""?"other":g) substr(R[i],2)} FNR==1{out(); g="";f=0;l=0;r=0} /"kind":"session"/ && g=="" {g="other"; if(match($0,/"version":"v[0-9]+\.[0-9]+/)){split(substr($0,RSTART+12,RLENGTH-12),v,"."); g=(v[1]>0||v[2]>=8)?"after":"before"}} /"kind":"message"/ && /"name":"mcp_load","args"/ {l=1} /"kind":"usage"/ && /"source":"main"/ {match($0,/"prompt":[0-9]+/); p=substr($0,RSTART+9,RLENGTH-9)+0; match($0,/"cached":[0-9]+/); c=substr($0,RSTART+9,RLENGTH-9)+0; if(!f){f=1; R[++r]="F " p} R[++r]="C " p " " c; if(l){l=0; R[++r]="L " p " " c}} END{out()}' {} + 2>/dev/null | sort -k1,1 -k2,2 -k3,3n | awk '$1=="F"{n[$2]++; v[$2,n[$2]]=$3} $1=="C"{cc[$2]++; cp[$2]+=$3; ch[$2]+=$4} $1=="L"{ln[$2]++; lp[$2]+=$3; lh[$2]+=$4} END{for(g in n){k=n[g]; printf "%s first_prompt n=%d p10=%d p50=%d p90=%d\n",g,k,v[g,int(k*.1)+1],v[g,int(k*.5)+1],v[g,int(k*.9)+1]} for(g in cc)printf "%s main_calls=%d prompt=%d cached=%.0f%%\n",g,cc[g],cp[g],100*ch[g]/cp[g]; for(g in ln)printf "%s after_mcp_load calls=%d cached=%.0f%%\n",g,ln[g],100*lh[g]/lp[g]}' | sort
```

- Compare `first_prompt`'s p10 before and after (the first check of §18.16).
- `after_mcp_load` is how much of the input of the main call after an `mcp_load` call hit the cache (the second check of §18.16, in the field).
- Tried on the development machine's records. On a copy of §3's four runs with the new build's version read as v0.8.0, `after_mcp_load` was 0% before and 91% after.

### 3.2 Field: just before v0.8.0 went in (2026-12-04)

§3.1's line was run on the field machine just before v0.8.0 was installed (the last 31 days, all `before`).

| Item | Value |
|---|---|
| A session's first-call input | n=35, p10 128,791, p50 129,581, p90 130,082 |
| Main calls | 2,102, input 937,919,966, 88% cached |
| The call after `mcp_load` | 40, 0% cached |

- As in the first measurement (p10 about 124k), every session started at about 129k tokens.
- None of the 40 calls after `mcp_load` hit the cache. As with v0.7.2 on the development machine, each load re-read the whole conversation.
- The after values are taken with the same line once sessions under v0.8.0 have built up.

### 3.3 Whether a per-server rule meets only that server through `mcp_call` (development machine, 2026-12-04)

The third check of design §18.16 (an `always` set on one workspace only applies to that workspace only) does not need the field's Slack: two servers with a tool of the same name show the same thing. It was checked with v0.8.0 on the development machine (the release installed with Homebrew). The operator's configuration was not changed.

- Target: `get_usage`, which both `whois-lookup` and `asn-lookup` have (runs locally, sends nothing out).
- Rule: `"mcp__whois-lookup__get_usage" = "always"` in a scratch folder's `.nagent.toml` only. A project's `always` applies without trust.
- Request: in one `-p` run, call whois's `get_usage` and then asn's through `mcp_call`.

| Run | whois (rule) | asn (no rule) |
|---|---|---|
| `--writable -p` | `gate_decision`: `must_prompt:true`, `denied`, `unattended` | `gate_decision`: `must_prompt:false`, `denied`, `unattended` |
| `--auto -p` (the read-only ceiling is on) | no `auto_decision`; `gate_decision`: `must_prompt:true` | `auto_decision` (evaluation failed on a 429 and escalated); `gate_decision`: `must_prompt:true` |

What it showed:

- Both calls made through `mcp_call` were recorded under the real name (`routed_to`), and the rule met whois only. In the `--writable` run only whois became "always ask" (`must_prompt:true`); asn met the ordinary approval (`must_prompt:false`). In the `--auto` run only whois skipped the auto-approval evaluation (an `always` tool is not evaluated).
- Neither ran. A one-shot run has no one to ask, so it refuses every call that needs approval; an MCP tool needs approval unless it is declared read-only. `-p` is read-only by default, and that ceiling sends every MCP call to the operator, so `--writable` was needed to see the rule's difference.
- This is the same mechanism, not the field's Slack itself. The rule is looked up by the real name, whatever the server is.
- The first run's (`--auto`) risk evaluation and the second run's main call failed on Vertex's 429 (quota exhausted). The third run (`--writable`), 90 seconds later, went through.
- Cost: about $0.23 at §1's prices (7 calls recorded). The session records were removed after the numbers were taken.

### 3.4 Field: after v0.8.0 went in and was used a little (2026-12-04)

§3.1's line was run on the field machine after v0.8.0 was installed and used a little (the last 31 days; the `before` values are §3.2's).

| Item | Before v0.8.0 (§3.2) | After v0.8.0 |
|---|---|---|
| A session's first-call input | n=35, p10 128,791, p50 129,581, p90 130,082 | n=6, p10 98,362, p50 106,435, p90 106,492 |
| Main calls | 2,102, input 937,919,966, 88% cached | 128, input 44,316,783, 89% cached |
| The call after `mcp_load` | 40, 0% cached | 6, 81% cached |

What it shows:

- **The first call**: the median went from 129,581 to 106,435, about 23k tokens (18%) smaller. There are only 6 sessions after, so the line's p10 is the smallest value, its p50 the fourth and its p90 the largest. Five of the six started at about 106k and one at 98,362; why that one is smaller, these numbers do not say. The drop is smaller in share than on the development machine (27% with the same `preload`, §3), and these numbers cannot say why either.
- **The cache after a load**: from 0% (40 calls) to 81% (6 calls). A load no longer changes the declarations, so the prefix up to it is reused. It is lower than on the development machine (about 91%), but the line gives a share of the summed input, not a count of calls, so whether one of the six missed or all were a little lower is not known.
- **The cache over all main calls**: 88% to 89%, nearly unchanged. Even before, the calls after a load were only 2% of the main calls (40 of 2,102) and barely move the overall share. The gain shows as the smaller first call and as no longer re-reading the whole conversation after a load. The average input per call depends on how long sessions run and is not compared.
- The after numbers are still few (6 sessions, 128 calls). Taking them again with the same line after more use would show their spread.

### 3.5 Field: taken again after more use (2026-12-04)

After §3.4, the same line was run on the field machine again after more use (the last 31 days, §3.4's 6 sessions included; the line counts v0.8.0 and later together as `after`, so any v0.9.0 session is in it too, and v0.9.0 does not change what the prompt holds).

| Item | Before v0.8.0 (§3.2) | After v0.8.0 (§3.4) | After v0.8.0 (taken again) |
|---|---|---|---|
| A session's first-call input | n=35, p10 128,791, p50 129,581, p90 130,082 | n=6, p10 98,362, p50 106,435, p90 106,492 | n=11, p10 106,410, p50 106,447, p90 106,492 |
| Main calls | 2,102, input 937,919,966, 88% cached | 128, input 44,316,783, 89% cached | 290, input 104,895,198, 92% cached |
| The call after `mcp_load` | 40, 0% cached | 6, 81% cached | 9, 83% cached |

What it shows:

- **The first call**: the 11 sessions' p10, p50 and p90 are 106,410, 106,447 and 106,492, nearly one value. Against before (p10 128,791), the p10 is about 22k tokens (17%) smaller. The first check of §18.16 (the field's p10) is met. The line's p10 is the second smallest of 11, so §3.4's 98,362, if still within the 31 days, does not show as the p10. What the smallest value is, and why, these numbers do not say.
- **The cache after a load**: 83% over 9 calls. They include §3.4's 6 (81%), so the share of the 3 new calls alone cannot be taken from these numbers. Nothing points back to the 0% of before (40 calls).
- **The cache over all main calls**: 92% (88% before). The 162 new calls' input is 60,578,415; worked back from the rounded shares, their cached share lies between 93% and 95%. The overall share moves with how long sessions run and how they are used, so it is not claimed as v0.8.0's effect; as §3.4 says, the effect shows in the first call and after a load.
- The field check is complete with this; it does not need to be taken again.
