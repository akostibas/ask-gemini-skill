package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// pricingVerified is when the modelPricing table below was last checked against
// Google's published rates (https://aistudio.google.com/docs/pricing). The
// cost line is stamped with this date; when prices change, update the numbers
// AND this date together.
const pricingVerified = "2026-12"

// modelPrice holds standard-tier USD rates for one model. Text models set
// inputPerM/outputPerM. Image models set inputPerM and perImage — their output
// is billed per generated image (at the default ~1K resolution), and outputPerM
// is their text rate, charged on thinking tokens only (image tokens are in the
// per-image price). Values are estimates; see pricingVerified.
type modelPrice struct {
	from       string  // YYYY-MM-DD this rate takes effect; "" = already in effect
	inputPerM  float64 // USD per 1M input tokens
	outputPerM float64 // USD per 1M output (text) tokens
	perImage   float64 // USD per generated image at default resolution
}

// modelPricing is the declarative price table. Add a row to price a new model;
// a model absent here reports tokens but "cost: unknown". A model with an
// announced price change lists each rate in date order. Image input rates are
// approximate (the per-image rate dominates).
var modelPricing = map[string][]modelPrice{
	"gemini-4-carbon":   {{inputPerM: 4.00, outputPerM: 20.00}},
	"gemini-4-neon":     {{inputPerM: 3.00, outputPerM: 15.00}},
	"gemini-4-hydrogen": {{inputPerM: 1.50, outputPerM: 7.50}},
	"gemini-3.8-flash": {
		{inputPerM: 0.75, outputPerM: 3.75},
		{from: "2027-01-01", inputPerM: 1.50, outputPerM: 7.50},
	},
	"gemini-3.6-flash": {
		{inputPerM: 0.75, outputPerM: 3.75},
		{from: "2027-01-01", inputPerM: 1.50, outputPerM: 7.50},
	},
	"gemini-3.5-flash-lite":       {{inputPerM: 0.30, outputPerM: 2.50}},
	"gemini-3.1-flash-lite":       {{inputPerM: 0.25, outputPerM: 1.50}},
	"gemini-decision-2":           {{inputPerM: 0.10}}, // no output charge
	"gemini-decision-1":           {{inputPerM: 0.10}},
	"gemini-nano-banana-3":        {{inputPerM: 1.50, outputPerM: 7.50, perImage: 0.0336}},
	"gemini-nano-banana-2.1":      {{inputPerM: 1.50, outputPerM: 7.50, perImage: 0.0336}},
	"gemini-3-pro-image":          {{inputPerM: 2.00, outputPerM: 12.00, perImage: 0.134}},
	"gemini-3.1-flash-image":      {{inputPerM: 0.50, outputPerM: 3.00, perImage: 0.067}},
	"gemini-3.1-flash-lite-image": {{inputPerM: 0.25, outputPerM: 1.50, perImage: 0.0336}},
	"gemini-2.5-flash-image":      {{inputPerM: 0.30, outputPerM: 2.50, perImage: 0.039}},
}

// now is a var so tests can pin the date that picks a price period.
var now = time.Now

// priceFor returns the rate in effect today for model.
func priceFor(model string) (modelPrice, bool) {
	periods, ok := modelPricing[model]
	if !ok || len(periods) == 0 {
		return modelPrice{}, false
	}
	today := now().Format("2006-01-02")
	p := periods[0]
	for _, q := range periods[1:] {
		if q.from <= today {
			p = q
		}
	}
	return p, true
}

// usage carries the token counts the API reports for one request. outputTokens
// is the visible answer (candidates); thinkingTokens is hidden reasoning on
// thinking models, billed at the output rate.
type usage struct {
	promptTokens   int
	outputTokens   int
	thinkingTokens int
	totalTokens    int
}

// reported is true when the API actually returned token counts.
func (u usage) reported() bool { return u.totalTokens > 0 || u.promptTokens > 0 }

// billedOutput is what the output rate applies to: the answer plus any hidden
// thinking tokens.
func (u usage) billedOutput() int { return u.outputTokens + u.thinkingTokens }

// estimateCost returns the estimated USD cost for a request and whether a price
// was known for the model. numImages counts generated images (0 for text).
func estimateCost(model string, u usage, numImages int) (float64, bool) {
	p, ok := priceFor(model)
	if !ok {
		return 0, false
	}
	cost := float64(u.promptTokens) / 1e6 * p.inputPerM
	if p.perImage > 0 {
		cost += float64(numImages)*p.perImage + float64(u.thinkingTokens)/1e6*p.outputPerM
	} else {
		cost += float64(u.billedOutput()) / 1e6 * p.outputPerM
	}
	return cost, true
}

// formatUsage builds the usage/cost report printed to stderr after a request.
// served is the model the API says answered ("" if not reported); Google
// silently reroutes retired models, so that is the one billed.
func formatUsage(requested, served string, u usage, numImages int) string {
	model, label := requested, requested
	_, servedKnown := modelPricing[served]
	// A dated snapshot of the requested model (gemini-x-001) is the same model.
	sameModel := served == requested || (!servedKnown && strings.HasPrefix(served, requested+"-"))
	if served != "" && !sameModel {
		model, label = served, fmt.Sprintf("%s, requested %s", served, requested)
	}
	if !u.reported() {
		return "usage: not reported by the API"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "usage: %s in + %s out",
		commafy(u.promptTokens), commafy(u.billedOutput()))
	if u.thinkingTokens > 0 {
		fmt.Fprintf(&b, " (%s thinking)", commafy(u.thinkingTokens))
	}
	fmt.Fprintf(&b, " = %s tokens", commafy(u.totalTokens))
	if cost, ok := estimateCost(model, u, numImages); ok {
		fmt.Fprintf(&b, "\nest. cost: ~$%s (%s, prices as of %s)", formatUSD(cost), label, pricingVerified)
	} else {
		fmt.Fprintf(&b, "\nest. cost: unknown (no baked-in price for %s)", label)
	}
	return b.String()
}

// formatUSD renders a dollar amount with enough precision to be meaningful for
// sub-cent consults without a wall of zeros for larger ones.
func formatUSD(c float64) string {
	switch {
	case c >= 1:
		return fmt.Sprintf("%.2f", c)
	case c >= 0.01:
		return fmt.Sprintf("%.4f", c)
	default:
		return fmt.Sprintf("%.6f", c)
	}
}

// commafy formats a non-negative integer with thousands separators (1240 ->
// "1,240").
func commafy(n int) string {
	s := strconv.Itoa(n)
	if n < 1000 {
		return s
	}
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	return string(out)
}
