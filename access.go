package torn

import (
	"context"
	"net/url"
	"strings"

	"github.com/swervelord/Torn-Go-SDK/models"
)

// AccessLevel is a Torn key access level. Values match
// spec/shared/access-levels.json.
type AccessLevel string

// Access levels in increasing order. Custom keys have per-selection grants and
// are never rejected client-side.
const (
	AccessPublic  AccessLevel = "public"
	AccessMinimal AccessLevel = "minimal"
	AccessLimited AccessLevel = "limited"
	AccessFull    AccessLevel = "full"
	AccessCustom  AccessLevel = "custom"
)

var accessRank = map[AccessLevel]int{AccessPublic: 1, AccessMinimal: 2, AccessLimited: 3, AccessFull: 4}

// IsKnown reports whether the level is one of the documented levels.
func (a AccessLevel) IsKnown() bool { return accessRank[a] > 0 || a == AccessCustom }

// Satisfies reports whether a key with level a may call an operation that
// requires level required. Unknown and custom levels are assumed sufficient.
func (a AccessLevel) Satisfies(required AccessLevel) bool {
	have, need := accessRank[a], accessRank[required]
	if have == 0 || need == 0 {
		return true
	}
	return have >= need
}

// AccessLevelFromKeyType converts the key/info access type ("Public Only",
// "Minimal Access", "Limited Access", "Full Access", "Custom").
func AccessLevelFromKeyType(t string) AccessLevel {
	switch strings.ToLower(strings.Fields(t + " x")[0]) {
	case "public":
		return AccessPublic
	case "minimal":
		return AccessMinimal
	case "limited":
		return AccessLimited
	case "full":
		return AccessFull
	case "custom":
		return AccessCustom
	}
	return ""
}

// OperationAccessLevel returns the minimum key access level documented for an
// operation ID.
func OperationAccessLevel(operationID string) (AccessLevel, bool) {
	m, ok := operationMetadata[operationID]
	return m.AccessLevel, ok
}

// SelectionAccessLevel returns the access level required by a selection: the
// highest level among its exact endpoints. ok is false for selections without
// a v2 endpoint (v1-only or unknown).
func SelectionAccessLevel(resource, selection string) (AccessLevel, bool) {
	resource, selection = strings.ToLower(strings.TrimSpace(resource)), strings.ToLower(strings.TrimSpace(selection))
	for _, c := range selectionCatalog {
		if c.Resource != resource || c.Name != selection {
			continue
		}
		var level AccessLevel
		for _, ep := range c.Endpoints {
			if m, ok := operationMetadata[ep.ID]; ok && accessRank[m.AccessLevel] > accessRank[level] {
				level = m.AccessLevel
			}
		}
		return level, level != ""
	}
	return "", false
}

// KeyInfo is the key/info result for one configured key.
type KeyInfo struct {
	// Key is the redacted key ("***" plus at most four characters).
	Key    string
	Index  int
	Access AccessLevel
	// OwnerID is the Torn user ID that owns the key.
	OwnerID int64
	Info    models.KeyInfoResponse
	Err     error
}

// RefreshKeyInfo calls GET /key/info once per configured key, records each key's
// access level for CheckAccess and owner, and, with Config.DetectKeyOwners,
// merges keys of the same Torn user into one shared rate-limit budget. With DetectKeyOwners the client also does this automatically before
// its first request; RefreshKeyInfo forces a refresh of every key.
func (c *Client) RefreshKeyInfo(ctx context.Context) ([]KeyInfo, error) {
	c.detectMu.Lock()
	defer c.detectMu.Unlock()
	keys := c.pool.allKeys()
	out := make([]KeyInfo, len(keys))
	var firstErr error
	for i := range keys {
		out[i] = c.keyInfo(ctx, i)
		if out[i].Err != nil && firstErr == nil {
			firstErr = out[i].Err
		}
	}
	c.regroup()
	return out, firstErr
}

// keyInfo fetches key/info for pool key i and records the outcome. A failed
// lookup leaves the key ungrouped and schedules a retry.
func (c *Client) keyInfo(ctx context.Context, i int) KeyInfo {
	key := c.pool.keys[i].key
	info := KeyInfo{Key: redactKey(key), Index: i}
	raw, _, err := c.doOperation(ctx, Operation{ID: "getKeyInfo", Path: "/key/info", Method: "GET"}, map[string]any{"key": key}, RequestOptions{NoCache: true, DisableFallback: true}, "v2", nil, false, requestMeta{detecting: true})
	if err == nil {
		err = c.decodeResponse("getKeyInfo", "KeyInfoResponse", raw, &info.Info, RequestOptions{})
	}
	now := c.cfg.Scheduler.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	k := &c.pool.keys[i]
	if err != nil {
		info.Err = err
		k.detect, k.detectRetry = detectFailed, now.Add(c.cfg.RateWindow)
		return info
	}
	info.Access = AccessLevelFromKeyType(string(info.Info.Info.Access.Type))
	info.OwnerID = int64(info.Info.Info.User.ID)
	k.access, k.owner, k.detect = info.Access, info.OwnerID, detectDone
	return info
}

