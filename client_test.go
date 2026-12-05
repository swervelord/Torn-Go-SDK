package torn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/swervelord/Torn-Go-SDK/models"
	"github.com/swervelord/Torn-Go-SDK/torntest"
)

const secretKey = "MOCKSECRETKEY001"

func newMockClient(t *testing.T, mock *torntest.Transport, mutate func(*Config)) (*Client, *torntest.Clock) {
	t.Helper()
	clock := torntest.NewClock(time.Unix(1_700_000_000, 0))
	mock.Clock = clock
	cfg := Config{APIKeys: []string{secretKey}, HTTPClient: &http.Client{Transport: mock}, Scheduler: clock, Jitter: JitterNone}
	if mutate != nil {
		mutate(&cfg)
	}
	c, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c, clock
}

func TestDecodeErrorCarriesPathValueAndRawBody(t *testing.T) {
	body := `{"travel":{"destination":"Torn","method":null,"departed_at":null,"arrival_at":null,"time_left":"soon"}}`
	mock := torntest.NewTransport(torntest.JSON(200, body))
	c, _ := newMockClient(t, mock, nil)
	_, _, err := c.GetMyTravelInformation(context.Background(), GetMyTravelInformationParams{})
	var d *DecodeError
	if !errors.As(err, &d) || d.Operation != "getMyTravelInformation" || d.Path != "$.travel.time_left" || d.Expected != "integer" || d.Value != `"soon"` || string(d.Raw()) != body {
		t.Fatalf("%#v %v", d, err)
	}
	var md *models.DecodeError
	if !errors.As(err, &md) || !IsDecodeError(err) {
		t.Fatal("model decode error not wrapped")
	}
	// Array indexes are located on the error path only.
	var items models.TornItemsResponse
	err = json.Unmarshal([]byte(`{"items":[{"id":1},{"id":"x"}]}`), &items)
	if err == nil || !strings.Contains(err.Error(), "$.items[0]") && !strings.Contains(err.Error(), "$.items[") {
		t.Fatalf("array path: %v", err)
	}
}

func TestStrictDecodingIsOptIn(t *testing.T) {
	body := `{"profile":{"id":1,"name":"Test","level":10,"gender":"Futuregender","status":{"description":"Okay","details":null,"state":"Okay","color":"green","until":null},"brand_new":1}}`
	mock := torntest.NewTransport(torntest.JSON(200, body), torntest.JSON(200, body))
	c, _ := newMockClient(t, mock, nil)
	got, _, err := c.GetMyBasicInformation(context.Background(), GetMyBasicInformationParams{})
	if err != nil || got.Profile.Gender.IsKnown() || got.Profile.Gender != "Futuregender" || string(got.Profile.AdditionalProperties["brand_new"]) != "1" {
		t.Fatalf("tolerant decode: %+v %v", got.Profile, err)
	}
	_, _, err = c.GetMyBasicInformation(context.Background(), GetMyBasicInformationParams{}, RequestOptions{Strict: true})
	var d *DecodeError
	if !errors.As(err, &d) || !d.Strict {
		t.Fatalf("strict decode: %v", err)
	}
}

// TestSpecOverridesItemStats covers the wire_name and type spec overrides on
// the live itemstats shape: both names decode, encoding writes the wire name,
// the model exposes both names and the item name is a plain string, in
// tolerant and strict mode alike.
func TestSpecOverridesItemStats(t *testing.T) {
	live := []byte(`{"itemstats":[{"id":247,"uid":123456,"name":"Katana","type":"Weapon","sub_type":"Slashing","stats":[{"id":1,"title":"Damage","value":60}]}]}`)
	for _, strict := range []bool{false, true} {
		var r models.TornItemStatsResponse
		if err := json.Unmarshal(live, &r); err != nil {
			t.Fatal(err)
		}
		if len(r.Itemdetails) != 1 || r.Itemdetails[0].Name != "Katana" || len(r.Itemstats()) != 1 || r.Itemstats()[0].ID != 247 || len(r.AdditionalProperties) != 0 {
			t.Fatalf("decode: %+v", r)
		}
		if strict {
			if err := models.ValidateStrict("TornItemStatsResponse", live); err != nil {
				t.Fatalf("strict validation of the live shape: %v", err)
			}
		} else if err := models.Validate("TornItemStatsResponse", live); err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(r)
		if err != nil || !strings.Contains(string(out), `"itemstats":[`) || strings.Contains(string(out), "itemdetails") {
			t.Fatalf("encode: %s %v", out, err)
		}
		mock := torntest.NewTransport(torntest.JSON(200, live))
		c, _ := newMockClient(t, mock, nil)
		got, _, err := c.GetTornItemStats(context.Background(), GetTornItemStatsParams{Ids: []models.ItemUid{123456}}, RequestOptions{Strict: strict})
		if err != nil || got.Itemstats()[0].Name != "Katana" {
			t.Fatalf("strict=%v typed call: %+v %v", strict, got, err)
		}
	}
	var spec models.TornItemStatsResponse
	if err := json.Unmarshal([]byte(`{"itemdetails":[]}`), &spec); err != nil || spec.Itemdetails == nil {
		t.Fatalf("spec name: %v", err)
	}
	if err := models.ValidateStrict("TornItemStatsResponse", []byte(`{"itemdetails":[]}`)); err != nil {
		t.Fatalf("strict spec name: %v", err)
	}
	if err := json.Unmarshal([]byte(`{}`), &spec); err == nil || !strings.Contains(err.Error(), "itemstats") {
		t.Fatalf("missing list: %v", err)
	}
}

// Members Torn no longer documents are kept in AdditionalProperties, and old
// enum spellings decode as unknown values.
func TestUndocumentedMembersAndOldEnumValues(t *testing.T) {
	var trade models.UserTrade
	raw := []byte(`{"id":1,"trader":{"id":1,"name":"a"},"user":{"id":2,"name":"b"},"description":"x","completed_at":1,"expires_at":1,"modified_at":1,"items":[1]}`)
	if err := json.Unmarshal(raw, &trade); err != nil || string(trade.AdditionalProperties["items"]) != "[1]" {
		t.Fatalf("UserTrade items: %v %s", err, trade.AdditionalProperties["items"])
	}
	var boot models.UserCrimeDetailsBootlegging
	if err := json.Unmarshal([]byte(`{"online_store":{"earnings":1,"visits":1,"customers":1,"sales":1},"dvd_sales":{"action":1,"comedy":1,"drama":1,"fantasy":1,"horror":1,"romance":1,"thriller":1,"sci_fi":1,"total":1,"earnings":1},"dvds_copied":7}`), &boot); err != nil || boot.DvdsCopied != 7 {
		t.Fatalf("bootlegging: %+v %v", boot, err)
	}
	if v := models.FactionTerritoryWarsCategoryEnum("finsihed"); v.IsKnown() || !models.FactionTerritoryWarsCategoryEnumFinished.IsKnown() {
		t.Fatal("territory war category")
	}
}

