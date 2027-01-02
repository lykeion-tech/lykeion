package pricing

import (
	"bytes"
	"log/slog"
	"math"
	"strings"
	"testing"
)

func TestHistoricalCodexPriceIsUnchanged(t *testing.T) {
	if got := costOf("gpt-5-codex", 2_000_000, 1_000_000, 3_000_000, 1_000_000); math.Abs(got-12.875) > 1e-9 {
		t.Fatalf("historical cost %v", got)
	}
}

func TestSupportedCodexEstimateBands(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		input, output, read, write int64
		want                       float64
		warning                    bool
	}{
		{"base_boundary", 122000, 10, 100000, 50000, 0.7782, false},
		{"upper_boundary", 122001, 10, 100000, 50000, 1.556308, true},
		{"output_only", 0, 10, 0, 0, 0.0002, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
			defer slog.SetDefault(prev)
			got := costOf("gpt-5.6-sol", tc.input, tc.output, tc.read, tc.write)
			if math.Abs(got-tc.want) > 1e-9 {
				t.Fatalf("cost %v, want %v", got, tc.want)
			}
			if strings.Contains(buf.String(), "conservative upper bound") != tc.warning {
				t.Fatalf("warning %q", buf.String())
			}
		})
	}
}

func costOf(model string, input, output, read, write int64) float64 {
	usd, _ := CostFor("openai", model, input, output, read, write)
	return usd
}

func TestUnknownModelUsesProvidersHighestPrice(t *testing.T) {
	want, _ := CostFor("openai", "gpt-5.6-sol", 1e6, 1e6, 0, 0)
	got, est := CostFor("openai", "gpt-6.1-sol", 1e6, 1e6, 0, 0)
	if !est || got != want || got == 0 {
		t.Fatalf("unknown openai model: %v estimated=%v, want %v", got, est, want)
	}
	if _, est := CostFor("openai", "gpt-5", 1e6, 1e6, 0, 0); est {
		t.Fatal("known model marked estimated")
	}
	// The dearest entry overall is gpt-5.6-sol.
	if got, est := CostFor("nobody", "x", 1e6, 1e6, 0, 0); !est || got != want {
		t.Fatalf("unknown provider: %v estimated=%v, want %v", got, est, want)
	}
}

func TestOpenRouterPrices(t *testing.T) {
	old := openRouter
	t.Cleanup(func() { openRouter = old })
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	openRouter = map[string][][]float64{
		"z-ai/glm":  {{0.5, 2, 0.1, 0.5}},
		"x/long":    {{1, 4, 0.1, 1}, {200000, 2, 8, 0.2, 2}, {400000, 3, 12, 0.3, 3}},
		"x/it:free": {{0, 0, 0, 0}},
	}
	for _, tc := range []struct {
		model                      string
		input, output, read, write int64
		want                       float64
		upper                      bool
	}{
		{"openrouter:z-ai/glm", 1e6, 1e6, 1e6, 1e6, 3.1, false},
		{"openrouter/z-ai/glm", 1e6, 1e6, 0, 0, 2.5, false},
		{"openrouter:x/it:free", 1e6, 1e6, 1e6, 0, 0, false},
		// The band counts the whole prompt, cached or not. Its price for all of
		// the run's tokens is an upper bound: estimated, with a warning.
		{"openrouter:x/long", 100000, 1e6, 60000, 40000, 4.146, false},
		{"openrouter:x/long", 100001, 1e6, 60000, 40000, 8.292002, true},
		{"openrouter:x/long", 400001, 1e6, 0, 0, 13.200003, true},
	} {
		logged.Reset()
		if got, est := CostFor("", tc.model, tc.input, tc.output, tc.read, tc.write); est != tc.upper || math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("%+v: cost %v, estimated %v", tc, got, est)
		}
		if strings.Contains(logged.String(), "conservative upper bound") != tc.upper {
			t.Errorf("%+v: warning %q", tc, logged.String())
		}
	}
	// A model with no known price, or named with another provider or none, is
	// still charged at the highest.
	highest, _ := CostFor("nobody", "x", 1e6, 1e6, 0, 0)
	for _, model := range []string{"openrouter:z-ai/new", "deepseek:z-ai/glm", "z-ai/glm", "openrouter:"} {
		if got, est := CostFor("", model, 1e6, 1e6, 0, 0); !est || got != highest {
			t.Errorf("%s: cost %v, estimated %v", model, got, est)
		}
	}
}

