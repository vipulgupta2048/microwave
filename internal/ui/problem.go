package ui

import (
	"errors"
	"fmt"
	"strings"
)

// Problem is an error that already knows what went wrong, why, and how to
// fix it. Plain errors work too; they just carry only the "what".
type Problem struct {
	What, Why, Fix string
	Err            error
}

// Explain builds a Problem.
func Explain(what, why, fix string) *Problem {
	return &Problem{What: what, Why: why, Fix: fix}
}

func (p *Problem) Error() string {
	if p.Why == "" {
		return p.What
	}
	return p.What + ": " + p.Why
}

// Unwrap exposes the underlying error, if any.
func (p *Problem) Unwrap() error { return p.Err }

// split breaks any error into what / why / fix; fix overrides the error's own.
func split(err error, fix string) Problem {
	var problem *Problem
	if errors.As(err, &problem) {
		result := *problem
		if fix != "" {
			result.Fix = fix
		}
		return result
	}
	what, why, _ := strings.Cut(err.Error(), "\n")
	return Problem{What: what, Why: strings.TrimSpace(why), Fix: fix}
}

// Error prints an error as what / why / fix on stderr, or as
// {"ok":false,"error":{message,why,hint}} on stdout in --json mode.
func (o *Out) Error(err error, fix string) {
	if err == nil {
		return
	}
	problem := split(err, fix)
	if o.JSON {
		o.writeJSON(false, o.Command, map[string]any{"error": map[string]string{
			"message": problem.What, "why": problem.Why, "hint": problem.Fix,
		}})
		return
	}
	p := o.err()
	fmt.Fprintf(o.Err, "%s %s\n", p.paint(kindFail, o.glyphs().fail), p.paint(kindBold, problem.What))
	if problem.Why != "" {
		fmt.Fprintf(o.Err, "  %s\n", problem.Why)
	}
	if problem.Fix != "" {
		fmt.Fprintf(o.Err, "  %s %s\n", p.paint(kindDim, "fix:"), problem.Fix)
	}
}