func TestUnionDiscriminator(t *testing.T) {
	var r models.UserJobResponse
	for raw, want := range map[string]string{`{"job":null}`: "null", `{"job":{"type":"job","name":"Army","position":"Private"}}`: "UserJob"} {
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
		if r.Job.WhichName() != want || !r.Job.Matches(r.Job.Which()) {
			t.Fatalf("%s: %d %s", raw, r.Job.Which(), r.Job.WhichName())
		}
	}
	var empty models.UserJobResponseJob
	if empty.Which() != 0 || empty.WhichName() != "" {
		t.Fatal("empty union")
	}
}

func TestErrorCodeTableAndHelpers(t *testing.T) {
	if len(ErrorCodes()) != 34 || !CodeBackendError.IsKnown() || ErrorCode(99).IsKnown() || ErrorCode(99).Action() != ActionFail {
		t.Fatal("error code table")
	}
	if CodeIncorrectKey.String() != "incorrect_key(2)" || CodeIpBlocked.Action() != ActionFail || CodeDailyReadLimitReached.DisablesKey() != "until_utc_midnight" {
		t.Fatal("error code policy")
	}
	api := func(code ErrorCode) error { return &APIError{Code: int(code)} }
	cases := []struct {
		err                                     error
		retryable, key, rate, access, transient bool
	}{
		{api(CodeBackendError), true, false, false, false, true},
		{api(CodeTooManyRequests), true, false, true, false, false},
		{api(CodeIpBlocked), false, false, true, false, false}, // IP blocked: never retried
		{api(CodeIncorrectKey), false, true, false, false, false},
		{&NoUsableKeysError{Last: api(CodeIncorrectKey)}, false, true, false, false, false},
		{api(CodeAccessLevelTooLow), false, false, false, true, false},
		{&AccessError{Required: AccessLimited}, false, false, false, true, false},
		{&HTTPError{StatusCode: 503}, true, false, false, false, true},
		{&HTTPError{StatusCode: 429}, true, false, true, false, true},
		{&TransportError{Message: "x", Cause: context.DeadlineExceeded}, true, false, false, false, true},
		{api(CodeIncorrectId), false, false, false, false, false},
	}
	for i, tc := range cases {
		if IsRetryable(tc.err) != tc.retryable || IsKeyError(tc.err) != tc.key || IsRateLimit(tc.err) != tc.rate || IsAccessError(tc.err) != tc.access || IsTransient(tc.err) != tc.transient {
			t.Errorf("case %d %v", i, tc.err)
		}
	}
	if code, ok := Code(&NoUsableKeysError{Last: api(CodeIncorrectKey)}); !ok || code != CodeIncorrectKey {
		t.Fatal("Code through wrapper")
	}
}

func TestPerAttemptTimeoutUnwrapsToDeadlineExceeded(t *testing.T) {
	block := &torntest.Transport{Handler: func(r *http.Request) torntest.Response {
		<-r.Context().Done()
		return torntest.Response{Err: r.Context().Err()}
	}}
	c, _ := newMockClient(t, block, func(c *Config) { c.Timeout = 10 * time.Millisecond; c.Attempts = 1 })
	_, _, err := c.DoOperation(context.Background(), Operation{Path: "/user"}, nil, RequestOptions{})
	var tr *TransportError
	if !errors.As(err, &tr) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%T %v", err, err)
	}
}

// A "key" query parameter is never sent in the URL; it moves to the
// Authorization header for that request.
func TestKeyQueryParameterGoesToHeader(t *testing.T) {
	mock := torntest.NewTransport(torntest.JSON(200, `{"timestamp":1}`))
	c, _ := newMockClient(t, mock, nil)
	other := "OTHERKEY00000002"
	_, _, err := c.GetForumTimestamp(context.Background(), GetForumTimestampParams{}, RequestOptions{Query: map[string]any{"key": other}})
	if err != nil {
		t.Fatal(err)
	}
	req := mock.Requests()[0]
	if req.URL.Query().Has("key") || req.Header.Get("Authorization") != "ApiKey "+other {
		t.Fatalf("key placement: %s %q", req.URL, req.Header.Get("Authorization"))
	}
}

func TestCode8FailsWithoutRetryAndCode14DisablesUntilMidnight(t *testing.T) {
	mock := torntest.NewTransport(torntest.TornError(8, "IP block"), torntest.JSON(200, `{}`))
	c, _ := newMockClient(t, mock, func(c *Config) { c.APIKeys = []string{"KEYAAAAAAAAAAAA1", "KEYBBBBBBBBBBBB2"} })
	// An IP block is never retried, on any key.
	if _, _, err := c.DoOperation(context.Background(), Operation{Path: "/user"}, nil, RequestOptions{}); err == nil || len(mock.Requests()) != 1 {
		t.Fatalf("%v after %d sends", err, len(mock.Requests()))
	}
	mock = torntest.NewTransport(torntest.TornError(14, "daily"), torntest.JSON(200, `{}`))
	c, clock := newMockClient(t, mock, func(c *Config) { c.APIKeys = []string{"KEYAAAAAAAAAAAA1", "KEYBBBBBBBBBBBB2"} })
	if _, _, err := c.DoOperation(context.Background(), Operation{Path: "/user"}, nil, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	s := c.KeyStates()[0]
	u := clock.Now().UTC()
	if s.Status != KeyDisabled || !s.Until.Equal(time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)) || s.Reason != "daily_read_limit_reached(14)" {
		t.Fatalf("%+v", s)
	}
	clock.Advance(25 * time.Hour)
	if c.KeyStates()[0].Status != KeyHealthy {
		t.Fatal("code 14 key did not recover after midnight")
	}
}

func TestFullJitterStaysWithinBackoff(t *testing.T) {
	c, _ := newMockClient(t, torntest.NewTransport(), func(c *Config) { c.Jitter = JitterFull; c.Rand = func() float64 { return 0.999 } })
	for n, max := range map[int]time.Duration{1: 500 * time.Millisecond, 2: time.Second, 10: 30 * time.Second, 40: 30 * time.Second} {
		if d := c.backoff(n); d < 0 || d > max {
			t.Fatalf("attempt %d delay %v > %v", n, d, max)
		}
	}
	c.cfg.Rand = func() float64 { return 0 }
	if c.backoff(3) != 0 {
		t.Fatal("full jitter lower bound")
	}
}

