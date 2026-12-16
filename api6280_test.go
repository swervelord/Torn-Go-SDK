package torn

// Torn API 6.28.0: player lists, referrals, blood type, company income chart,
// item bonuses, the faction news cursor and crime payout amounts.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/swervelord/Torn-Go-SDK/models"
	"github.com/swervelord/Torn-Go-SDK/torntest"
)

func rawBody(t *testing.T, body string) torntest.Response {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	return torntest.JSON(200, v)
}

func TestNewSelectionsDecodeStrictly(t *testing.T) {
	for schema, body := range map[string]string{
		"UserBloodTypeResponse":      `{"bloodtype":{"type":"AB-","bag":{"id":739,"name":"Blood Bag : AB-"},"compatible_bags":[{"id":739,"name":"Blood Bag : AB-"}]}}`,
		"UserReferralsResponse":      `{"referrals":[{"id":1,"name":"A","level":5,"status":{"description":"Okay","details":null,"state":"Okay","color":"green","until":null},"signed_up":1,"last_action":{"status":"Offline","timestamp":1,"relative":"1 hour ago"}}],"_metadata":{"links":{"next":null,"prev":null},"total":1}}`,
		"UserPlayerListsResponse":    `{"playerlists":[{"id":1,"name":"A","level":5,"faction_id":null,"description":null,"status":{"description":"Okay","details":null,"state":"Okay","color":"green","until":null},"last_action":{"status":"Offline","timestamp":1,"relative":"1 hour ago"}}],"_metadata":{"links":{"next":null,"prev":null}}}`,
		"CompanyIncomeChartResponse": `{"incomechart":{"chart":[{"timestamp":1765756800,"income":500,"stock":[{"id":1,"income":500,"amount":5}]}],"totals":{"income":500,"amount":5,"stock":[{"id":1,"income":500,"amount":5}]}}}`,
		"TornItemBonusesResponse":    `{"itembonuses":[{"id":1,"name":"Achilles","description":"Increased foot damage","type":"Weapon","items":[1,2]}]}`,
		"FactionNewsResponse":        `{"news":[],"_metadata":{"links":{"next":null,"prev":null},"nanostamp":"1765756800000000001"}}`,
	} {
		if err := models.ValidateStrict(schema, []byte(body)); err != nil {
			t.Errorf("%s: %v", schema, err)
		}
	}
	if err := models.ValidateStrict("UserBloodTypeResponse", []byte(`{"bloodtype":null}`)); err != nil {
		t.Fatal(err)
	}
	if models.UserBloodTypeTypeABPlus != "AB+" || models.UserBloodTypeTypeABMinus != "AB-" {
		t.Fatal("blood type constants")
	}
}

func TestNewSelectionAccessLevels(t *testing.T) {
	for id, want := range map[string]AccessLevel{"getMyBloodType": AccessMinimal, "getMyReferrals": AccessMinimal, "getMyPlayerLists": AccessLimited, "getMyCompanyIncomeChart": AccessLimited, "getTornItemBonuses": AccessPublic} {
		if op, ok := LookupOperation(id); !ok || op.AccessLevel != want {
			t.Errorf("%s: %+v", id, op)
		}
	}
}

func TestPlayerListsPager(t *testing.T) {
	mock := torntest.NewTransport(rawBody(t, `{"playerlists":[{"id":1,"name":"A","level":5,"faction_id":null,"description":null,"status":{"description":"Okay","details":null,"state":"Okay","color":"green","until":null},"last_action":{"status":"Offline","timestamp":1,"relative":"1 hour ago"}}],"_metadata":{"links":{"next":"https://api.torn.com/v2/user/playerlists?cat=targets&limit=1&offset=1","prev":null}}}`), rawBody(t, `{"playerlists":[{"id":1,"name":"A","level":5,"faction_id":null,"description":null,"status":{"description":"Okay","details":null,"state":"Okay","color":"green","until":null},"last_action":{"status":"Offline","timestamp":1,"relative":"1 hour ago"}}],"_metadata":{"links":{"next":null,"prev":null}}}`))
	c, _ := newMockClient(t, mock, nil)
	count := 0
	for player, err := range c.GetMyPlayerListsItems(context.Background(), GetMyPlayerListsParams{Cat: models.UserPlayerListsCategoryEnumTargets}) {
		if err != nil || player.Name != "A" {
			t.Fatalf("%+v %v", player, err)
		}
		count++
	}
	reqs := mock.Requests()
	if count != 2 || len(reqs) != 2 || reqs[0].URL.Query().Get("cat") != "targets" || reqs[1].URL.Query().Get("offset") != "1" {
		t.Fatalf("count %d requests %v", count, reqs)
	}
}

func TestItemBonusIDsAndNewsCursor(t *testing.T) {
	mock := torntest.NewTransport(rawBody(t, `{"itembonuses":[{"id":1,"name":"Achilles","description":"Increased foot damage","type":"Weapon","items":[1,2]}]}`), rawBody(t, `{"news":[],"_metadata":{"links":{"next":null,"prev":null},"nanostamp":"1765756800000000001"}}`))
	c, _ := newMockClient(t, mock, nil)
	ctx := context.Background()
	if _, _, err := c.TornItembonuses(ctx, map[string]any{"ids": "1,2"}, RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	news, _, err := c.FactionNews(ctx, map[string]any{"cat": "main", "nanostamp": "1765756800000000001"}, RequestOptions{})
	if err != nil || news.Metadata.Nanostamp.Value != "1765756800000000001" {
		t.Fatalf("%+v %v", news, err)
	}
	reqs := mock.Requests()
	if target := reqs[0].URL; !strings.Contains(target.Path+target.Query().Get("id")+target.Query().Get("ids"), "1,2") {
		t.Fatalf("ids %s", target)
	}
	if reqs[1].URL.Query().Get("nanostamp") != "1765756800000000001" {
		t.Fatalf("news %s", reqs[1].URL)
	}
}

func TestCrimePayoutAmountAndStoredPayloads(t *testing.T) {
	for _, body := range []string{`{"type":"balance","percentage":80,"amount":5000000000,"paid_by":1,"paid_at":2}`, `{"type":"balance","percentage":80,"amount":null,"paid_by":1,"paid_at":2}`} {
		if err := models.ValidateStrict("FactionCrimeRewardPayout", []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	stored := []byte(`{"type":"balance","percentage":80,"paid_by":1,"paid_at":2}`)
	if err := models.Validate("FactionCrimeRewardPayout", stored); err != nil {
		t.Fatal(err)
	}
	if err := models.ValidateStrict("FactionCrimeRewardPayout", stored); err == nil || !strings.Contains(err.Error(), "amount") {
		t.Fatalf("strict must report amount: %v", err)
	}
}

func TestKeyLogParameterValuesAreStringsOrIntegers(t *testing.T) {
	body := []byte(`{"log":[{"timestamp":1,"type":"user","selections":"log","id":null,"comment":null,"ip":"203.0.113.9","parameters":[{"name":"limit","value":2},{"name":"cat","value":"main"}],"is_cached":false}]}`)
	if err := models.ValidateStrict("KeyLogResponse", body); err != nil {
		t.Fatal(err)
	}
	var log models.KeyLogResponse
	if err := json.Unmarshal(body, &log); err != nil {
		t.Fatal(err)
	}
	parameters := log.Log[0].Parameters.Value
	number, err := parameters[0].Value.AsVariant2()
	if err != nil || number != 2 {
		t.Fatalf("limit %v %v", number, err)
	}
	if text, err := parameters[1].Value.AsVariant1(); err != nil || text != "main" {
		t.Fatalf("parameters %+v", parameters)
	}
}
