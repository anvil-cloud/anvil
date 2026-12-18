package cmd

// Preview lines for opt-in guardrails (guardrails.allowedRegions, …): what
// each one allows and exempts, printed before Pulumi's preview. The SDK
// builds the lines (guardrails/rules/*.ts) and passes them through discovery.
// Design: contributing/design/org/06-guardrails.md.

import (
	"fmt"
	"io"
	"os"
)

var orgTargetNames = map[string]string{"root": "Root", "suspended": "Suspended", "emergency": "emergency account"}

// printGuardrails writes each opt-in guardrail with its lines. "+" marks one
// whose policy isn't in state yet.
func printGuardrails(plan *orgPlan, st orgState) {
	writeGuardrails(os.Stdout, plan, st, true)
}

func writeGuardrails(w io.Writer, plan *orgPlan, st orgState, color bool) {
	if plan == nil || len(plan.Guardrails) == 0 {
		return
	}
	paint := func(f func(string) string, s string) string {
		if color {
			return f(s)
		}
		return s
	}
	for _, g := range plan.Guardrails {
		sign := " "
		if !st.Policies[g.Policy] {
			sign = paint(green, "+")
		}
		target := orgTargetNames[g.Target]
		if target == "" {
			target = g.Target
		}
		fmt.Fprintf(w, "  %s %s   %s %s\n", sign, paint(bold, g.Rule), target, paint(dim, "("+g.Policy+")"))
		width := 0
		for _, l := range g.Lines {
			width = max(width, len(l[0]))
		}
		for _, l := range g.Lines {
			text := l[1]
			if l[0] == "note" {
				text = paint(dim, text)
			}
			fmt.Fprintf(w, "      %-*s  %s\n", width, l[0], text)
		}
	}
	fmt.Fprintln(w)
}
