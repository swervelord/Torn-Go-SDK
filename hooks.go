package torn

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RequestEvent is the redacted payload passed to hooks. URL
// never contains a key; KeyHint is "***" plus at most four key characters.
type RequestEvent struct {
	Operation string
	Method    string
	URL       string
	Version   string
	// Attempt counts sends of this request, starting at 1.
	Attempt int
	KeyHint string
	// Status is the HTTP status (0 before a response or on transport errors).
	Status int
	// Code is the Torn error code of the failure, or 0 when the event has
	// none: set on OnRetry and OnError for API errors, including key
	// failover and rate-limit waits.
	Code int
	// Kind is the error kind of Err (see ErrorKind), "" without an error.
	Kind     string
	Duration time.Duration
	// Delay is the wait before the next attempt (OnRetry only).
	Delay time.Duration
	// Err is the failure for OnRetry and OnError (redacted).
	Err error
}

// Hooks observe the executor. Hooks run synchronously on the calling
// goroutine and must not block for long; a panicking hook is recovered.
type Hooks struct {
	// OnRequest runs before every send.
	OnRequest func(RequestEvent)
	// OnResponse runs after every successful response.
	OnResponse func(RequestEvent)
	// OnRetry runs before an automatic retry (key failover, backoff or rate wait).
	OnRetry func(RequestEvent)
	// OnError runs when a request fails for good.
	OnError func(RequestEvent)
}

func (c *Client) emit(hook func(RequestEvent), e RequestEvent) {
	if hook == nil {
		return
	}
	defer func() { _ = recover() }()
	hook(e)
}

// Cache stores successful raw responses. Implementations must be safe
// for concurrent use. Errors are never cached.
type Cache interface {
	Get(key string) ([]byte, bool)
	Set(key string, value []byte, ttl time.Duration)
}

// MemoryCache is an in-memory TTL Cache. The zero value is not usable; call
// NewMemoryCache.
type MemoryCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
	now     func() time.Time
	max     int
}

type cacheEntry struct {
	value   []byte
	expires time.Time
}

// NewMemoryCache returns an in-memory cache holding at most maxEntries
// responses (0 means 1024). now supplies time (nil means time.Now).
func NewMemoryCache(maxEntries int, now func() time.Time) *MemoryCache {
	if maxEntries <= 0 {
		maxEntries = 1024
	}
	if now == nil {
		now = time.Now
	}
	return &MemoryCache{entries: map[string]cacheEntry{}, now: now, max: maxEntries}
}

// Get returns a copy of a live entry.
func (m *MemoryCache) Get(key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[key]
	if !ok {
		return nil, false
	}
	if !m.now().Before(e.expires) {
		delete(m.entries, key)
		return nil, false
	}
	return append([]byte(nil), e.value...), true
}

// Set stores a copy of value for ttl, evicting expired and then oldest entries.
func (m *MemoryCache) Set(key string, value []byte, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if len(m.entries) >= m.max {
		var oldestKey string
		var oldest time.Time
		for k, e := range m.entries {
			if !now.Before(e.expires) {
				delete(m.entries, k)
				continue
			}
			if oldestKey == "" || e.expires.Before(oldest) {
				oldestKey, oldest = k, e.expires
			}
		}
		if len(m.entries) >= m.max {
			delete(m.entries, oldestKey)
		}
	}
	m.entries[key] = cacheEntry{append([]byte(nil), value...), now.Add(ttl)}
}

// Len returns the number of stored entries, including expired ones not yet evicted.
func (m *MemoryCache) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

// cacheKey identifies a request without containing a key: version, path,
// sorted query and the identity of the key that sends it: the owner
// id when known, else a fingerprint of the key, so a response fetched with
// one key is never served to a request sent with a key of another owner.
func (c *Client) cacheKey(version, path string, q url.Values, keyIndex int) string {
	names := make([]string, 0, len(q))
	for k := range q {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(version + " " + path + "?")
	for _, k := range names {
		b.WriteString(url.QueryEscape(k) + "=" + url.QueryEscape(strings.Join(q[k], ",")) + "&")
	}
	b.WriteString("#" + c.keyIdentity(keyIndex))
	return b.String()
}

// keyIdentity names the owner of pool key i for cache scoping.
func (c *Client) keyIdentity(i int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if i < 0 || i >= len(c.pool.keys) {
		return "none"
	}
	k := c.pool.keys[i]
	if k.owner != 0 {
		return "owner:" + strconv.FormatInt(k.owner, 10)
	}
	return "key:" + keySetFingerprint([]string{k.key})
}

// peekKey returns the pool key the next request would use (round robin over
// keys that are not disabled), without reserving budget; -1 when none.
func (c *Client) peekKey() int {
	now := c.cfg.Scheduler.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for n := range c.pool.keys {
		i := (c.pool.nextKey + n) % len(c.pool.keys)
		k := &c.pool.keys[i]
		k.refresh(now)
		if k.status != KeyDisabled {
			return i
		}
	}
	return -1
}

// cacheTTL is the upstream cache lifetime documented for an operation.
// A generic /{resource}?selections= call uses the shortest documented
// lifetime of its selections; when any selection documents none, or for
// other operations without one, Config.CacheTTL applies (default: the
// spec-wide DefaultCacheTTLSeconds).
func (c *Client) cacheTTL(operation, path string, selections []string) time.Duration {
	if m, ok := operationMetadata[operation]; ok && m.CacheTTLSeconds > 0 {
		return time.Duration(m.CacheTTLSeconds) * time.Second
	}
	resource := strings.Trim(path, "/")
	if g, ok := genericCatalog[resource]; ok && g.ID == operation && len(selections) > 0 {
		shortest := 0
		for _, s := range selections {
			ttl := selectionCacheTTL(resource, s)
			if ttl == 0 {
				return c.cfg.CacheTTL
			}
			if shortest == 0 || ttl < shortest {
				shortest = ttl
			}
		}
		return time.Duration(shortest) * time.Second
	}
	return c.cfg.CacheTTL
}

// selectionCacheTTL is the shortest documented cache lifetime of a selection's
// exact endpoints, or 0.
func selectionCacheTTL(resource, selection string) int {
	ttl := 0
	for _, cap := range selectionCatalog {
		if cap.Resource != resource || cap.Name != selection {
			continue
		}
		for _, ep := range cap.Endpoints {
			m := operationMetadata[ep.ID]
			if m.CacheTTLSeconds == 0 {
				return 0
			}
			if ttl == 0 || m.CacheTTLSeconds < ttl {
				ttl = m.CacheTTLSeconds
			}
		}
	}
	return ttl
}

func keySetFingerprint(keys []string) string {
	sorted := append([]string(nil), keys...)
	sort.Strings(sorted)
	h := sha256.Sum256([]byte(strings.Join(sorted, "\n")))
	return hex.EncodeToString(h[:8])
}
