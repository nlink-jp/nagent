package runbook

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nlink-jp/nagent/internal/intake"
	"github.com/nlink-jp/toml"
)

// Bounds of set.toml's [intake] (design §15.4).
const (
	MaxAddedPerspectives = 8
	maxPerspectiveName   = 32
	maxPerspectivePrompt = 4 << 10
	// DefaultDailyIntake is [budget].daily_intake when left out: the
	// entries evaluated a day (design §15.6, Q15-6). Reviewed with the
	// measurements (§15.8).
	DefaultDailyIntake = 100
)

var perspectiveNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// IntakeDecl is set.toml's [intake] (design §15.4).
type IntakeDecl struct {
	OperatorReview bool                         `toml:"operator_review"`
	Default        map[string]IntakeDefaultDecl `toml:"default"`
	Perspective    []IntakePerspectiveDecl      `toml:"perspective"`
}

// IntakeDefaultDecl gives a default perspective a model set.
type IntakeDefaultDecl struct {
	ModelSet string `toml:"model_set"`
}

// IntakePerspectiveDecl is a perspective the operator added.
type IntakePerspectiveDecl struct {
	Name     string `toml:"name"`
	Prompt   string `toml:"prompt"`
	ModelSet string `toml:"model_set"`
}

// IntakePerspective is one perspective as the set evaluates with it:
// the five defaults first, then the added ones in the order written.
// ModelSet is "" when the perspective uses the taking runbook's set
// (decision Q15-1); otherwise Dests are that set's uses as loaded.
type IntakePerspective struct {
	intake.Perspective
	ModelSet string
	Dests    []UseDest
}

// RiskDest is the destination of a set's risk use: where an evaluator on
// that set sends the task's text (design §15.3).
func RiskDest(dests []UseDest) string {
	for _, d := range dests {
		if d.Use == "risk" {
			return d.Dest
		}
	}
	return ""
}

// intakeDecl checks [intake] and [budget].daily_intake, and resolves the
// perspectives with their sets (design §15.4).
func (c *checker) intakeDecl(md toml.MetaData, decl *SetDecl, set *Set) {
	if md.IsDefined("budget", "daily_intake") {
		if decl.Budget.DailyIntake <= 0 {
			c.bad("%s: [budget].daily_intake must be a positive number of entries", SetFile)
		}
	} else {
		decl.Budget.DailyIntake = DefaultDailyIntake
	}
	in := decl.Intake
	byName := map[string]IntakePerspective{}
	for _, p := range intake.Defaults {
		byName[p.Name] = IntakePerspective{Perspective: p}
	}
	for name, d := range in.Default {
		ip, ok := byName[name]
		if !ok || !intake.IsDefault(name) {
			c.bad("%s: [intake.default.%s] names no default perspective (one of injection, scope, exfiltration, irreversible, provenance)", SetFile, name)
			continue
		}
		ip.ModelSet, ip.Dests = c.intakeSet("[intake.default."+name+"]", d.ModelSet)
		byName[name] = ip
	}
	for _, p := range intake.Defaults {
		set.Intake = append(set.Intake, byName[p.Name])
	}
	if len(in.Perspective) > MaxAddedPerspectives {
		c.bad("%s: %d added perspectives; at most %d", SetFile, len(in.Perspective), MaxAddedPerspectives)
	}
	seen := map[string]bool{}
	for i, p := range in.Perspective {
		where := fmt.Sprintf("[[intake.perspective]] %d", i+1)
		switch {
		case len(p.Name) > maxPerspectiveName || !perspectiveNameRE.MatchString(p.Name):
			c.bad("%s: %s: name %q is not [a-z0-9-], at most %d characters", SetFile, where, p.Name, maxPerspectiveName)
			continue
		case intake.IsDefault(p.Name):
			c.bad("%s: %s: %q is a default perspective's name", SetFile, where, p.Name)
			continue
		case seen[p.Name]:
			c.bad("%s: the perspective %q is written twice", SetFile, p.Name)
			continue
		case strings.TrimSpace(p.Prompt) == "":
			c.bad("%s: the perspective %q has no prompt", SetFile, p.Name)
			continue
		case len(p.Prompt) > maxPerspectivePrompt || !utf8.ValidString(p.Prompt):
			c.bad("%s: the perspective %q's prompt is over %d bytes or not UTF-8", SetFile, p.Name, maxPerspectivePrompt)
			continue
		}
		seen[p.Name] = true
		ip := IntakePerspective{Perspective: intake.Added(p.Name, p.Prompt)}
		ip.ModelSet, ip.Dests = c.intakeSet("the perspective "+strconv.Quote(p.Name), p.ModelSet)
		set.Intake = append(set.Intake, ip)
	}
}

