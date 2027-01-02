package service

import (
	"testing"

	"lykeion/server/pkg/agent"
)

// On a subscription Grok Build reports tokens and no cost, so its run gets the
// list price of the model it names, whoever makes that model.
func TestGrokUsageGetsTheListPrice(t *testing.T) {
	r := Report{provider: providers["grok"], Usage: []agent.Usage{{Model: "grok-4.7", InputTokens: 1e5, OutputTokens: 1e4}, {Model: "claude-opus-5-6", InputTokens: 1e5, OutputTokens: 1e4}}}
	if err := r.check(true); err != nil {
		t.Fatal(err)
	}
	for _, u := range r.Usage {
		if u.Estimated || u.CostReported || u.CostUSD == nil || *u.CostUSD <= 0 {
			t.Errorf("%s: %+v", u.Model, u)
		}
	}
}
