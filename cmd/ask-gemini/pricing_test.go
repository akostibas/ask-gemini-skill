package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// onDate pins the clock that picks a price period.
func onDate(t *testing.T, day string) {
	t.Helper()
	d, err := time.Parse("2006-01-02", day)
	if err != nil {
		t.Fatal(err)
	}
	orig := now
	now = func() time.Time { return d }
	t.Cleanup(func() { now = orig })
}

func TestEstimateCostText(t *testing.T) {
	// gemini-4-carbon: $4/1M in, $20/1M out.
	u := usage{promptTokens: 1_000_000, outputTokens: 1_000_000, totalTokens: 2_000_000}
	cost, ok := estimateCost("gemini-4-carbon", u, 0)
	if !ok {
		t.Fatal("expected a known price for gemini-4-carbon")
	}
	if !approx(cost, 24) {
		t.Errorf("cost = %v, want 24 (4 + 20)", cost)
	}
}

func TestEstimateCostFollowsScheduledPriceChange(t *testing.T) {
	// gemini-3.8-flash doubles from $0.75/$3.75 to $1.50/$7.50 on 2027-01-01.
	u := usage{promptTokens: 1_000_000, outputTokens: 1_000_000, totalTokens: 2_000_000}
	for day, want := range map[string]float64{"2026-12-31": 4.5, "2027-01-01": 9, "2027-06-01": 9} {
		onDate(t, day)
		cost, _ := estimateCost("gemini-3.8-flash", u, 0)
		if !approx(cost, want) {
			t.Errorf("on %s cost = %v, want %v", day, cost, want)
		}
	}
}

func TestPricingTableWellFormed(t *testing.T) {
	for model, periods := range modelPricing {
		for i, p := range periods {
			if i == 0 && p.from != "" {
				t.Errorf("%s: first rate should have no start date", model)
			}
			if i > 0 && p.from <= periods[i-1].from {
				t.Errorf("%s: rates out of date order", model)
			}
		}
	}
	for _, m := range []string{defaultModel, defaultImageModel, defaultDecisionModel} {
		if _, ok := modelPricing[m]; !ok {
			t.Errorf("default model %s has no price", m)
		}
	}
}

func TestEstimateCostImageUsesPerImage(t *testing.T) {
	// Image models bill output per image, not per token — output tokens must
	// not inflate the cost, but thinking bills at the text rate.
	// gemini-2.5-flash-image: $0.30/1M in, $0.039/image, $2.50/1M thinking.
	u := usage{promptTokens: 1_000_000, outputTokens: 5_000, thinkingTokens: 1_000_000, totalTokens: 2_005_000}
	cost, ok := estimateCost("gemini-2.5-flash-image", u, 2)
	if !ok {
		t.Fatal("expected a known price for gemini-2.5-flash-image")
	}
	want := 0.30 + 2*0.039 + 2.50 // input + two images + thinking
	if !approx(cost, want) {
		t.Errorf("cost = %v, want %v", cost, want)
	}
}

func TestEstimateCostIncludesThinkingTokens(t *testing.T) {
	// Thinking tokens bill at the output rate and must not be dropped.
	// gemini-4-carbon: $20/1M out. 1M visible + 1M thinking = $40 output.
	u := usage{outputTokens: 1_000_000, thinkingTokens: 1_000_000, totalTokens: 2_000_000}
	cost, ok := estimateCost("gemini-4-carbon", u, 0)
	if !ok {
		t.Fatal("expected a known price")
	}
	if !approx(cost, 40) {
		t.Errorf("cost = %v, want 40 (2M output-billed tokens at $20/1M)", cost)
	}
}

func TestEstimateCostUnknownModel(t *testing.T) {
	if _, ok := estimateCost("gemini-made-up", usage{promptTokens: 100}, 0); ok {
		t.Error("expected unknown model to report no price")
	}
}

func TestFormatUsageKnownModel(t *testing.T) {
	// 1240 in + (830 visible + 98 thinking = 928) out = 2070 total. The "out"
	// figure includes thinking, and the components sum to the total.
	u := usage{promptTokens: 1240, outputTokens: 830, thinkingTokens: 98, totalTokens: 2168}
	got := formatUsage("gemini-4-carbon", "", u, 0)
	for _, want := range []string{"1,240 in", "928 out", "98 thinking", "2,168 tokens", "est. cost: ~$", pricingVerified} {
		if !strings.Contains(got, want) {
			t.Errorf("formatUsage output %q missing %q", got, want)
		}
	}
}

func TestFormatUsageNoThinkingOmitsNote(t *testing.T) {
	u := usage{promptTokens: 100, outputTokens: 50, totalTokens: 150}
	got := formatUsage("gemini-4-carbon", "", u, 0)
	if strings.Contains(got, "thinking") {
		t.Errorf("did not expect a thinking note when thinkingTokens is 0, got %q", got)
	}
}

func TestFormatUsageUnknownModel(t *testing.T) {
	got := formatUsage("gemini-made-up", "", usage{promptTokens: 10, totalTokens: 10}, 0)
	if !strings.Contains(got, "unknown") {
		t.Errorf("expected unknown-price note, got %q", got)
	}
}

func TestFormatUsagePricesTheServedModel(t *testing.T) {
	// A retired model rerouted by Google is billed as the model that answered.
	u := usage{promptTokens: 1_000_000, totalTokens: 1_000_000}
	got := formatUsage("gemini-4-argon", "gemini-4-neon", u, 0)
	if !strings.Contains(got, "~$3.00 (gemini-4-neon, requested gemini-4-argon") {
		t.Errorf("want neon's $3 input rate and both names, got %q", got)
	}
	got = formatUsage("gemini-4-carbon", "gemini-4-carbon-001", u, 0)
	if !strings.Contains(got, "~$4.00 (gemini-4-carbon,") {
		t.Errorf("a dated snapshot should price as its base model, got %q", got)
	}
	got = formatUsage("gemini-4-carbon", "gemini-9-mystery", u, 0)
	if !strings.Contains(got, "unknown") || !strings.Contains(got, "gemini-9-mystery") {
		t.Errorf("an unpriced served model must not borrow the requested price, got %q", got)
	}
}

func TestFormatUsageNotReported(t *testing.T) {
	got := formatUsage("gemini-4-carbon", "", usage{}, 0)
	if !strings.Contains(got, "not reported") {
		t.Errorf("expected 'not reported' when the API returns no usage, got %q", got)
	}
}

func TestFormatUSDPrecision(t *testing.T) {
	cases := map[float64]string{
		2.5:      "2.50",
		0.134:    "0.1340",
		0.000039: "0.000039",
	}
	for in, want := range cases {
		if got := formatUSD(in); got != want {
			t.Errorf("formatUSD(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestCommafy(t *testing.T) {
	cases := map[int]string{0: "0", 42: "42", 999: "999", 1000: "1,000", 1234567: "1,234,567"}
	for in, want := range cases {
		if got := commafy(in); got != want {
			t.Errorf("commafy(%d) = %q, want %q", in, got, want)
		}
	}
}