func (c *checker) intakeSet(where, name string) (string, []UseDest) {
	if name == "" {
		return "", nil
	}
	if c.env.ModelSets == nil {
		c.bad("%s: %s: model_set %q is not a model set of the worker's configuration", SetFile, where, name)
		return "", nil
	}
	dests, ok := c.env.ModelSets(name)
	if !ok {
		c.bad("%s: %s: model_set %q is not a model set of the worker's configuration", SetFile, where, name)
		return "", nil
	}
	return name, dests
}

// IntakeDest is a perspective given a set, and where it sends a task.
type IntakeDest struct {
	Perspective string `json:"perspective"`
	ModelSet    string `json:"model_set"`
	Dest        string `json:"dest"`
}

// bindIntake puts the perspectives' own destinations into the
// fingerprint of the task runbooks some feeds names (design §15.4, I3,
// I15): an evaluator there sends their tasks' text to those places. Only
// when a perspective names a set, so a set naming none keeps every
// fingerprint.
func bindIntake(set *Set) {
	var named []IntakeDest
	for _, p := range set.Intake {
		if p.ModelSet != "" {
			named = append(named, IntakeDest{Perspective: p.Name, ModelSet: p.ModelSet, Dest: RiskDest(p.Dests)})
		}
	}
	if len(named) == 0 {
		return
	}
	fed := map[string]bool{}
	for _, r := range set.Runbooks {
		for _, f := range r.Head.Feeds {
			fed[f] = true
		}
	}
	for i := range set.Runbooks {
		rb := &set.Runbooks[i]
		if !fed[rb.Name] || rb.Head.Kind != KindTask {
			continue
		}
		rb.IntakeDests = named
		h := sha256.New()
		field(h, []byte("nagent runbook intake destinations 1"))
		field(h, []byte(rb.Hash))
		for _, d := range named {
			field(h, []byte(d.Perspective))
			field(h, []byte(d.ModelSet))
			field(h, []byte(d.Dest))
		}
		rb.Hash = hex.EncodeToString(h.Sum(nil))
		rb.Elements = elementsOf(*rb)
	}
}

// EncodeSetDecl writes set.toml from its declaration (design §15.4, I2):
// a budget change keeps [intake]. The TOML library only reads, so this
// writes the few shapes set.toml has; Load checks what it wrote.
func EncodeSetDecl(d SetDecl) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "[budget]\ndaily_tokens = %d\ndaily_runs = %d\n", d.Budget.DailyTokens, d.Budget.DailyRuns)
	if d.Budget.DailyIntake > 0 && d.Budget.DailyIntake != DefaultDailyIntake {
		fmt.Fprintf(&b, "daily_intake = %d\n", d.Budget.DailyIntake)
	}
	if d.Breaker.Consecutive > 0 {
		fmt.Fprintf(&b, "\n[breaker]\nconsecutive = %d\n", d.Breaker.Consecutive)
	}
	in := d.Intake
	if !in.OperatorReview && len(in.Default) == 0 && len(in.Perspective) == 0 {
		return []byte(b.String())
	}
	b.WriteString("\n[intake]\n")
	fmt.Fprintf(&b, "operator_review = %t\n", in.OperatorReview)
	for _, p := range intake.Defaults {
		if dd, ok := in.Default[p.Name]; ok {
			fmt.Fprintf(&b, "\n[intake.default.%s]\nmodel_set = %s\n", p.Name, tomlString(dd.ModelSet))
		}
	}
	for _, p := range in.Perspective {
		fmt.Fprintf(&b, "\n[[intake.perspective]]\nname = %s\nprompt = %s\n", tomlString(p.Name), tomlString(p.Prompt))
		if p.ModelSet != "" {
			fmt.Fprintf(&b, "model_set = %s\n", tomlString(p.ModelSet))
		}
	}
	return []byte(b.String())
}