// Grok Build names each maker's models without the maker, and some with dashes
// for dots. On a subscription it reports no cost.
func TestGrokModelsUseTheirListPrice(t *testing.T) {
	for name, id := range map[string]string{"grok-4.7": "x-ai/grok-4.7", "claude-opus-5-6": "anthropic/claude-opus-5.6", "gpt-6.2-sol": "openai/gpt-6.2-sol"} {
		want, _ := CostFor("", "openrouter/"+id, 1e5, 1e4, 1e4, 0)
		if got, est := CostFor("grok", name, 1e5, 1e4, 1e4, 0); est || got != want || got == 0 {
			t.Errorf("%s: %v estimated=%v, want %v", name, got, est, want)
		}
	}
	if _, est := CostFor("grok", "no-such-model", 1e5, 1e4, 0, 0); !est {
		t.Error("a model without a list price isn't marked estimated")
	}
	if _, est := CostFor("openai", "grok-4.7", 1e5, 1e4, 0, 0); !est {
		t.Error("another CLI's bare name was matched")
	}
}

func TestShippedOpenRouterPrices(t *testing.T) {
	if len(openRouter) < 200 || len(openRouter["z-ai/glm-5.3"]) == 0 {
		t.Fatalf("%d models", len(openRouter))
	}
	for id, bands := range openRouter {
		for i, b := range bands {
			if i > 0 {
				if len(b) != 5 || b[0] <= 0 || i > 1 && b[0] <= bands[i-1][0] {
					t.Fatalf("%s: band %v", id, b)
				}
				b = b[1:]
			}
			if len(b) != 4 {
				t.Fatalf("%s: %v", id, b)
			}
			for _, usd := range b {
				if usd < 0 || usd == 0 && !strings.HasSuffix(id, ":free") && id != "openrouter/free" {
					t.Errorf("%s: price %v", id, b)
				}
			}
		}
	}
}

func TestGrokDuplicateBareModelNames(t *testing.T) {
	oldPrices, oldModels := openRouter, grokModels
	prev := slog.Default()
	t.Cleanup(func() {
		openRouter, grokModels = oldPrices, oldModels
		slog.SetDefault(prev)
	})
	slog.SetDefault(slog.New(slog.DiscardHandler))

	openRouter = map[string][][]float64{
		"first/shared.1":  {{1, 2, 0, 0}},
		"second/shared-1": {{3, 4, 0, 0}},
		"third/shared-1":  {{5, 6, 0, 0}},
		"first/unique.1":  {{7, 8, 0, 0}},
		"first/gpt-5":     {{1, 1, 0, 0}},
		"second/gpt-5":    {{2, 2, 0, 0}},
	}
	fallback, _ := CostFor("grok", "no-such-model", 1e6, 0, 0, 0)
	for range 20 {
		grokModels = indexGrokModels(openRouter)
		for _, name := range []string{"shared.1", "shared-1", "gpt-5"} {
			if id, found := grokModels[strings.ReplaceAll(name, ".", "-")]; !found || id != "" {
				t.Fatalf("%s: indexed as %q, found=%v; want ambiguous", name, id, found)
			}
			got, estimated := CostFor("grok", name, 1e6, 0, 0, 0)
			if !estimated || got != fallback {
				t.Errorf("%s: cost %v estimated=%v, want fallback %v", name, got, estimated, fallback)
			}
		}
		for _, tc := range []struct {
			name string
			want float64
		}{
			{"first/shared.1", 1},
			{"first/shared-1", 1},
			{"second/shared-1", 3},
			{"third/shared-1", 5},
			{"unique.1", 7},
			{"first/unique-1", 7},
		} {
			if got, estimated := CostFor("grok", tc.name, 1e6, 0, 0, 0); estimated || got != tc.want {
				t.Errorf("%s: cost %v estimated=%v, want %v", tc.name, got, estimated, tc.want)
			}
		}
	}
}
