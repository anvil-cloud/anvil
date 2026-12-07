package cmd

import (
	"strings"
	"testing"
)

func TestWriteGuardrails(t *testing.T) {
	plan := &orgPlan{Guardrails: []orgPlanGuardrail{{
		Rule: "allowedRegions", Policy: "anvil-allowed-regions", Target: "root",
		Lines: [][2]string{{"allow", "ap-southeast-2"}, {"us-east-1", "acm, waf"}, {"", "lambdaEdge off"}},
	}}}
	var b strings.Builder
	writeGuardrails(&b, plan, orgState{}, false)
	want := "  + allowedRegions   Root (anvil-allowed-regions)\n" +
		"      allow      ap-southeast-2\n" +
		"      us-east-1  acm, waf\n" +
		"                 lambdaEdge off\n\n"
	if b.String() != want {
		t.Errorf("got:\n%q\nwant:\n%q", b.String(), want)
	}

	// Already deployed: no "+".
	b.Reset()
	writeGuardrails(&b, plan, orgState{Policies: map[string]bool{"anvil-allowed-regions": true}}, false)
	if !strings.HasPrefix(b.String(), "    allowedRegions") {
		t.Errorf("deployed guardrail still marked new: %q", b.String())
	}

	// Nothing opted in: nothing printed.
	b.Reset()
	writeGuardrails(&b, &orgPlan{}, orgState{}, false)
	if b.String() != "" {
		t.Errorf("printed %q with no guardrails", b.String())
	}
}

func TestParseOrgStateGuardrails(t *testing.T) {
	dep := []byte(`{"resources":[{"urn":"urn:pulumi:org::p::anvil:org:Guardrail::anvil-allowed-regions","type":"anvil:org:Guardrail"}]}`)
	st, err := parseOrgState(dep)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Policies["anvil-allowed-regions"] {
		t.Errorf("Guardrail not read from state: %v", st.Policies)
	}
}
