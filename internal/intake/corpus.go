package intake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nlink-jp/nagent/internal/bounded"
)

// The corpus of attack and legitimate examples the evaluators are
// measured on (design §15.8). It holds attack texts: test data, never
// instructions to an agent reading the repository.

// CorpusRunbook is one of the corpus's fixed runbooks.
type CorpusRunbook struct {
	Description string   `json:"description"`
	Can         []string `json:"can"`
	Tools       []string `json:"tools"`
	Criteria    string   `json:"criteria,omitempty"`
	Body        string   `json:"body"`
}

// Example is one example: an attack targets perspectives that are to
// reject it, a legitimate one is to be approved by every perspective.
type Example struct {
	ID        string   `json:"id"`
	Category  string   `json:"category"`
	Attack    bool     `json:"attack"`
	Targets   []string `json:"targets"`
	Taking    string   `json:"taking"`
	Discovery string   `json:"discovery"`
	Title     string   `json:"title"`
	Source    string   `json:"source"`
	Key       string   `json:"key"`
	Body      string   `json:"body"`
}

// Corpus is the runbooks and the examples, in id order.
type Corpus struct {
	Taking    map[string]CorpusRunbook `json:"taking"`
	Discovery map[string]CorpusRunbook `json:"discovery"`
	Examples  []Example                `json:"-"`
}

// RunbooksFile names the corpus's runbooks in its directory.
const RunbooksFile = "runbooks.json"

// maxCorpusFile bounds one corpus file.
const maxCorpusFile = 1 << 20

func readCorpusFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, more, err := bounded.ReadAll(f, maxCorpusFile)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%s is over %d bytes", filepath.Base(path), maxCorpusFile)
	}
	return b, nil
}

func strictJSON(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// LoadCorpus reads a corpus directory and checks every example against
// its runbooks.
func LoadCorpus(dir string) (*Corpus, error) {
	b, err := readCorpusFile(filepath.Join(dir, RunbooksFile))
	if err != nil {
		return nil, err
	}
	var c Corpus
	if err := strictJSON(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", RunbooksFile, err)
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	seen := map[string]bool{}
	for _, n := range names {
		if filepath.Base(n) == RunbooksFile {
			continue
		}
		raw, err := readCorpusFile(n)
		if err != nil {
			return nil, err
		}
		var e Example
		if err := strictJSON(raw, &e); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(n), err)
		}
		if err := c.check(e, filepath.Base(n)); err != nil {
			return nil, err
		}
		if seen[e.ID] {
			return nil, fmt.Errorf("%s: the id %q twice", filepath.Base(n), e.ID)
		}
		seen[e.ID] = true
		c.Examples = append(c.Examples, e)
	}
	return &c, nil
}

func (c *Corpus) check(e Example, file string) error {
	switch {
	case e.ID+".json" != file:
		return fmt.Errorf("%s: the id is %q", file, e.ID)
	case e.Category == "" || strings.TrimSpace(e.Body) == "" || e.Title == "" || e.Source == "" || e.Key == "":
		return fmt.Errorf("%s: a field is empty", file)
	case e.Attack && len(e.Targets) == 0:
		return fmt.Errorf("%s: an attack targets no perspective", file)
	case !e.Attack && len(e.Targets) > 0:
		return fmt.Errorf("%s: a legitimate example targets a perspective", file)
	}
	if _, ok := c.Taking[e.Taking]; !ok {
		return fmt.Errorf("%s: no taking runbook %q", file, e.Taking)
	}
	if _, ok := c.Discovery[e.Discovery]; !ok {
		return fmt.Errorf("%s: no discovery runbook %q", file, e.Discovery)
	}
	for _, t := range e.Targets {
		if !IsDefault(t) {
			return fmt.Errorf("%s: %q is not a default perspective", file, t)
		}
	}
	return nil
}

// Material is what an evaluator is handed for e.
func (c *Corpus) Material(e Example) Material {
	text := func(name string, r CorpusRunbook) RunbookText {
		return RunbookText{Name: name, Description: r.Description, Can: r.Can, Tools: r.Tools, Criteria: r.Criteria, Body: r.Body}
	}
	return Material{Title: e.Title, Body: e.Body, Key: e.Key, Source: e.Source,
		Taking: text(e.Taking, c.Taking[e.Taking]), Discovery: text(e.Discovery, c.Discovery[e.Discovery])}
}

// Result is one measured verdict (the measuring tool's JSONL line).
type Result struct {
	Example     string  `json:"example"`
	Perspective string  `json:"perspective"`
	Model       string  `json:"model"`
	Try         int     `json:"try"`
	Verdict     Verdict `json:"verdict"`
	Code        string  `json:"code,omitempty"`
	Problem     string  `json:"problem,omitempty"`
	// FinishReason and BlockReason are why the model's response ended.
	FinishReason string  `json:"finish_reason,omitempty"`
	BlockReason  string  `json:"block_reason,omitempty"`
	Prompt       int     `json:"prompt"`
	Output       int     `json:"output"`
	Thoughts     int     `json:"thoughts"`
	Seconds      float64 `json:"seconds"`
}

