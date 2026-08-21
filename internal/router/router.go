// Package router picks the best backend agent for a request by scoring
// the request text against each agent's capability tags using term
// frequency, weighted by the agent's relative cost.
package router

import (
	"strings"
	"unicode"
)

// Agent is a routing candidate.
type Agent struct {
	Name         string
	Capabilities []string
	Cost         float64 // relative cost weight, > 0
	Priority     int     // tie-breaker, higher wins
}

// Tokenize lowercases s and splits it on any non-letter, non-digit rune.
func Tokenize(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// Score returns the term-frequency overlap between the request tokens and
// a set of capability tags: for every word of every tag, its frequency in
// the request text is added. A request that mentions "code" twice in ten
// tokens contributes 0.2 for a "code" tag.
func Score(tokens []string, capabilities []string) float64 {
	if len(tokens) == 0 {
		return 0
	}
	tf := make(map[string]float64, len(tokens))
	for _, t := range tokens {
		tf[t]++
	}
	n := float64(len(tokens))
	var score float64
	for _, tag := range capabilities {
		for _, w := range Tokenize(tag) {
			score += tf[w] / n
		}
	}
	return score
}

// Pick returns the index of the best agent for text, or -1 when no
// agent's capabilities overlap the request at all. Ranking is by
// score/cost descending, then priority descending, then name ascending
// so results are deterministic.
func Pick(text string, agents []Agent) int {
	tokens := Tokenize(text)
	best := -1
	var bestEff float64
	for i, a := range agents {
		score := Score(tokens, a.Capabilities)
		if score == 0 {
			continue
		}
		cost := a.Cost
		if cost <= 0 {
			cost = 1
		}
		eff := score / cost
		switch {
		case best == -1 || eff > bestEff:
			best, bestEff = i, eff
		case eff == bestEff:
			b := agents[best]
			if a.Priority > b.Priority || (a.Priority == b.Priority && a.Name < b.Name) {
				best = i
			}
		}
	}
	return best
}