// detectOwners runs key/info for every key whose owner is not known yet, once
// before the first request and again for keys whose detection failed after
// their retry time. It never fails the caller's request.
func (c *Client) detectOwners(ctx context.Context) {
	if !c.cfg.DetectKeyOwners || c.ownersKnown.Load() {
		return
	}
	c.detectMu.Lock()
	defer c.detectMu.Unlock()
	now := c.cfg.Scheduler.Now()
	var pending []int
	c.mu.Lock()
	remaining := 0
	for i := range c.pool.keys {
		k := &c.pool.keys[i]
		if k.detect == detectDone {
			continue
		}
		remaining++
		if k.status != KeyDisabled && (k.detect == detectPending || !k.detectRetry.After(now)) {
			pending = append(pending, i)
		}
	}
	c.mu.Unlock()
	if remaining == 0 {
		c.ownersKnown.Store(true)
		return
	}
	detected := false
	for _, i := range pending {
		if ctx.Err() != nil {
			break
		}
		if c.keyInfo(ctx, i).Err == nil {
			detected = true
		}
	}
	if detected {
		c.regroup()
	}
}

// regroup merges rate-limit groups by owner when DetectKeyOwners is set.
func (c *Client) regroup() {
	if !c.cfg.DetectKeyOwners {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.regroupByOwner()
}

// regroupByOwner merges the rate-limit groups of keys with the same owner.
func (c *Client) regroupByOwner() {
	p := &c.pool
	byOwner := map[int64]int{}
	for i := range p.keys {
		k := &p.keys[i]
		if k.owner == 0 {
			continue
		}
		g, ok := byOwner[k.owner]
		if !ok {
			byOwner[k.owner] = k.group
			continue
		}
		if g != k.group {
			old := k.group
			for _, t := range p.groups[old].sends {
				p.groups[g].record(t)
			}
			p.groups[old].sends = nil
			for j := range p.keys {
				if p.keys[j].group == old {
					p.keys[j].group = g
				}
			}
		}
	}
}

// OperationInfo is the access lookup view of one operation.
type OperationInfo struct {
	ID string
	OperationMetadata
}

// LookupOperation returns an operation's access level, paginated flag,
// stability (x-stability) and path by operation ID.
func LookupOperation(id string) (OperationInfo, bool) {
	m, ok := operationMetadata[id]
	return OperationInfo{ID: id, OperationMetadata: m}, ok
}

// OperationForPath finds the operation serving a request path such as
// "/user/123/profile", "/v2/torn/items" or a full API URL; a query string is
// ignored. Literal segments win over {parameter} segments, so /user/profile
// is getMyProfile and /user/7/profile getUserProfile.
func OperationForPath(path string) (OperationInfo, bool) {
	if u, err := url.Parse(path); err == nil && u.Path != "" {
		path = u.Path
	} else if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	path = strings.TrimPrefix(strings.TrimSuffix(path, "/"), "/v2")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	want := strings.Split(strings.Trim(path, "/"), "/")
	best, bestScore := "", -1
	for id, m := range operationMetadata {
		segs := strings.Split(strings.Trim(m.Path, "/"), "/")
		if len(segs) != len(want) {
			continue
		}
		score := 0
		for i, s := range segs {
			if strings.HasPrefix(s, "{") {
				continue
			}
			if !strings.EqualFold(s, want[i]) {
				score = -1
				break
			}
			score++
		}
		if score > bestScore || score == bestScore && score >= 0 && id < best {
			best, bestScore = id, score
		}
	}
	if bestScore < 0 {
		return OperationInfo{}, false
	}
	return LookupOperation(best)
}

// RequiredAccess returns the key access level needed to request selections of
// resource together: the strictest level among them. Selections
// whose level is custom and selections without a v2 endpoint (v1-only or
// unknown) are skipped, so they never disable the check for the others; ok is
// false when no selection has a known level (custom when all are custom).
func RequiredAccess(resource string, selections []string) (AccessLevel, bool) {
	var level AccessLevel
	custom := false
	for _, s := range selections {
		l, ok := SelectionAccessLevel(resource, s)
		if !ok {
			continue
		}
		if l == AccessCustom {
			custom = true
			continue
		}
		if accessRank[l] > accessRank[level] {
			level = l
		}
	}
	if level == "" && custom {
		return AccessCustom, true
	}
	return level, level != ""
}
