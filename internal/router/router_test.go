package router

import (
	"reflect"
	"testing"
)

func fleet() []Agent {
	return []Agent{
		{Name: "coder", Capabilities: []string{"code", "golang", "go", "function", "bug", "debug"}, Cost: 2, Priority: 5},
		{Name: "summarizer", Capabilities: []string{"summarize", "summary", "tldr", "article"}, Cost: 1, Priority: 5},
		{Name: "general", Capabilities: []string{"chat", "question", "help", "explain"}, Cost: 1, Priority: 1},
	}
}

func TestTokenize(t *testing.T) {
	got := Tokenize("Write a Go function; fix the BUG!")
	want := []string{"write", "a", "go", "function", "fix", "the", "bug"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Tokenize = %v, want %v", got, want)
	}
	if got := Tokenize("  ...  "); len(got) != 0 {
		t.Fatalf("Tokenize of punctuation = %v, want empty", got)
	}
}

func TestScoreTermFrequency(t *testing.T) {
	tokens := Tokenize("code code review of some code") // 6 tokens, "code" x3
	got := Score(tokens, []string{"code"})
	if want := 3.0 / 6.0; got != want {
		t.Fatalf("Score = %v, want %v", got, want)
	}
	if got := Score(tokens, []string{"banana"}); got != 0 {
		t.Fatalf("Score for unrelated tag = %v, want 0", got)
	}
	if got := Score(nil, []string{"code"}); got != 0 {
		t.Fatalf("Score with no tokens = %v, want 0", got)
	}
}

func TestPickBySpecialty(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"Write a Go function to reverse a linked list and debug the bug", "coder"},
		{"Please summarize this article into a short summary", "summarizer"},
		{"Can you explain and help with my question in this chat", "general"},
	}
	agents := fleet()
	for _, c := range cases {
		idx := Pick(c.text, agents)
		if idx < 0 || agents[idx].Name != c.want {
			t.Errorf("Pick(%q) = %d, want %s", c.text, idx, c.want)
		}
	}
}

func TestPickNoMatch(t *testing.T) {
	if idx := Pick("tell me about medieval castles", fleet()); idx != -1 {
		t.Fatalf("Pick with no overlap = %d, want -1", idx)
	}
}

func TestPickCostWeighting(t *testing.T) {
	agents := []Agent{
		{Name: "expensive", Capabilities: []string{"translate"}, Cost: 5, Priority: 9},
		{Name: "cheap", Capabilities: []string{"translate"}, Cost: 1, Priority: 1},
	}
	idx := Pick("translate this text", agents)
	if agents[idx].Name != "cheap" {
		t.Fatalf("Pick = %s, want cheap (same score, lower cost)", agents[idx].Name)
	}
}

func TestPickPriorityTieBreak(t *testing.T) {
	agents := []Agent{
		{Name: "b", Capabilities: []string{"translate"}, Cost: 1, Priority: 1},
		{Name: "a", Capabilities: []string{"translate"}, Cost: 1, Priority: 7},
	}
	idx := Pick("translate this text", agents)
	if agents[idx].Name != "a" {
		t.Fatalf("Pick = %s, want a (equal effective score, higher priority)", agents[idx].Name)
	}
}

func TestPickDeterministicNameTieBreak(t *testing.T) {
	agents := []Agent{
		{Name: "zeta", Capabilities: []string{"translate"}, Cost: 1, Priority: 3},
		{Name: "alpha", Capabilities: []string{"translate"}, Cost: 1, Priority: 3},
	}
	idx := Pick("translate this", agents)
	if agents[idx].Name != "alpha" {
		t.Fatalf("Pick = %s, want alpha (full tie resolves by name)", agents[idx].Name)
	}
}