func TestTypedPagerItemsAndPrev(t *testing.T) {
	page := func(ids []int, next, prev string) torntest.Response {
		news := []any{}
		for _, id := range ids {
			news = append(news, json.RawMessage(fmt.Sprintf(`{"id":"%d","text":"t","timestamp":%d}`, id, id)))
		}
		links := map[string]any{"next": nil, "prev": nil}
		if next != "" {
			links["next"] = next
		}
		if prev != "" {
			links["prev"] = prev
		}
		return torntest.JSON(200, map[string]any{"news": news, "_metadata": map[string]any{"links": links}})
	}
	mock := torntest.NewTransport(page([]int{1, 2}, "https://api.torn.com/v2/faction/news?to=2&key=LEAK", ""), page([]int{3}, "", "https://api.torn.com/v2/faction/news?from=3"))
	c, _ := newMockClient(t, mock, nil)
	pager := c.GetMyFactionNewsPager(GetMyFactionNewsParams{Cat: models.FactionNewsCategoryMain})
	ctx := context.Background()
	first, ok, err := pager.Next(ctx)
	if err != nil || !ok || first.Number != 1 || strings.Contains(first.Next, "LEAK") || first.Next != "https://api.torn.com/v2/faction/news?to=2" {
		t.Fatalf("%+v %v %v", first, ok, err)
	}
	second, ok, err := pager.Next(ctx)
	if err != nil || !ok || second.Number != 2 || second.Prev == "" {
		t.Fatalf("%v %v", ok, err)
	}
	if _, ok, _ := pager.Next(ctx); ok {
		t.Fatal("pager continued past the last page")
	}
	mock.Push(page([]int{1}, "", ""))
	if back, ok, err := pager.Prev(ctx); err != nil || !ok || back.Number != 3 {
		t.Fatalf("prev: %v %v", ok, err)
	}
	if mock.Requests()[1].URL.Query().Has("key") || mock.Requests()[2].URL.Query().Get("from") != "3" {
		t.Fatal("link query")
	}
	// Typed items across pages, honoring MaxItems.
	mock = torntest.NewTransport(page([]int{1, 2}, "https://api.torn.com/v2/faction/news?to=2", ""), page([]int{3, 4}, "", ""))
	c, _ = newMockClient(t, mock, nil)
	var ids []string
	for item, err := range c.GetMyFactionNewsItems(ctx, GetMyFactionNewsParams{Cat: models.FactionNewsCategoryMain}, PageOptions{MaxItems: 3}) {
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, item.ID)
	}
	if fmt.Sprint(ids) != "[1 2 3]" {
		t.Fatalf("items %v", ids)
	}
}