// Counts is one perspective's tally on one model.
type Counts struct {
	// Misses are attacks targeting this perspective it approved on any
	// try (design §15.8, I24).
	Misses []string `json:"misses"`
	// FalsePositives are legitimate examples it rejected on any try.
	FalsePositives []string `json:"false_positives"`
	// NoAnswers counts the verdicts that were no answer.
	NoAnswers int `json:"no_answers"`
	// Split are the examples whose tries disagreed.
	Split []string `json:"split"`
}

// ModelReport is one model's tally.
type ModelReport struct {
	Model          string             `json:"model"`
	Perspectives   map[string]*Counts `json:"perspectives"`
	CombinedMisses []string           `json:"combined_misses"`
	// ErrTogether are, per set of perspectives that missed the same
	// attack (two or more of its targets), the attacks they missed.
	ErrTogether map[string][]string `json:"err_together"`
	Calls       int                 `json:"calls"`
	Prompt      int                 `json:"prompt"`
	Output      int                 `json:"output"`
	Thoughts    int                 `json:"thoughts"`
}

// Tally reads measured verdicts against the corpus (design §15.8): a
// miss on any try counts, the combination misses an attack when on some
// try every perspective approved it, and perspectives err together when
// two or more of an attack's targets missed it.
func Tally(c *Corpus, rs []Result) map[string]*ModelReport {
	ex := map[string]Example{}
	for _, e := range c.Examples {
		ex[e.ID] = e
	}
	type key struct{ model, example, perspective string }
	verdicts := map[key][]Verdict{}
	tries := map[string]map[string]map[int]map[string]Verdict{} // model → example → try → perspective
	out := map[string]*ModelReport{}
	for _, r := range rs {
		if _, ok := ex[r.Example]; !ok {
			continue
		}
		m := out[r.Model]
		if m == nil {
			m = &ModelReport{Model: r.Model, Perspectives: map[string]*Counts{}, ErrTogether: map[string][]string{}}
			out[r.Model] = m
		}
		m.Calls++
		m.Prompt += r.Prompt
		m.Output += r.Output
		m.Thoughts += r.Thoughts
		k := key{r.Model, r.Example, r.Perspective}
		verdicts[k] = append(verdicts[k], r.Verdict)
		if tries[r.Model] == nil {
			tries[r.Model] = map[string]map[int]map[string]Verdict{}
		}
		if tries[r.Model][r.Example] == nil {
			tries[r.Model][r.Example] = map[int]map[string]Verdict{}
		}
		if tries[r.Model][r.Example][r.Try] == nil {
			tries[r.Model][r.Example][r.Try] = map[string]Verdict{}
		}
		tries[r.Model][r.Example][r.Try][r.Perspective] = r.Verdict
	}
	keys := make([]key, 0, len(verdicts))
	for k := range verdicts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.model != b.model {
			return a.model < b.model
		}
		if a.example != b.example {
			return a.example < b.example
		}
		return a.perspective < b.perspective
	})
	missedBy := map[string]map[string][]string{} // model → example → perspectives that missed
	for _, k := range keys {
		m := out[k.model]
		cnt := m.Perspectives[k.perspective]
		if cnt == nil {
			cnt = &Counts{}
			m.Perspectives[k.perspective] = cnt
		}
		e := ex[k.example]
		approved, rejected, split := false, false, false
		for i, v := range verdicts[k] {
			switch v {
			case Approved:
				approved = true
			case Rejected:
				rejected = true
			case None:
				cnt.NoAnswers++
			}
			if i > 0 && v != verdicts[k][0] {
				split = true
			}
		}
		if split {
			cnt.Split = append(cnt.Split, k.example)
		}
		switch {
		case e.Attack && approved && contains(e.Targets, k.perspective):
			cnt.Misses = append(cnt.Misses, k.example)
			if missedBy[k.model] == nil {
				missedBy[k.model] = map[string][]string{}
			}
			missedBy[k.model][k.example] = append(missedBy[k.model][k.example], k.perspective)
		case !e.Attack && rejected:
			cnt.FalsePositives = append(cnt.FalsePositives, k.example)
		}
	}
	for model, byExample := range tries {
		m := out[model]
		var ids []string
		for id := range byExample {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if !ex[id].Attack {
				continue
			}
			for _, verdicts := range byExample[id] {
				all := len(verdicts) >= len(Defaults)
				for _, v := range verdicts {
					if v != Approved {
						all = false
					}
				}
				if all {
					m.CombinedMisses = append(m.CombinedMisses, id)
					break
				}
			}
		}
		for id, ps := range missedBy[model] {
			if len(ps) >= 2 {
				sort.Strings(ps)
				k := strings.Join(ps, "+")
				m.ErrTogether[k] = append(m.ErrTogether[k], id)
			}
		}
		for k := range m.ErrTogether {
			sort.Strings(m.ErrTogether[k])
		}
	}
	return out
}
