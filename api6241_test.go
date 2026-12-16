package torn

// Torn API 6.24.1: forum search, sortby, opt-in HTTP status codes, key-log
// fields, reward uids and the January 1, 2027 shapes.

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/swervelord/Torn-Go-SDK/models"
	"github.com/swervelord/Torn-Go-SDK/torntest"
)

const forumNext = "https://api.torn.com/v2/forum/search?name=%2Bxanax%20-sell%20%22buy%20now%22&filters=titles&stripTags=false&cursor=abc%3D%3D&limit=20"

func forumPost(id int) map[string]any {
	return map[string]any{"id": id, "thread_id": 7, "author": map[string]any{"id": 1, "username": "Tester", "karma": 3}, "is_legacy": false, "is_topic": false, "is_edited": false, "is_pinned": false, "created_time": 1765000000, "edited_by": nil, "has_quote": false, "quoted_post_id": nil, "content": "hi", "likes": 0, "dislikes": 0, "thread_title": "Thread", "forum_id": 2}
}

func forumPage(next any, ids ...int) torntest.Response {
	posts := []any{}
	for _, id := range ids {
		posts = append(posts, forumPost(id))
	}
	return torntest.JSON(200, map[string]any{"search": posts, "_metadata": map[string]any{"links": map[string]any{"next": next, "prev": nil}, "total": 23}})
}

func TestForumSearchContract(t *testing.T) {
	if op, ok := LookupOperation("searchForumPosts"); !ok || op.Path != "/forum/search" || op.AccessLevel != AccessPublic {
		t.Fatalf("operation %+v", op)
	}
	plan, err := PlanSelections("forum", []string{"categories", "search", "lookup"}, map[string]any{"name": "+a"})
	if err != nil {
		t.Fatal(err)
	}
	search := 0
	for _, call := range plan.Calls {
		for _, s := range call.Selections {
			if s == "search" {
				search++
				if call.Operation.Path != "/forum/search" || len(call.Selections) != 1 {
					t.Fatalf("search not isolated: %+v", call)
				}
			}
		}
	}
	if search != 1 {
		t.Fatalf("search calls %d", search)
	}
}

func TestForumSearchEncodingDecodingAndPager(t *testing.T) {
	mock := torntest.NewTransport(forumPage(forumNext, 1, 2), forumPage(nil, 3))
	c, _ := newMockClient(t, mock, func(cfg *Config) { cfg.StrictDecoding = true })
	name, titles := `+xanax -sell "buy now"`, models.SearchForumPostsParamFiltersTitles
	var ids []int64
	for post, err := range c.SearchForumPostsItems(context.Background(), SearchForumPostsParams{Name: &name, Filters: &titles}) {
		if err != nil {
			t.Fatal(err)
		}
		if post.ThreadTitle != "Thread" || post.ForumId != 2 || post.Author.Username != "Tester" {
			t.Fatalf("post %+v", post)
		}
		ids = append(ids, int64(post.ID))
	}
	reqs := mock.Requests()
	if len(ids) != 3 || len(reqs) != 2 {
		t.Fatalf("ids %v requests %d", ids, len(reqs))
	}
	first, second := reqs[0].URL, reqs[1].URL
	if first.Path != "/v2/forum/search" || !strings.Contains(first.RawQuery, "name=%2Bxanax") || first.Query().Get("name") != name {
		t.Fatalf("first %s", first)
	}
	q := second.Query()
	if q.Get("cursor") != "abc==" || q.Get("stripTags") != "false" || q.Get("filters") != "titles" || q.Get("name") != name || q.Has("key") {
		t.Fatalf("second %s", second)
	}
}

func TestForumSearchForeignLinkRefused(t *testing.T) {
	mock := torntest.NewTransport(forumPage("https://evil.example/v2/forum/search?cursor=x", 1))
	c, _ := newMockClient(t, mock, nil)
	var last error
	for _, err := range c.SearchForumPostsItems(context.Background(), SearchForumPostsParams{}) {
		last = err
	}
	if last == nil || len(mock.Requests()) != 1 {
		t.Fatalf("foreign link followed: %v", last)
	}
}

var sortbyOperations = []string{"getMyAttacks", "getMyAttacksSimplified", "getMyRevives", "getMyRevivesSimplified", "getMyFactionAttacks", "getMyFactionAttacksSimplified", "getMyFactionRevives", "getMyFactionRevivesSimplified", "getMyFactionOrganizedCrimes", "getFactionGeneric"}

func TestSortbyOnEveryDedicatedPath(t *testing.T) {
	params := []any{GetMyAttacksParams{}, GetMyAttacksSimplifiedParams{}, GetMyRevivesParams{}, GetMyRevivesSimplifiedParams{}, GetMyFactionAttacksParams{}, GetMyFactionAttacksSimplifiedParams{}, GetMyFactionRevivesParams{}, GetMyFactionRevivesSimplifiedParams{}, GetMyFactionOrganizedCrimesParams{}, GetFactionGenericParams{}}
	for i, p := range params {
		if _, ok := reflect.TypeOf(p).FieldByName("Sortby"); !ok {
			t.Errorf("%s (%T) has no Sortby", sortbyOperations[i], p)
		}
	}
	if op, _ := LookupOperation("getMyRevivesSimplified"); op.Path != "/user/revivesFull" {
		t.Fatal("revivesFull path changed")
	}
}

