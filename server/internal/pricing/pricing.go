// Package pricing prices token usage that an agent CLI reported without a cost.
package pricing

import (
	_ "embed"
	"encoding/json"
	"log/slog"
	"strings"
)

// Price is in US dollars per million tokens.
type Price struct {
	Provider                             string
	Input, Output, CacheRead, CacheWrite float64
}

// Prices are the providers' list prices per million tokens, keyed by the model
// name the CLI reports. Only models whose CLI reports no cost need a row.
var Prices = map[string]Price{
	// Standard prompts up to 200k tokens; longer prompts are undercounted.
	"gemini-3-pro": {Provider: "google", Input: 2, Output: 12, CacheRead: 0.2},
	// Cursor uses subscription billing; this is an API list-price estimate.
	"gpt-5":       {Provider: "openai", Input: 1.25, Output: 10, CacheRead: 0.125},
	"gpt-5-codex": {Provider: "openai", Input: 1.25, Output: 10, CacheRead: 0.125},
	"gpt-5.6-sol": {Provider: "openai", Input: 4, Output: 20, CacheRead: 0.4, CacheWrite: 5},
}

// openRouterJSON is written by scripts/sync-model-catalog.mjs, which says what
// each number is.
//
//go:embed openrouter.gen.json
var openRouterJSON []byte

var openRouter = func() map[string][][]float64 {
	var m map[string][][]float64
	if err := json.Unmarshal(openRouterJSON, &m); err != nil {
		panic(err)
	}
	return m
}()

// grokModels maps the bare name Grok Build gives a model, dots as dashes, to
// its OpenRouter id. Grok runs several makers' models and reports no cost on a
// subscription. An empty id marks an ambiguous bare name: only the
// maker-qualified key identifies its price.
var grokModels = indexGrokModels(openRouter)

func indexGrokModels(catalog map[string][][]float64) map[string]string {
	m := make(map[string]string, 2*len(catalog))
	add := func(name, id string) {
		key := strings.ReplaceAll(name, ".", "-")
		if _, seen := m[key]; seen {
			m[key] = ""
			return
		}
		m[key] = id
	}
	for id := range catalog {
		_, name, qualified := strings.Cut(id, "/")
		add(name, id)
		if qualified {
			add(id, id)
		}
	}
	return m
}

// openRouterPrice is OpenRouter's price for a model a CLI names with that
// provider, "openrouter:maker/model" (Hermes) or "openrouter/maker/model".
// Above a model's long-prompt band the band's price applies to all of a run's
// tokens: single requests are not known, so this is an upper bound, and upper
// is true.
func openRouterPrice(model string, prompt int64) (price Price, upper, ok bool) {
	id, ok := strings.CutPrefix(model, "openrouter:")
	if !ok {
		id, ok = strings.CutPrefix(model, "openrouter/")
	}
	bands := openRouter[id]
	if !ok || len(bands) == 0 {
		return Price{}, false, false
	}
	p := bands[0]
	for _, band := range bands[1:] {
		if float64(prompt) > band[0] {
			p, upper = band[1:], true
		}
	}
	return Price{Provider: "openrouter", Input: p[0], Output: p[1], CacheRead: p[2], CacheWrite: p[3]}, upper, true
}

// ConservativeUpperBound identifies aggregate usage that could include requests
// in the long-context band. Individual request boundaries are unavailable, so
// applying that band to all tokens is an upper bound, not a billing claim.
func ConservativeUpperBound(model string, input, cacheRead, cacheWrite int64) bool {
	const threshold int64 = 272000
	return model == "gpt-5.6-sol" && (input > threshold || cacheRead > threshold-input || cacheWrite > threshold-input-cacheRead)
}

// CostFor estimates one usage row at standard API list prices. A model with no
// list price is priced at its provider's most expensive known model, or the
// most expensive overall when the provider has none, so the spend shown never
// understates what a run cost; estimated is true then, and when OpenRouter's
// long-prompt price is applied to a whole run.
func CostFor(provider, model string, input, output, cacheRead, cacheWrite int64) (usd float64, estimated bool) {
	p, ok := Prices[model]
	ambiguous := false
	if id, found := grokModels[strings.ReplaceAll(model, ".", "-")]; provider == "grok" && found {
		if id == "" {
			p, ok, ambiguous = Price{}, false, true
		} else {
			model, ok = "openrouter/"+id, false
		}
	}
	if !ok && !ambiguous {
		p, estimated, ok = openRouterPrice(model, input+cacheRead+cacheWrite)
		if estimated {
			warnUpperBound(model)
		}
	}
	if !ok {
		estimated = true
		key := highest(provider)
		p = Prices[key]
		slog.Info("no list price for model; estimated at the provider's highest price", "model", model, "provider", provider, "priced_as", key)
		model = key
	}
	if ConservativeUpperBound(model, input, cacheRead, cacheWrite) {
		p.Input *= 2
		p.CacheRead *= 2
		p.CacheWrite *= 2
		p.Output *= 1.5
		warnUpperBound(model)
	}
	return (float64(input)*p.Input + float64(output)*p.Output +
		float64(cacheRead)*p.CacheRead + float64(cacheWrite)*p.CacheWrite) / 1e6, estimated
}

func warnUpperBound(model string) {
	slog.Warn("conservative upper bound for aggregate token usage; API list-price estimate, not provider billing", "model", model)
}

// highest names the dearest model of the provider (by input plus output
// price), or of all providers when it has none. Ties go to the smaller name.
func highest(provider string) string {
	best := ""
	for _, only := range []bool{true, false} {
		for k, p := range Prices {
			if only && p.Provider != provider {
				continue
			}
			if d := p.Input + p.Output; best == "" || d > Prices[best].Input+Prices[best].Output || (d == Prices[best].Input+Prices[best].Output && k < best) {
				best = k
			}
		}
		if best != "" {
			break
		}
	}
	return best
}