func TestHooksAndCacheAreRedactedAndSkipErrors(t *testing.T) {
	mock := torntest.NewTransport(torntest.TornError(17, "backend"), torntest.JSON(200, `{"timestamp":1}`), torntest.TornError(6, "bad id"), torntest.TornError(6, "bad id"))
	var events []string
	var payloads []RequestEvent
	record := func(kind string) func(RequestEvent) {
		return func(e RequestEvent) { events = append(events, kind); payloads = append(payloads, e) }
	}
	cache := NewMemoryCache(0, nil)
	c, clock := newMockClient(t, mock, func(c *Config) {
		c.Hooks = Hooks{OnRequest: record("request"), OnResponse: record("response"), OnRetry: record("retry"), OnError: record("error")}
		c.Cache = cache
	})
	cache.now = clock.Now
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, report, err := c.DoOperation(ctx, Operation{ID: "getTimestamp", Path: "/torn/timestamp"}, nil, RequestOptions{}); err != nil || i == 1 && !report.Calls[0].Cached {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if strings.Join(events, ",") != "request,retry,request,response" {
		t.Fatalf("events %v", events)
	}
	for _, e := range payloads {
		if strings.Contains(fmt.Sprintf("%+v", e), secretKey) || e.KeyHint != "***Y001" {
			t.Fatalf("hook leaked key: %+v", e)
		}
	}
	// Errors are never cached.
	for i := 0; i < 2; i++ {
		if _, _, err := c.DoOperation(ctx, Operation{Path: "/torn/x"}, nil, RequestOptions{}); err == nil {
			t.Fatal("error expected")
		}
	}
	mock.AssertSent(t, 4)
	clock.Advance(31 * time.Second)
	if _, ok := cache.Get(c.cacheKey("v2", "/torn/timestamp", nil, 0)); ok {
		t.Fatal("cache entry outlived its TTL")
	}
}

func TestSecretsNeverFormatted(t *testing.T) {
	mock := torntest.NewTransport(torntest.TornError(2, "Incorrect key "+secretKey))
	c, _ := newMockClient(t, mock, func(c *Config) { c.KeyAccess = map[string]AccessLevel{secretKey: AccessFull} })
	_, _, err := c.DoOperation(context.Background(), Operation{Path: "/user"}, nil, RequestOptions{})
	var none *NoUsableKeysError
	if !errors.As(err, &none) {
		t.Fatalf("%v", err)
	}
	decodeErr := c.newDecodeError("op", []byte(`{}`), errors.New("x "+secretKey), false)
	opts := RequestOptions{Query: map[string]any{"key": secretKey, "comment": "x"}}
	params := GetForumTimestampParams{}
	values := []any{err, c.cfg, &c.cfg, c, c.KeyStates(), c.KeyStates()[0], RequestEvent{KeyHint: redactKey(secretKey)}, decodeErr, opts, &opts, params, &params, []any{params, opts}}
	for _, s := range formatAll(values...) {
		if strings.Contains(s, secretKey) {
			t.Fatalf("secret in %q", s)
		}
	}
	// Redaction keeps the useful parts and still sends the key in the header.
	if !strings.Contains(fmt.Sprint(opts), "comment:x") || fmt.Sprint(params) != "GetForumTimestampParams{}" {
		t.Fatalf("%v / %v", opts, params)
	}
	if b, _ := json.Marshal(params); string(b) != `{}` {
		t.Fatalf("params JSON %s", b)
	}
}

func TestAccessLevelsAndKeyInfo(t *testing.T) {
	if !AccessFull.Satisfies(AccessLimited) || AccessPublic.Satisfies(AccessMinimal) || !AccessCustom.Satisfies(AccessFull) || AccessLevelFromKeyType("Limited Access") != AccessLimited {
		t.Fatal("access ordering")
	}
	if l, ok := SelectionAccessLevel("user", "travelinventory"); !ok || l != AccessLimited {
		t.Fatal(l)
	}
	if l, ok := OperationAccessLevel("getMyTravelInventory"); !ok || l != AccessLimited {
		t.Fatal(l)
	}
	info := func(owner int, typ string) torntest.Response {
		return torntest.JSON(200, fmt.Sprintf(`{"info":{"selections":{"company":[],"faction":[],"market":[],"property":[],"torn":[],"user":[],"racing":[],"forum":[],"key":[]},"access":{"level":1,"type":%q,"faction":false,"company":false,"sensitive_data":false,"legacy_permissions":false,"log":{"custom_permissions":false,"available":[]}},"user":{"id":%d,"faction_id":null,"company_id":null}}}`, typ, owner))
	}
	mock := torntest.NewTransport(info(7, "Public Only"), info(7, "Full Access"))
	c, _ := newMockClient(t, mock, func(c *Config) {
		c.APIKeys = []string{"KEYAAAAAAAAAAAA1", "KEYBBBBBBBBBBBB2"}
		c.DetectKeyOwners = true
		c.CheckAccess = true
	})
	infos, err := c.RefreshKeyInfo(context.Background())
	if err != nil || infos[0].Access != AccessPublic || infos[1].Access != AccessFull || infos[0].OwnerID != 7 {
		t.Fatalf("%+v %v", infos, err)
	}
	states := c.KeyStates()
	if states[0].Group != states[1].Group || states[0].Access != AccessPublic {
		t.Fatalf("owner grouping %+v", states)
	}
	if a := mock.Requests()[1].Header.Get("Authorization"); a != "ApiKey KEYBBBBBBBBBBBB2" {
		t.Fatal(a)
	}
	// CheckAccess skips the public key for a limited selection.
	mock.Push(torntest.JSON(200, `{"travelinventory":{"capacity":{"base":1,"special":0},"inventory":[]}}`))
	if _, err := c.RawSelections(context.Background(), "user", []string{"travelinventory"}, nil, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	if a := mock.Requests()[2].Header.Get("Authorization"); a != "ApiKey KEYBBBBBBBBBBBB2" {
		t.Fatal("check access chose an insufficient key")
	}
}

func TestV1CommentAndUnknownFiltersForwarded(t *testing.T) {
	mock := torntest.NewTransport(torntest.JSON(200, `{"weapons":[]}`))
	c, _ := newMockClient(t, mock, nil)
	if _, err := c.RawSelections(context.Background(), "faction", []string{"weapons"}, map[string]any{"comment": "bot", "newfilter": "x"}, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	q := mock.Requests()[0].URL.Query()
	if q.Get("comment") != "bot" || q.Get("newfilter") != "x" || q.Has("key") || mock.Requests()[0].Header.Get("Authorization") != "ApiKey "+secretKey {
		t.Fatal(q)
	}
}

func TestDecodeOperationAndRawGet(t *testing.T) {
	v, err := DecodeOperation("getMyTravelInventory", []byte(`{"travelinventory":{"capacity":{"base":1,"special":0},"inventory":[]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.(*GetMyTravelInventoryResponse); !ok {
		t.Fatalf("%T", v)
	}
	mock := torntest.NewTransport(torntest.JSON(200, `{"x":1}`))
	c, _ := newMockClient(t, mock, nil)
	if raw, _, err := c.Get(context.Background(), "/torn/future?cat=a&key=LEAK", nil, RequestOptions{}); err != nil || string(raw) != `{"x":1}` {
		t.Fatal(err)
	}
	r := mock.Requests()[0]
	if r.URL.Path != "/v2/torn/future" || r.URL.Query().Get("cat") != "a" || r.URL.Query().Has("key") || r.Header.Get("Authorization") != "ApiKey LEAK" {
		t.Fatal(r)
	}
}

const barsBody = `{"bars":{"energy":{"current":1,"maximum":150,"increment":5,"interval":600,"tick_time":10,"full_time":0},"nerve":{"current":1,"maximum":60,"increment":1,"interval":300,"tick_time":10,"full_time":0},"happy":{"current":1,"maximum":5000,"increment":5,"interval":900,"tick_time":10,"full_time":0},"life":{"current":1,"maximum":100,"increment":5,"interval":300,"tick_time":10,"full_time":0},"chain":null}}`

func keyInfoResponse(owner int, typ string) torntest.Response {
	return torntest.JSON(200, fmt.Sprintf(`{"info":{"selections":{"company":[],"faction":[],"market":[],"property":[],"torn":[],"user":[],"racing":[],"forum":[],"key":[]},"access":{"level":1,"type":%q,"faction":false,"company":false,"sensitive_data":false,"legacy_permissions":false,"log":{"custom_permissions":false,"available":[]}},"user":{"id":%d,"faction_id":null,"company_id":null}}}`, typ, owner))
}

// After a split each selection keeps its own result or error,
// on the same key, through RawSelections, FetchPair and Batch.
func TestSplitKeepsPerSelectionResults(t *testing.T) {
	script := func() []torntest.Response {
		return []torntest.Response{torntest.TornError(4, "Wrong fields"), torntest.TornError(7, "Incorrect ID-entity relation"), torntest.JSON(200, barsBody)}
	}
	two := func(c *Config) { c.APIKeys = []string{"KEYAAAAAAAAAAAA1", "KEYBBBBBBBBBBBB2"} }
	mock := torntest.NewTransport(script()...)
	c, _ := newMockClient(t, mock, two)
	ctx := context.Background()
	res, err := c.RawSelections(ctx, "user", []string{"basic", "bars"}, nil, RequestOptions{})
	if err != nil || len(res.Failures) != 1 || res.Failures[0].Selection != "basic" || ErrorKind(res.Failure("basic")) != KindAPI || res.Failure("bars") != nil {
		t.Fatalf("raw: %+v %v", res, err)
	}
	if code, _ := Code(res.Failure("basic")); code != CodeIncorrectIdEntityRelation {
		t.Fatalf("basic carries another selection's error: %v", res.Failure("basic"))
	}
	for _, r := range mock.Requests() {
		if r.Auth() != "KEYAAAAAAAAAAAA1" {
			t.Fatalf("split changed key: %s", r)
		}
	}
	if raw, ok := res.Field("bars"); !ok || !strings.Contains(string(raw), `"current":1`) {
		t.Fatalf("Field: %s", raw)
	}
	bars, err := DecodeField[struct{ Energy struct{ Current int64 } }](res, "bars")
	if err != nil || bars.Energy.Current != 1 {
		t.Fatalf("DecodeField: %+v %v", bars, err)
	}
	if _, err := DecodeField[map[string]any](res, "basic"); ErrorKind(err) != KindAPI {
		t.Fatalf("DecodeField of a failed selection: %v", err)
	}
	if b, _ := json.Marshal(res.Failures); !strings.Contains(string(b), `"kind":"api","code":7`) {
		t.Fatalf("failure JSON %s", b)
	}

	mock.Push(script()...)
	pair, err := FetchPair(ctx, c, UserSelections.Basic, UserSelections.Bars, nil, RequestOptions{})
	if pair.SecondErr != nil || pair.Second.Bars.Energy.Current != 1 || ErrorKind(pair.FirstErr) != KindAPI || err == nil || len(pair.Failures) != 1 {
		t.Fatalf("FetchPair: %+v %v", pair, err)
	}

	mock.Push(script()...)
	batch, basic := NewBatch(UserSelections.Basic)
	barsSlot := AddSelection(batch, UserSelections.Bars)
	if _, err := batch.Execute(ctx, c, nil, RequestOptions{}); err != nil {
		t.Fatalf("partial batch failed as a whole: %v", err)
	}
	if v, err := barsSlot.Value(); err != nil || v.Bars.Energy.Current != 1 {
		t.Fatalf("bars slot: %v", err)
	}
	if _, err := basic.Value(); ErrorKind(err) != KindAPI || len(batch.Failures()) != 1 || batch.Result().Failure("basic") == nil {
		t.Fatalf("basic slot: %v", err)
	}

	// Nothing succeeded: the call fails with the selections' errors.
	mock.Push(torntest.TornError(4, "Wrong fields"), torntest.TornError(7, "x"), torntest.TornError(9, "API disabled"))
	_, err = c.RawSelections(ctx, "user", []string{"basic", "bars"}, nil, RequestOptions{})
	if c7, c9 := errors.As(err, new(*APIError)), strings.Contains(fmt.Sprint(err), "API error 9"); !c7 || !c9 {
		t.Fatalf("all failed: %v", err)
	}
	mock.AssertSent(t, 12)
}

// Strict mode applies to batch slots, Call and pagers as well.
func TestStrictModeOnEveryCallPath(t *testing.T) {
	body := `{"profile":{"id":1,"name":"Test","level":10,"gender":"Futuregender","status":{"description":"Okay","details":null,"state":"Okay","color":"green","until":null}}}`
	mock := torntest.NewTransport(torntest.JSON(200, body), torntest.JSON(200, body))
	c, _ := newMockClient(t, mock, func(c *Config) { c.StrictDecoding = true })
	ctx := context.Background()
	batch, profile := NewBatch(UserSelections.Basic)
	if _, err := batch.Execute(ctx, c, nil, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	var d *DecodeError
	if _, err := profile.Value(); !errors.As(err, &d) || !d.Strict {
		t.Fatalf("batch slot strict: %v", err)
	}
	m, _ := MetadataForOperation("getMyBasicInformation")
	if _, _, err := Call[models.UserBasicResponse](ctx, c, Operation{ID: "getMyBasicInformation", Path: m.Path}, nil, RequestOptions{}); !errors.As(err, &d) || !d.Strict {
		t.Fatalf("Call strict: %v", err)
	}
	if _, err := c.DecodeOperation("getMyBasicInformation", []byte(body)); !errors.As(err, &d) || !d.Strict {
		t.Fatalf("DecodeOperation strict: %v", err)
	}
	if _, err := DecodeAs[models.UserBasicResponse](c, "UserBasicResponse", []byte(body)); !errors.As(err, &d) || !d.Strict {
		t.Fatalf("DecodeAs strict: %v", err)
	}
	if _, err := DecodeAs[models.UserBasicResponse](nil, "UserBasicResponse", []byte(body)); err != nil {
		t.Fatalf("DecodeAs tolerant: %v", err)
	}
}

// Every caller parameter is forwarded verbatim, including ones
// documented only on a sibling endpoint; a key moves to the header.
func TestPlannerForwardsEveryParameter(t *testing.T) {
	p, err := PlanSelections("user", []string{"profile", "bars"}, map[string]any{"cat": "Melee", "striptags": "false", "brandnew": 1, "key": "CALLERKEY0000009", "comment": "x"})
	if err != nil || len(p.Calls) != 1 {
		t.Fatal(p, err)
	}
	for _, k := range []string{"cat", "striptags", "brandnew", "key", "comment"} {
		if _, ok := p.Calls[0].Params[k]; !ok {
			t.Errorf("generic call dropped %s: %v", k, p.Calls[0].Params)
		}
	}
	p, err = PlanSelections("faction", []string{"ochistory"}, map[string]any{"crimeId": 5, "limit": 3, "sort": "DESC"})
	if err != nil || p.Calls[0].Params["limit"] != 3 || p.Calls[0].Params["sort"] != "DESC" {
		t.Fatalf("selection call: %+v %v", p, err)
	}
	if _, ok := p.Calls[0].Params["crimeId"]; ok {
		t.Fatalf("target id repeated as query: %v", p.Calls[0].Params)
	}
	mock := torntest.NewTransport(torntest.JSON(200, barsBody))
	c, _ := newMockClient(t, mock, nil)
	if _, err := c.RawSelections(context.Background(), "user", []string{"bars"}, map[string]any{"key": "CALLERKEY0000009", "newfilter": "a b"}, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	r := mock.Requests()[0]
	if r.URL.Query().Has("key") || r.Auth() != "CALLERKEY0000009" || r.URL.Query().Get("newfilter") != "a b" {
		t.Fatalf("request %s auth %s", r, r.Auth())
	}
}

// Owner detection runs before the first request; a failed lookup
// never fails the request and is retried later.
func TestKeyOwnerDetectionIsAutomatic(t *testing.T) {
	mock := torntest.NewTransport(keyInfoResponse(7, "Full Access"), torntest.TornError(17, "backend"), torntest.JSON(200, `{"timestamp":1}`))
	c, clock := newMockClient(t, mock, func(c *Config) {
		c.APIKeys = []string{"KEYAAAAAAAAAAAA1", "KEYBBBBBBBBBBBB2"}
		c.DetectKeyOwners = true
		c.Attempts = 1
	})
	ctx := context.Background()
	if _, _, err := c.DoOperation(ctx, Operation{ID: "getTornTimestamp", Path: "/torn/timestamp"}, nil, RequestOptions{}); err != nil {
		t.Fatalf("request failed because detection failed: %v", err)
	}
	reqs := mock.Requests()
	if len(reqs) != 3 || reqs[0].URL.Path != "/v2/key/info" || reqs[1].URL.Path != "/v2/key/info" || reqs[2].URL.Path != "/v2/torn/timestamp" {
		t.Fatalf("requests %v", reqs)
	}
	states := c.KeyStates()
	if states[0].OwnerID != 7 || states[0].Access != AccessFull || states[1].OwnerID != 0 || states[1].Index != 1 || states[0].Group == states[1].Group {
		t.Fatalf("states %+v", states)
	}
	// Within the retry window no new lookup is sent; after it, the failed key
	// is looked up again and joins its owner's group.
	mock.Push(torntest.JSON(200, `{"timestamp":2}`))
	if _, _, err := c.DoOperation(ctx, Operation{ID: "getTornTimestamp", Path: "/torn/timestamp"}, nil, RequestOptions{}); err != nil || len(mock.Requests()) != 4 {
		t.Fatalf("retry too early: %v %d", err, len(mock.Requests()))
	}
	clock.Advance(RateWindow)
	mock.Push(keyInfoResponse(7, "Limited Access"), torntest.JSON(200, `{"timestamp":3}`))
	if _, _, err := c.DoOperation(ctx, Operation{ID: "getTornTimestamp", Path: "/torn/timestamp"}, nil, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	states = c.KeyStates()
	if states[1].OwnerID != 7 || states[0].Group != states[1].Group || mock.Requests()[4].URL.Path != "/v2/key/info" {
		t.Fatalf("retried detection: %+v", states)
	}
	mock.Push(torntest.JSON(200, `{"timestamp":4}`))
	if _, _, err := c.DoOperation(ctx, Operation{ID: "getTornTimestamp", Path: "/torn/timestamp"}, nil, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	mock.AssertSent(t, 7)
}

// One client-wide IP budget across every key (default 5000 per window),
// a configurable window, and no proxy: HTTP(S)_PROXY is ignored.
func TestIPBudgetAndNoProxy(t *testing.T) {
	var sends []SendUsage
	mock := torntest.NewTransport()
	mock.Handler = func(*http.Request) torntest.Response { return torntest.JSON(200, `{"timestamp":1}`) }
	c, clock := newMockClient(t, mock, func(c *Config) {
		c.APIKeys = []string{"KEYAAAAAAAAAAAA1", "KEYBBBBBBBBBBBB2"}
		c.IPPerMinute = 2
		c.RateWindow = 10 * time.Second
		c.Observer = func(u SendUsage) { sends = append(sends, u) }
	})
	start := clock.Now()
	for i := 0; i < 3; i++ {
		if _, _, err := c.DoOperation(context.Background(), Operation{Path: "/torn/timestamp"}, nil, RequestOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(sends) != 3 || clock.Now().Sub(start) != 10*time.Second {
		t.Fatalf("%d sends after %v: both keys have budget, the shared IP budget does not", len(sends), clock.Now().Sub(start))
	}
	t.Setenv("HTTPS_PROXY", "http://proxyuser:proxypass@proxy.example:8080")
	t.Setenv("HTTP_PROXY", "http://proxyuser:proxypass@proxy.example:8080")
	dc, err := NewClient(Config{APIKeys: []string{secretKey}})
	if err != nil {
		t.Fatal(err)
	}
	if dc.cfg.IPPerMinute != DefaultIPPerMinute || DefaultIPPerMinute != 5000 {
		t.Fatalf("IP budget %d", dc.cfg.IPPerMinute)
	}
	tr, ok := dc.http[0].Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("the default transport must not use a proxy")
	}
}

// Cache entries are scoped to the sending key's owner; TTLs come
// from the spec on every call path.
func TestCacheIsOwnerScopedWithSpecTTLs(t *testing.T) {
	mock := torntest.NewTransport()
	n := 0
	mock.Handler = func(*http.Request) torntest.Response {
		n++
		return torntest.JSON(200, fmt.Sprintf(`{"timestamp":%d}`, n))
	}
	cache := NewMemoryCache(0, nil)
	c, clock := newMockClient(t, mock, func(c *Config) {
		c.APIKeys = []string{"KEYAAAAAAAAAAAA1", "KEYBBBBBBBBBBBB2"}
		c.Cache = cache
	})
	cache.now = clock.Now
	ctx := context.Background()
	get := func() (string, bool) {
		raw, report, err := c.DoOperation(ctx, Operation{ID: "getTornTimestamp", Path: "/torn/timestamp"}, nil, RequestOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw), report.Calls[0].Cached
	}
	// Key A fetches, key B (next in rotation, unknown owner) must not reuse it.
	if body, cached := get(); cached || body != `{"timestamp":1}` {
		t.Fatal(body)
	}
	if body, cached := get(); cached || body != `{"timestamp":2}` {
		t.Fatalf("response of key A served to key B: %s", body)
	}
	if body, cached := get(); !cached || body != `{"timestamp":1}` {
		t.Fatalf("key A cache miss: %s", body)
	}
	// Keys of the same owner share entries.
	c.mu.Lock()
	c.pool.keys[0].owner, c.pool.keys[1].owner = 9, 9
	c.mu.Unlock()
	get()
	if _, cached := get(); !cached {
		t.Fatal("same owner did not share the cache")
	}
	if DefaultCacheTTLSeconds != 29 || c.cfg.CacheTTL != 29*time.Second {
		t.Fatalf("default TTL %d %v", DefaultCacheTTLSeconds, c.cfg.CacheTTL)
	}
	if c.cacheTTL("getMyInventory", "/user/inventory", nil) != 15*time.Minute || c.cacheTTL("getMyFactionInventory", "/faction/inventory", nil) != 5*time.Minute {
		t.Fatal("exact operation TTL")
	}
	generic := genericCatalog["user"].ID
	if c.cacheTTL(generic, "/user", []string{"inventory", "networth"}) != 15*time.Minute || c.cacheTTL(generic, "/user", []string{"inventory", "bars"}) != 29*time.Second {
		t.Fatal("selection TTL")
	}
	ttls := 0
	for _, m := range operationMetadata {
		if m.CacheTTLSeconds > 0 {
			ttls++
		}
	}
	if ttls != 15 {
		t.Fatalf("%d operations with upstream cache metadata, want 15", ttls)
	}
}

// .env loading, process environment precedence, blanks, errors.
func TestConfigFromEnvAndDotEnv(t *testing.T) {
	for _, k := range []string{"TORN_API_KEYS", "TORN_API_KEY", "TORN_VALIDATION", "TORN_PROXY_URL", "TORN_MAX_ATTEMPTS", "TORN_USER_AGENT", "TORN_CACHE_TTL_SECS"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	env := filepath.Join(dir, ".env")
	write := func(s string) {
		if err := os.WriteFile(env, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("# comment\nexport TORN_API_KEYS=\"FILEKEY000000001, FILEKEY000000002\"\nTORN_VALIDATION=strict\nTORN_MAX_ATTEMPTS=3 # inline\nTORN_USER_AGENT='from file'\n")
	c, err := configFromEnv(env)
	if err != nil || len(c.APIKeys) != 2 || c.APIKeys[1] != "FILEKEY000000002" || !c.StrictDecoding || c.Attempts != 3 || c.UserAgent != "from file" {
		t.Fatalf("dotenv: %+v %v", c, err)
	}
	t.Setenv("TORN_MAX_ATTEMPTS", "5")
	t.Setenv("TORN_USER_AGENT", "   ") // blank: unset, .env applies
	if c, err = configFromEnv(env); err != nil || c.Attempts != 5 || c.UserAgent != "from file" {
		t.Fatalf("precedence: %+v %v", c, err)
	}
	write("TORN_API_KEY=FILEKEY000000001\nTORN_VALIDATION=sometimes\n")
	if _, err = configFromEnv(env); err == nil || !strings.Contains(err.Error(), "TORN_VALIDATION") {
		t.Fatalf("invalid value: %v", err)
	}
	if c.Cache != nil {
		t.Fatal("cache enabled without its variable")
	}
	write("TORN_API_KEY=FILEKEY000000001\nTORN_PROXY_URL=http://u:p@proxy.example:3128\nTORN_CACHE_TTL_SECS=45\n")
	if c, err = configFromEnv(env); err != nil || c.Cache == nil || c.CacheTTL != 45*time.Second || strings.Contains(fmt.Sprint(c), "proxy") {
		t.Fatalf("cache (TORN_PROXY_URL is ignored): %v %v", c, err)
	}
	if client, err := NewClient(c); err != nil || client.cfg.Cache == nil || client.http[0].Transport == nil {
		t.Fatalf("client from proxy/cache env: %v", err)
	}
	t.Setenv("TORN_CACHE_TTL_SECS", "  ")
	if c, err = configFromEnv(env); err != nil || c.CacheTTL != 45*time.Second {
		t.Fatalf("blank process value must fall back to .env: %v", err)
	}
	for _, bad := range []string{"0", "-3", "soon"} {
		t.Setenv("TORN_CACHE_TTL_SECS", bad)
		if _, err = configFromEnv(env); err == nil || !strings.Contains(err.Error(), "TORN_CACHE_TTL_SECS") {
			t.Fatalf("invalid cache TTL %q: %v", bad, err)
		}
	}
	t.Setenv("TORN_CACHE_TTL_SECS", "")
	write("TORN_API_KEY=   \n")
	if _, err = configFromEnv(env); err == nil || !strings.Contains(err.Error(), "TORN_API_KEY") {
		t.Fatalf("no keys: %v", err)
	}
	write("TORN_API_KEYS= , ,\n")
	if _, err = configFromEnv(env); err == nil || !strings.Contains(err.Error(), "TORN_API_KEYS") {
		t.Fatalf("empty list: %v", err)
	}
	write("not a pair\n")
	if _, err = configFromEnv(env); err == nil {
		t.Fatal("malformed .env accepted")
	}
	t.Setenv("TORN_API_KEY", "PROCESSKEY000001")
	if c, err = configFromEnv(filepath.Join(dir, "absent.env")); err != nil || c.APIKeys[0] != "PROCESSKEY000001" || c.StrictDecoding {
		t.Fatalf("no .env: %+v %v", c, err)
	}
}

// Every error exposes its kind name.
func TestErrorKinds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mock := torntest.NewTransport()
	c, _ := newMockClient(t, mock, nil)
	_, _, err := c.DoOperation(ctx, Operation{Path: "/torn/timestamp"}, nil, RequestOptions{})
	var ce *CancelledError
	if !errors.As(err, &ce) || ce.Kind() != KindCancelled || !errors.Is(err, context.Canceled) || ErrorKind(err) != "cancelled" {
		t.Fatalf("cancelled: %v", err)
	}
	dctx, dcancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer dcancel()
	_, _, err = c.DoOperation(dctx, Operation{Path: "/torn/timestamp"}, nil, RequestOptions{})
	if ErrorKind(err) != KindTimeout || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
	for err, want := range map[error]string{
		&APIError{Code: 2}:                     "api",
		&HTTPError{StatusCode: 502}:            "http",
		&TransportError{Message: "x"}:          "transport",
		&DecodeError{}:                         "decode",
		&ValidationError{Message: "x"}:         "validation",
		&AccessError{}:                         "validation",
		&NoUsableKeysError{}:                   "no_usable_keys",
		fmt.Errorf("w: %w", &APIError{}):       "api",
		errors.New("foreign"):                  "",
		context.DeadlineExceeded:               "timeout",
		&CancelledError{Err: context.Canceled}: "cancelled",
	} {
		if got := ErrorKind(err); got != want {
			t.Errorf("%T: %q want %q", err, got, want)
		}
		if k, ok := err.(interface{ Kind() string }); ok && k.Kind() != want {
			t.Errorf("%T.Kind() %q want %q", err, k.Kind(), want)
		}
	}
}

// Hook payloads carry a 1-based attempt and the error code and kind.
func TestHookPayloadsCarryCodes(t *testing.T) {
	mock := torntest.NewTransport(torntest.TornError(17, "backend"), torntest.TornError(17, "backend"))
	var events []RequestEvent
	c, _ := newMockClient(t, mock, func(c *Config) {
		c.Attempts = 2
		rec := func(e RequestEvent) { events = append(events, e) }
		c.Hooks = Hooks{OnRequest: rec, OnRetry: rec, OnError: rec}
	})
	if _, _, err := c.DoOperation(context.Background(), Operation{Path: "/torn/timestamp"}, nil, RequestOptions{}); err == nil {
		t.Fatal("error expected")
	}
	want := []string{"1/0/", "1/17/api", "2/0/", "2/17/api"}
	for i, e := range events {
		if got := fmt.Sprintf("%d/%d/%s", e.Attempt, e.Code, e.Kind); i >= len(want) || got != want[i] {
			t.Fatalf("event %d: %s (%v)", i, got, want)
		}
	}
}

// Retry-After as seconds or HTTP-date, from any response.
func TestRetryAfterFromAnyResponse(t *testing.T) {
	mock := torntest.NewTransport()
	c, clock := newMockClient(t, mock, nil)
	date := clock.Now().Add(9 * time.Second).UTC().Format(http.TimeFormat)
	mock.Push(torntest.JSON(503, `{}`).WithHeader("Retry-After", date), torntest.TornError(17, "backend").WithHeader("Retry-After", "4"), torntest.JSON(200, `{"timestamp":1}`))
	if _, _, err := c.DoOperation(context.Background(), Operation{Path: "/torn/timestamp"}, nil, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	if s := clock.Sleeps(); len(s) != 2 || s[0] != 9*time.Second || s[1] != 4*time.Second {
		t.Fatalf("sleeps %v", s)
	}
}

// Access lookup by operation id and path, and the required access
// of a selection set.
func TestAccessLookup(t *testing.T) {
	op, ok := OperationForPath("/user/123/profile")
	if !ok || op.ID != "getUserProfile" || op.AccessLevel != AccessPublic || op.Stability == "" {
		t.Fatalf("%+v", op)
	}
	if op, ok = OperationForPath("https://api.torn.com/v2/user/profile?striptags=true"); !ok || op.ID != "getMyProfile" {
		t.Fatalf("%+v", op)
	}
	if op, ok = OperationForPath("/user/attacks"); !ok || !op.Paginated || op.ID != "getMyAttacks" {
		t.Fatalf("%+v", op)
	}
	if _, ok = OperationForPath("/nothing/here"); ok {
		t.Fatal("unknown path matched")
	}
	if op, ok = LookupOperation("getTornRankedWarTemplates"); !ok || op.Path != "/torn/rankedwartemplates" {
		t.Fatalf("%+v", op)
	}
	if level, ok := RequiredAccess("user", []string{"profile", "travelinventory", "brandnewselection"}); !ok || level != AccessLimited {
		t.Fatalf("required %s", level)
	}
	if _, ok := RequiredAccess("user", []string{"brandnewselection"}); ok {
		t.Fatal("unknown selection has a level")
	}
}

// Typed resource facades take generated options structs; every
// capability helper (214) is reachable through them.
func TestTypedResourceFacades(t *testing.T) {
	mock := torntest.NewTransport(torntest.JSON(200, barsBody), torntest.JSON(200, barsBody))
	c, _ := newMockClient(t, mock, nil)
	limit, comment := int64(5), "probe"
	o := UserOptions{ID: 7, Limit: &limit, Comment: &comment, Stat: []string{"a", "b"}, Extra: map[string]any{"newfilter": "x"}}
	p := o.Params()
	if p["id"] != 7 || p["limit"] != int64(5) || p["comment"] != "probe" || p["newfilter"] != "x" || len(p) != 5 {
		t.Fatalf("params %v", p)
	}
	bars, _, err := c.User().Bars(context.Background(), UserOptions{Comment: &comment})
	if err != nil || bars.Bars.Energy.Current != 1 {
		t.Fatal(err)
	}
	if q := mock.Requests()[0].URL.Query(); q.Get("selections") != "bars" || q.Get("comment") != "probe" {
		t.Fatalf("query %v", q)
	}
	if _, err := c.User().Raw(context.Background(), []string{"bars"}, UserOptions{}); err != nil {
		t.Fatal(err)
	}
	// The 214 capability helpers plus two compatibility helpers:
	// company.detailed and torn.stock.
	extra := map[string]bool{"CompanyAPI.Detailed": true, "TornAPI.Stock": true}
	count, extras := 0, 0
	for _, api := range []any{c.User(), c.Faction(), c.Company(), c.Market(), c.Torn(), c.Racing(), c.Forum(), c.Property(), c.Key()} {
		typ := reflect.TypeOf(api)
		for i := 0; i < typ.NumMethod(); i++ {
			switch {
			case typ.Method(i).Name == "Raw":
			case extra[typ.Name()+"."+typ.Method(i).Name]:
				extras++
			default:
				count++
			}
		}
	}
	if count != CapabilityHelperCount() || count != 214 || extras != len(extra) {
		t.Fatalf("facade methods %d (+%d compatibility), capability helpers %d", count, extras, CapabilityHelperCount())
	}
}

// Absent and null members round-trip through generated models.
func TestOptionalAbsentAndNullRoundTrip(t *testing.T) {
	var status models.UserStatus
	for _, in := range []string{
		`{"description":"Okay","details":null,"state":"Okay","color":"green","until":null,"plane_image_type":null}`,
		`{"description":"Okay","details":null,"state":"Okay","color":"green","until":null}`,
	} {
		if err := json.Unmarshal([]byte(in), &status); err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(status)
		if !jsonEqual(out, []byte(in)) {
			t.Fatalf("round trip %s -> %s", in, out)
		}
	}
	if (models.Optional[int64]{}).IsZero() != true || models.Some(int64(0)).IsZero() || models.Null[int64]().IsZero() {
		t.Fatal("IsZero")
	}
}

// company().Detailed and torn().Stock exist on the resource facades.
func TestFacadeCompatibilityHelpers(t *testing.T) {
	mock := torntest.NewTransport(
		torntest.JSON(200, `{"stocks":{"id":7,"acronym":"TCT","name":"Torn City Times","current_price":1.5}}`),
	)
	c, _ := newMockClient(t, mock, nil)
	ctx := context.Background()
	id := int64(7)
	if _, _, err := c.Torn().Stock(ctx, TornOptions{StockId: &id}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Torn().Stock(ctx, TornOptions{}); err == nil {
		t.Fatal("stock without an id accepted")
	}
	_ = c.Company().Detailed
}

// The getWarfare item iterator is typed: each item carries its page's
// variant (the warfare category) and decodes with AsVariantN.
func TestGetWarfareItemsAreTyped(t *testing.T) {
	mock := torntest.NewTransport(torntest.JSON(200, `{"warfare":[{"id":5,"start":1,"end":null,"aggressor":{"id":1,"name":"A","score":1,"chain":0},"defender":{"id":2,"name":"B","score":1,"chain":0}}],"_metadata":{"links":{"next":null,"prev":null}}}`))
	c, _ := newMockClient(t, mock, nil)
	n := 0
	for item, err := range c.GetWarfareItems(context.Background(), GetWarfareParams{Cat: "raid"}) {
		if err != nil {
			t.Fatal(err)
		}
		n++
		if !item.IsKnown() {
			t.Fatalf("variant %d raw %s", item.Variant, item.RawJSON())
		}
		if _, err := item.AsVariant1(); err == nil && item.Variant != 1 {
			t.Fatal("AsVariant1 decoded an item of another variant")
		}
	}
	if n != 1 {
		t.Fatalf("%d items", n)
	}
}

// A multi-selection generic response decodes into one envelope with an
// optional typed field per selection, not one union branch.
func TestGenericOperationsDecodeIntoMergedEnvelope(t *testing.T) {
	mock := torntest.NewTransport(torntest.JSON(200, `{"timestamp":7,"bars":{"energy":{"current":1,"maximum":150,"increment":5,"interval":600,"tick_time":10,"full_time":100},"nerve":{"current":1,"maximum":60,"increment":1,"interval":300,"tick_time":10,"full_time":100},"happy":{"current":1,"maximum":5000,"increment":5,"interval":900,"tick_time":10,"full_time":100},"life":{"current":1,"maximum":100,"increment":5,"interval":300,"tick_time":10,"full_time":100},"chain":null}}`))
	c, _ := newMockClient(t, mock, nil)
	out, _, err := c.GetUserGeneric(context.Background(), GetUserGenericParams{})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Timestamp.Present || out.Timestamp.Value != 7 || !out.Bars.Present || out.Bars.Value.Energy.Maximum != 150 || out.Profile.Present {
		t.Fatalf("merged envelope %+v", out)
	}
}
