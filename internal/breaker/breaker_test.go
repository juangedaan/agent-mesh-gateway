package breaker

import (
	"testing"
	"time"
)

// clock is a controllable time source for tests.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newTestBreaker(threshold int, cooldown time.Duration) (*Breaker, *clock) {
	b := New(threshold, cooldown)
	c := &clock{t: time.Unix(1000, 0)}
	b.now = c.now
	return b, c
}

func TestStartsClosed(t *testing.T) {
	b, _ := newTestBreaker(3, time.Minute)
	if b.State() != Closed || !b.Allow() {
		t.Fatal("new breaker should be closed and allow calls")
	}
}

func TestOpensAfterThreshold(t *testing.T) {
	b, _ := newTestBreaker(3, time.Minute)
	b.Failure()
	b.Failure()
	if b.State() != Closed {
		t.Fatal("breaker opened before threshold")
	}
	b.Failure()
	if b.State() != Open {
		t.Fatalf("state = %v after 3 failures, want open", b.State())
	}
	if b.Allow() {
		t.Fatal("open breaker allowed a call before cooldown")
	}
}

func TestSuccessResetsFailureCount(t *testing.T) {
	b, _ := newTestBreaker(3, time.Minute)
	b.Failure()
	b.Failure()
	b.Success()
	b.Failure()
	b.Failure()
	if b.State() != Closed {
		t.Fatal("success should reset the consecutive-failure count")
	}
}

func TestHalfOpenSingleProbe(t *testing.T) {
	b, c := newTestBreaker(1, time.Minute)
	b.Failure()
	if b.State() != Open {
		t.Fatal("expected open")
	}
	c.advance(59 * time.Second)
	if b.Allow() {
		t.Fatal("allowed before cooldown elapsed")
	}
	c.advance(2 * time.Second)
	if !b.Allow() {
		t.Fatal("expected a probe after cooldown")
	}
	if b.State() != HalfOpen {
		t.Fatalf("state = %v, want half-open", b.State())
	}
	if b.Allow() {
		t.Fatal("half-open breaker admitted a second concurrent probe")
	}
}

func TestProbeSuccessCloses(t *testing.T) {
	b, c := newTestBreaker(1, time.Minute)
	b.Failure()
	c.advance(time.Minute)
	if !b.Allow() {
		t.Fatal("expected probe")
	}
	b.Success()
	if b.State() != Closed || !b.Allow() {
		t.Fatal("successful probe should close the breaker")
	}
}

func TestProbeFailureReopens(t *testing.T) {
	b, c := newTestBreaker(3, time.Minute)
	b.Failure()
	b.Failure()
	b.Failure()
	c.advance(time.Minute)
	if !b.Allow() {
		t.Fatal("expected probe")
	}
	b.Failure() // single probe failure re-opens, threshold not required
	if b.State() != Open {
		t.Fatalf("state = %v after failed probe, want open", b.State())
	}
	if b.Allow() {
		t.Fatal("re-opened breaker allowed a call immediately")
	}
	c.advance(time.Minute)
	if !b.Allow() {
		t.Fatal("cooldown should restart after a failed probe")
	}
}

func TestStateString(t *testing.T) {
	for s, want := range map[State]string{Closed: "closed", Open: "open", HalfOpen: "half-open"} {
		if s.String() != want {
			t.Errorf("State(%d).String() = %q, want %q", s, s.String(), want)
		}
	}
}
