package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/session"
)

// readTranscript reads the records the tally needs from one session
// file: the header's version, the usage records and the compositions.
// A line that is not one of those is skipped, as is a line that does
// not decode: the tally counts what it can read.
func readTranscript(path string) (transcript, error) {
	f, err := os.Open(path)
	if err != nil {
		return transcript{}, err
	}
	defer func() { _ = f.Close() }()
	var t transcript
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		var rec struct {
			Kind string          `json:"kind"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		switch rec.Kind {
		case session.KindHeader:
			var h session.Header
			if json.Unmarshal(rec.Data, &h) == nil {
				t.version = h.Version
			}
		case session.KindUsage:
			var u session.UsageRecord
			if json.Unmarshal(rec.Data, &u) == nil {
				t.usage = append(t.usage, u)
			}
		case session.KindPromptComposition:
			var c session.PromptComposition
			if json.Unmarshal(rec.Data, &c) == nil {
				t.compositions = append(t.compositions, c)
			}
		}
	}
	return t, sc.Err()
}

// percentile is the nearest-rank percentile of xs (q in 0..100); xs is
// sorted in place. 0 for none.
func percentile(xs []int, q int) int {
	if len(xs) == 0 {
		return 0
	}
	sort.Ints(xs)
	i := (q*len(xs)+99)/100 - 1
	if i < 0 {
		i = 0
	}
	return xs[i]
}

// writeTally writes, for A and B, the numbers of the records design §19
// added: the composition's bytes per part (median), the prefix and
// history words, and each source's call and first-chunk times (p50,
// p90). Numbers and fixed words only. A binary whose transcripts hold
// none of a kind says "no record": an older version does not write them.
func writeTally(w io.Writer, results []runResult) {
	for _, label := range []string{"A", "B"} {
		var ts []transcript
		runs, failed := 0, 0
		for _, r := range results {
			if r.spec.label != label {
				continue
			}
			runs++
			if r.err != nil {
				failed++
			}
			ts = append(ts, r.ts...)
		}
		versions := map[string]bool{}
		for _, t := range ts {
			if t.version != "" {
				versions[t.version] = true
			}
		}
		var vs []string
		for v := range versions {
			vs = append(vs, v)
		}
		sort.Strings(vs)
		if len(vs) == 0 {
			vs = []string{"version unknown"}
		}
		fmt.Fprintf(w, "%s  %s  (%d runs, %d failed, %d main calls)\n", label, strings.Join(vs, ", "), runs, failed, countMain(ts))
		writeCompositions(w, ts)
		writeWords(w, ts)
		writeTimes(w, ts)
	}
}

func writeCompositions(w io.Writer, ts []transcript) {
	var cs []session.PromptComposition
	for _, t := range ts {
		cs = append(cs, t.compositions...)
	}
	if len(cs) == 0 {
		fmt.Fprintln(w, "  prompt_composition  no record")
		return
	}
	median := func(get func(session.PromptComposition) int) int {
		xs := make([]int, len(cs))
		for i, c := range cs {
			xs[i] = get(c)
		}
		return percentile(xs, 50)
	}
	fmt.Fprintf(w, "  prompt_composition  %d records; median bytes: system %d\n", len(cs),
		median(func(c session.PromptComposition) int { return c.SystemBytes }))
	var parts []string
	for _, name := range agent.PartNames {
		parts = append(parts, fmt.Sprintf("%s %d", name, median(func(c session.PromptComposition) int { return c.Parts[name] })))
	}
	fmt.Fprintf(w, "    parts  %s\n", strings.Join(parts, ", "))
	fmt.Fprintf(w, "    declarations  built-in %d (%d bytes), MCP %d (%d bytes)\n",
		median(func(c session.PromptComposition) int { return c.Decl.Builtin }),
		median(func(c session.PromptComposition) int { return c.Decl.BuiltinBytes }),
		median(func(c session.PromptComposition) int { return c.Decl.MCP }),
		median(func(c session.PromptComposition) int { return c.Decl.MCPBytes }))
}

func writeWords(w io.Writer, ts []transcript) {
	for _, field := range []struct {
		name string
		get  func(session.UsageRecord) string
	}{
		{"prefix", func(u session.UsageRecord) string { return u.Prefix }},
		{"history", func(u session.UsageRecord) string { return u.History }},
		{"history_cause", func(u session.UsageRecord) string { return u.HistoryCause }},
	} {
		counts := map[string]int{}
		for _, t := range ts {
			for _, u := range t.usage {
				if v := field.get(u); v != "" {
					counts[v]++
				}
			}
		}
		if len(counts) == 0 {
			fmt.Fprintf(w, "  %-13s no record\n", field.name)
			continue
		}
		var words []string
		for k := range counts {
			words = append(words, k)
		}
		sort.Strings(words)
		var parts []string
		for _, k := range words {
			parts = append(parts, fmt.Sprintf("%s %d", k, counts[k]))
		}
		fmt.Fprintf(w, "  %-13s %s\n", field.name, strings.Join(parts, ", "))
	}
}

func writeTimes(w io.Writer, ts []transcript) {
	call, first := map[string][]int{}, map[string][]int{}
	for _, t := range ts {
		for _, u := range t.usage {
			if u.CallMS > 0 {
				call[u.Source] = append(call[u.Source], u.CallMS)
			}
			if u.FirstChunkMS > 0 {
				first[u.Source] = append(first[u.Source], u.FirstChunkMS)
			}
		}
	}
	if len(call) == 0 {
		fmt.Fprintln(w, "  times (ms)    no record")
		return
	}
	var sources []string
	for s := range call {
		sources = append(sources, s)
	}
	sort.Strings(sources)
	fmt.Fprintln(w, "  times (ms)    p50 / p90")
	for _, s := range sources {
		line := fmt.Sprintf("    %-20s call %d / %d (%d calls)", s, percentile(call[s], 50), percentile(call[s], 90), len(call[s]))
		if f := first[s]; len(f) > 0 {
			line += fmt.Sprintf("   first chunk %d / %d", percentile(f, 50), percentile(f, 90))
		} else {
			line += "   first chunk no record"
		}
		fmt.Fprintln(w, line)
	}
}
