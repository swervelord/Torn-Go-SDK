package torn_test

// Pagers: generic operations, nested-list item iterators, backward
// iteration, parameter validation and deterministic raw items.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	torn "github.com/swervelord/Torn-Go-SDK"
	"github.com/swervelord/Torn-Go-SDK/models"
)

// pagedServer serves body for the first request and, for a request carrying
// offset=1, the same body without links.
func pagedServer(t *testing.T, srvURL *string, body func(page int, next, prev string) any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := 0
		if r.URL.Query().Get("offset") == "1" {
			page = 1
		}
		next, prev := "", ""
		if page == 0 {
			next = *srvURL + r.URL.Path + "?offset=1&key=LEAKED0000000001"
		} else {
			prev = *srvURL + r.URL.Path + "?offset=0"
		}
		_ = json.NewEncoder(w).Encode(body(page, next, prev))
	}))
	*srvURL = srv.URL
	return srv
}

func links(next, prev string) map[string]any {
	l := map[string]any{"next": nil, "prev": nil}
	if next != "" {
		l["next"] = next
	}
	if prev != "" {
		l["prev"] = prev
	}
	return map[string]any{"links": l, "total": 2}
}

func TestPagerInventoryAndListFields(t *testing.T) {
	paginated, generic := 0, 0
	for _, op := range torn.Operations {
		m, _ := torn.MetadataForOperation(op.ID)
		field, ok := torn.ListField(op.ID)
		if m.Paginated != ok {
			t.Errorf("%s: paginated %v, list field %v", op.ID, m.Paginated, ok)
		}
		if !m.Paginated {
			continue
		}
		paginated++
		if strings.HasSuffix(op.ID, "Generic") {
			generic++
			if field != "" {
				t.Errorf("%s generic list %q", op.ID, field)
			}
		} else if field == "" {
			t.Errorf("%s has no list field", op.ID)
		}
	}
	if paginated != 71 || generic != 7 {
		t.Fatalf("paginated %d (generic %d), want 71 (7)", paginated, generic)
	}
	for id, want := range map[string]string{"getTornAttackLog": "attacklog.log", "getMarketItemMarketItem": "itemmarket.listings", "getMarketProperties": "properties.listings", "getMarketPropertiesRental": "rentals.listings", "getWarfare": "warfare", "getMyAttacks": "attacks", "getMyBazaar": "bazaar.items"} {
		if got, _ := torn.ListField(id); got != want {
			t.Errorf("%s list %q want %q", id, got, want)
		}
	}
}

func TestNestedItemIteratorsAndBackward(t *testing.T) {
	doc := loadContract(t, "6.22.0")
	sample := func(schema string) map[string]any {
		return contractSample(doc.Components.Schemas[schema], doc.Components.Schemas, 1, 0).(map[string]any)
	}
	var base string
	srv := pagedServer(t, &base, func(page int, next, prev string) any {
		return map[string]any{"attacklog": map[string]any{"log": []any{sample("AttackLog")}, "summary": []any{}}, "_metadata": links(next, prev)}
	})
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n := 0
	for item, err := range c.GetTornAttackLogItems(ctx, torn.GetTornAttackLogParams{Log: "abc"}) {
		if err != nil {
			t.Fatal(err)
		}
		var _ models.AttackLog = item
		n++
	}
	if n != 2 {
		t.Fatalf("attack log items %d", n)
	}
	// Backward: the first page, then prev links (the server's page 1 links
	// back to page 0 via prev).
	pager := c.GetTornAttackLogPager(torn.GetTornAttackLogParams{Log: "abc", Offset: ptr(int64(1))}, torn.PageOptions{Backward: true})
	pages := 0
	for page, err := range pager.All(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		pages++
		if pages == 2 && page.Next == "" {
			t.Fatal("prev did not reach the first page")
		}
	}
	if pages != 2 {
		t.Fatalf("backward pages %d", pages)
	}
	// Parameters are validated before the first request: log is required.
	for _, err := range c.GetTornAttackLogItems(ctx, torn.GetTornAttackLogParams{}) {
		if !errors.Is(err, torn.ErrValidation) {
			t.Fatalf("pager validation: %v", err)
		}
	}
}

func TestGenericPagerAndRawItems(t *testing.T) {
	var base string
	srv := pagedServer(t, &base, func(page int, next, prev string) any {
		return map[string]any{"bazaar": map[string]any{"items": []any{map[string]any{"page": page}}}, "other": []any{1, 2, 3}, "_metadata": links(next, prev)}
	})
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	got := 0
	// Raw pages of /user/bazaar use the spec-known list bazaar.items, never
	// the unrelated "other" array.
	for item, err := range torn.RawItems(ctx, c.Pages("/user/bazaar", nil, torn.PageOptions{})) {
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(item), `"page"`) {
			t.Fatalf("raw item from the wrong list: %s", item)
		}
		got++
	}
	if got != 2 {
		t.Fatalf("raw items %d", got)
	}
	// An unknown path falls back to the page's only top-level array.
	other := 0
	for item, err := range torn.RawItems(ctx, c.Pages("/user/somethingnew", nil, torn.PageOptions{})) {
		if err != nil || strings.Contains(string(item), "page") {
			t.Fatalf("fallback item %s %v", item, err)
		}
		other++
	}
	if other != 6 {
		t.Fatalf("fallback items %d", other)
	}
	pages := 0
	// Generic pages decode into the merged envelope (one typed field per selection).
	var genericBase string
	generic := pagedServer(t, &genericBase, func(page int, next, prev string) any {
		return map[string]any{"timestamp": page, "_metadata": links(next, prev)}
	})
	defer generic.Close()
	gc, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: generic.URL})
	if err != nil {
		t.Fatal(err)
	}
	stamp, _ := models.NewUserSelectionNameVariant1(models.UserSelectionNameVariant1Timestamp)
	sel := []models.UserSelectionName{stamp}
	for page, err := range gc.GetUserGenericPager(torn.GetUserGenericParams{Selections: &sel}).All(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(page.Next, "LEAKED") || len(page.Raw) == 0 {
			t.Fatalf("page %+v", page)
		}
		pages++
	}
	if pages != 2 {
		t.Fatalf("generic pages %d", pages)
	}
}

func ptr[T any](v T) *T { return &v }