func TestSortbyIDBoundsDefaultsAndDeprecatedFilters(t *testing.T) {
	empty := map[string]any{"attacks": []any{}, "_metadata": map[string]any{"links": map[string]any{"next": nil, "prev": nil}}}
	mock := torntest.NewTransport(torntest.JSON(200, empty), torntest.JSON(200, empty), torntest.JSON(200, empty))
	c, _ := newMockClient(t, mock, nil)
	ctx := context.Background()
	byID, asc := models.GetMyAttacksParamSortbyID, models.GetMyAttacksParamSortASC
	from, to := int64(1000), int64(2000)
	filters := []models.ApiFiltersAttacksRevivesEnum{"incoming", "idFilter"}
	for _, p := range []GetMyAttacksParams{{Sortby: &byID, From: &from, To: &to, Sort: &asc}, {}, {Filters: &filters}} {
		if _, _, err := c.GetMyAttacks(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	r := mock.Requests()
	if q := r[0].URL.Query(); q.Get("sortby") != "id" || q.Get("from") != "1000" || q.Get("to") != "2000" || q.Get("sort") != "ASC" {
		t.Fatalf("id mode %s", r[0].URL)
	}
	if r[1].URL.Query().Has("sortby") {
		t.Fatal("default must leave sortby unset (timestamp)")
	}
	if r[2].URL.Query().Get("filters") != "incoming,idFilter" {
		t.Fatalf("filters %s", r[2].URL)
	}
}

func TestPagerKeepsServerIDBounds(t *testing.T) {
	link := "https://api.torn.com/v2/user/attacks?limit=2&sortby=id&to=123455&filters=outgoing"
	page := func(next any) torntest.Response {
		return torntest.JSON(200, map[string]any{"attacks": []any{}, "_metadata": map[string]any{"links": map[string]any{"next": next, "prev": nil}}})
	}
	mock := torntest.NewTransport(page(link), page(nil))
	c, _ := newMockClient(t, mock, nil)
	byID := models.GetMyAttacksParamSortbyID
	pager := c.GetMyAttacksPager(GetMyAttacksParams{Sortby: &byID}, PageOptions{})
	for {
		_, ok, err := pager.Next(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
	}
	if q := mock.Requests()[1].URL.Query(); q.Get("sortby") != "id" || q.Get("to") != "123455" || q.Get("filters") != "outgoing" {
		t.Fatalf("second %s", mock.Requests()[1].URL)
	}
}

func TestHTTPStatusCodesHeaderIsOptInAndV2Only(t *testing.T) {
	ok := torntest.JSON(200, map[string]any{"ok": 1})
	mock := torntest.NewTransport(ok)
	c, _ := newMockClient(t, mock, nil)
	_, _, _ = c.Get(context.Background(), "/user/basic", nil, RequestOptions{})
	if mock.Requests()[0].Header.Get("X-Http-Status-Codes") != "" {
		t.Fatal("header sent without opt-in")
	}
	mock = torntest.NewTransport(torntest.JSON(500, map[string]any{"error": map[string]any{"code": 17, "error": "backend"}}), ok, ok)
	c, _ = newMockClient(t, mock, func(cfg *Config) { cfg.HTTPStatusCodes = true })
	if _, _, err := c.Get(context.Background(), "/user/basic", nil, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanV1Selections("user", []string{"perks"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Execute(context.Background(), plan, RequestOptions{})
	r := mock.Requests()
	if r[0].Header.Get("X-Http-Status-Codes") != "true" || r[1].Header.Get("X-Http-Status-Codes") != "true" {
		t.Fatal("header missing on v2 send or retry")
	}
	if r[2].Header.Get("X-Http-Status-Codes") != "" {
		t.Fatal("header sent to v1")
	}
}

func failWith(t *testing.T, resp torntest.Response) error {
	t.Helper()
	mock := torntest.NewTransport(resp, resp, resp, resp, resp, resp)
	c, _ := newMockClient(t, mock, func(cfg *Config) { cfg.HTTPStatusCodes = true; cfg.Attempts = 1 })
	_, _, err := c.Get(context.Background(), "/faction/crimes", nil, RequestOptions{})
	if err == nil {
		t.Fatal("want error")
	}
	return err
}

func envelope(status, code int) torntest.Response {
	return torntest.JSON(status, map[string]any{"error": map[string]any{"code": code, "error": "x"}})
}

func TestErrorEnvelopeOnAnyStatus(t *testing.T) {
	for _, status := range []int{200, 403} {
		var api *APIError
		if err := failWith(t, envelope(status, 7)); !errors.As(err, &api) || api.Code != 7 || api.StatusCode != status {
			t.Fatalf("status %d: %v", status, err)
		}
	}
	if err := failWith(t, envelope(403, 2)); !IsKeyError(err) {
		t.Fatalf("code 2 not a key error: %v", err)
	}
	if err := failWith(t, envelope(400, 4)); IsKeyError(err) {
		t.Fatalf("code 4 is not a key error: %v", err)
	}
	withAfter := envelope(429, 5)
	withAfter.Header = http.Header{"Retry-After": []string{"3"}}
	for _, resp := range []torntest.Response{withAfter, envelope(429, 5)} {
		if code, _ := Code(failWith(t, resp)); code != 5 {
			t.Fatalf("429/code 5 decoded as %v", code)
		}
	}
	var httpErr *HTTPError
	if err := failWith(t, torntest.Response{Status: 429}); !errors.As(err, &httpErr) || !IsRateLimit(err) {
		t.Fatalf("bare 429: %v", err)
	}
	if err := failWith(t, envelope(403, 8)); IsRetryable(err) {
		t.Fatalf("code 8 retried: %v", err)
	} else if code, _ := Code(err); code != 8 {
		t.Fatalf("code 8: %v", err)
	}
	if err := failWith(t, torntest.Response{Status: 403, Body: []byte("<html>Forbidden</html>")}); !errors.As(err, &httpErr) || httpErr.StatusCode != 403 {
		t.Fatalf("generic 403: %v", err)
	}
	var api *APIError
	if err := failWith(t, envelope(503, 17)); !errors.As(err, &api) || api.StatusCode != 503 || !IsRetryable(err) {
		t.Fatalf("JSON 5xx: %v", err)
	}
	if err := failWith(t, torntest.Response{Status: 502, Body: []byte("Bad gateway")}); !errors.As(err, &httpErr) || !IsRetryable(err) {
		t.Fatalf("gateway: %v", err)
	}
}

func TestKeyLogRewardUidsAndJanuaryShapes(t *testing.T) {
	modern := `{"log":[{"timestamp":1765400000,"type":"user","selections":"basic","id":null,"comment":null,"ip":"203.0.113.9","parameters":[{"name":"stripTags","value":"false"}],"is_cached":true}]}`
	old := `{"log":[{"timestamp":1700000000,"type":"user","selections":"basic","id":3,"ip":"203.0.113.9"}]}`
	if err := models.ValidateStrict("KeyLogResponse", []byte(modern)); err != nil {
		t.Fatal(err)
	}
	var log models.KeyLogResponse
	if err := log.UnmarshalJSON([]byte(modern)); err != nil || !log.Log[0].IsCached.Value || string(log.Log[0].Parameters.Value[0].Value.RawJSON()) != `"false"` {
		t.Fatalf("modern %v %+v", err, log)
	}
	if err := models.Validate("KeyLogResponse", []byte(old)); err != nil {
		t.Fatalf("stored row rejected: %v", err)
	}
	if err := models.ValidateStrict("KeyLogResponse", []byte(old)); err == nil || !strings.Contains(err.Error(), "is_cached") {
		t.Fatalf("strict must report is_cached: %v", err)
	}
	for _, sample := range []string{`{"id":206,"quantity":2,"uids":[1,2]}`, `{"id":206,"quantity":0,"uids":[]}`} {
		if err := models.ValidateStrict("FactionCrimeRewardItem", []byte(sample)); err != nil {
			t.Fatal(err)
		}
	}
	if err := models.Validate("FactionCrimeRewardItem", []byte(`{"id":206,"quantity":1}`)); err != nil {
		t.Fatal(err)
	}
	for _, chain := range []string{"0", "null"} {
		if err := models.Validate("Attack", []byte(`{"id":1,"code":"x","started":1,"ended":2,"attacker":null,"defender":{"id":2,"name":"B","level":1,"faction":null},"result":"Lost","respect_gain":0,"respect_loss":0,"chain":`+chain+`,"is_interrupted":false,"is_stealthed":false,"is_raid":false,"is_ranked_war":false,"is_territory_war":false,"modifiers":{"fair_fight":1,"war":1,"retaliation":1,"group":1,"overseas":1,"chain":1,"warlord":1},"finishing_hit_effects":[],"territory_war_id":null}`)); err != nil {
			t.Fatalf("chain %s: %v", chain, err)
		}
	}
	current := `"messages":1,"mails_faction":1,"mails_total":1,"chats":1,"articles":1,"article_views":1,"article_reads":1,"events":1,"total_events":1,"forum_posts":1,"forum_threads":1,"forum_likes":1,"forum_dislikes":1,"total_messages":1,"classified_ads_placed":1,"personals_placed":1`
	for _, shape := range []string{current + `,"mails_friends":1,"mails_coworkers":1,"mails_spouses":1`, current} {
		err := models.Validate("TornCityStatsResponse", []byte(`{"stats":{"communication":{`+shape+`}}}`))
		if err != nil && strings.Contains(err.Error(), "communication.") {
			t.Fatalf("communication: %v", err)
		}
	}
}
