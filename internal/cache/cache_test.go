package cache

import (
	"testing"
	"time"
)

func newTestCache(max int, ttl time.Duration) (*Cache[string], *time.Time) {
	c := New[string](max, ttl)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	return c, &now
}

func TestPutGet(t *testing.T) {
	c, _ := newTestCache(4, time.Minute)
	c.Put("k", "v")
	if got, ok := c.Get("k"); !ok || got != "v" {
		t.Fatalf("Get = %q, %v; want v, true", got, ok)
	}
	if _, ok := c.Get("missing"); ok {
		t.Fatal("Get returned a value for a missing key")
	}
}

func TestTTLExpiry(t *testing.T) {
	c, now := newTestCache(4, time.Minute)
	c.Put("k", "v")
	*now = now.Add(59 * time.Second)
	if _, ok := c.Get("k"); !ok {
		t.Fatal("entry expired before TTL")
	}
	*now = now.Add(2 * time.Second)
	if _, ok := c.Get("k"); ok {
		t.Fatal("entry served after TTL")
	}
	if c.Len() != 0 {
		t.Fatalf("Len = %d after lazy eviction, want 0", c.Len())
	}
}

func TestLRUEviction(t *testing.T) {
	c, _ := newTestCache(2, time.Minute)
	c.Put("a", "1")
	c.Put("b", "2")
	c.Get("a") // a is now most recently used
	c.Put("c", "3")
	if _, ok := c.Get("b"); ok {
		t.Fatal("least recently used entry b survived eviction")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("recently used entry a was evicted")
	}
	if _, ok := c.Get("c"); !ok {
		t.Fatal("newest entry c missing")
	}
	if c.Len() != 2 {
		t.Fatalf("Len = %d, want 2", c.Len())
	}
}

func TestPutRefreshesExistingKey(t *testing.T) {
	c, now := newTestCache(2, time.Minute)
	c.Put("a", "old")
	*now = now.Add(50 * time.Second)
	c.Put("a", "new")
	*now = now.Add(30 * time.Second) // 80s after first put, 30s after refresh
	got, ok := c.Get("a")
	if !ok || got != "new" {
		t.Fatalf("Get = %q, %v; want refreshed value within refreshed TTL", got, ok)
	}
	if c.Len() != 1 {
		t.Fatalf("Len = %d, want 1 (no duplicate entry)", c.Len())
	}
}
