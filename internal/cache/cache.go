// Package cache implements a small thread-safe LRU cache with per-entry
// TTL, built on container/list from the standard library.
package cache

import (
	"container/list"
	"sync"
	"time"
)

type entry[V any] struct {
	key string
	val V
	exp time.Time
}

// Cache is an LRU cache with TTL. It is safe for concurrent use.
type Cache[V any] struct {
	mu    sync.Mutex
	max   int
	ttl   time.Duration
	ll    *list.List // front = most recently used
	items map[string]*list.Element
	now   func() time.Time // injectable clock for tests
}

// New returns a cache holding at most max entries, each valid for ttl.
func New[V any](max int, ttl time.Duration) *Cache[V] {
	if max < 1 {
		max = 1
	}
	return &Cache[V]{
		max:   max,
		ttl:   ttl,
		ll:    list.New(),
		items: make(map[string]*list.Element),
		now:   time.Now,
	}
}

// Get returns the value for key if present and not expired, marking the
// entry as most recently used. Expired entries are removed lazily.
func (c *Cache[V]) Get(key string) (V, bool) {
	var zero V
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return zero, false
	}
	en := el.Value.(*entry[V])
	if c.now().After(en.exp) {
		c.ll.Remove(el)
		delete(c.items, key)
		return zero, false
	}
	c.ll.MoveToFront(el)
	return en.val, true
}

// Put inserts or refreshes key, evicting the least recently used entry
// when the cache is full.
func (c *Cache[V]) Put(key string, val V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		en := el.Value.(*entry[V])
		en.val = val
		en.exp = c.now().Add(c.ttl)
		c.ll.MoveToFront(el)
		return
	}
	c.items[key] = c.ll.PushFront(&entry[V]{key: key, val: val, exp: c.now().Add(c.ttl)})
	if c.ll.Len() > c.max {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.items, last.Value.(*entry[V]).key)
	}
}

// Len returns the number of entries currently stored, including any
// expired entries that have not yet been lazily evicted.
func (c *Cache[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
