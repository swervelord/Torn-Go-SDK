package torn_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	torn "github.com/swervelord/Torn-Go-SDK"
	"github.com/swervelord/Torn-Go-SDK/models"
)

// fixture reads testdata/samples/<name>.json. The samples are scrubbed live
// payloads (ids and names anonymised, no credential), except
// faction_reports_stockanalysis, faction_headlines, faction_ochistory and
// user_criminalrecord_v1, which are built from the official schema because the
// recording key had no faction and only received v2 criminal records;
// torn_headlines adds a synthetic urgent entry with a null id and link.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/samples/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestHalloweenTreatsAndUpgradeFidelity(t *testing.T) {
	payload := []byte(`{"halloween":{"treats":{"current":45,"total":9007199254740993},"basket_upgrades":[{"id":12,"timestamp":1793116800}]}}`)
	var response models.UserHalloweenResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	if response.Halloween.Treats.Total != 9007199254740993 || response.Halloween.Treats.Current != 45 || response.Halloween.BasketUpgrades[0].ID != 12 {
		t.Fatalf("wrong typed treats: %#v", response)
	}
	for _, invalid := range []string{
		`{"halloween":{"treats":{"current":45},"basket_upgrades":[]}}`,
		`{"halloween":{"treats":{"current":45,"total":90},"basket_upgrades":[{"id":"12","timestamp":1793116800}]}}`,
	} {
		if err := json.Unmarshal([]byte(invalid), &response); err == nil {
			t.Fatalf("accepted malformed treats: %s", invalid)
		}
	}
	payload = []byte(`{"id":12,"name":"Test","description":"Fixture","flavor":"Spooky","cost":10,"requirement":0,"type":{"future":9007199254740993},"extension":false}`)
	var upgrade models.TornHalloweenUpgrade
	if err := json.Unmarshal(payload, &upgrade); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(upgrade.AdditionalProperties["type"], []byte("9007199254740993")) {
		t.Fatal("undocumented type member lost precision")
	}
	encoded, err := json.Marshal(upgrade)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte(`"extension":false`)) || !bytes.Contains(encoded, []byte(`"future":9007199254740993`)) {
		t.Fatalf("lost raw fields: %s", encoded)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "type")
	missing, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	// The type member is not part of the spec: a payload without it is valid.
	upgrade = models.TornHalloweenUpgrade{}
	if err := json.Unmarshal(missing, &upgrade); err != nil || upgrade.AdditionalProperties["type"] != nil {
		t.Fatalf("missing type: %v %s", err, upgrade.AdditionalProperties["type"])
	}
	// Only the undocumented extension member is reported, not the absent type.
	if err := models.ValidateStrict("TornHalloweenUpgrade", missing); err == nil || !strings.Contains(err.Error(), "extension") {
		t.Fatalf("strict validation: %v", err)
	}
}

// travelInventorySample is a scrubbed live /v2/user/travelinventory payload.
// It contains no credential and covers both a concrete and a null item uid.
const travelInventorySample = `{"travelinventory":{"capacity":{"base":28,"special":0},"inventory":[{"id":732365689,"item":{"id":177,"uid":18545986362,"name":"Cobra Derringer","type":"Secondary","is_equipped":true,"is_faction_owned":false,"is_permanent":true}},{"id":742823284,"item":{"id":738,"uid":null,"name":"Blood Bag : O+","type":"Medical","is_equipped":false,"is_faction_owned":false,"is_permanent":true}}]}}`

func TestTravelInventoryLiveSampleDecodes(t *testing.T) {
	payload := []byte(travelInventorySample)
	if err := models.Validate("UserTravelInventoryResponse", payload); err != nil {
		t.Fatal(err)
	}
	var response models.UserTravelInventoryResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	inventory := response.Travelinventory
	if inventory.Capacity.Base != 28 || inventory.Capacity.Special != 0 || len(inventory.Inventory) != 2 {
		t.Fatalf("travel inventory shape: %#v", inventory)
	}
	first, err := inventory.Inventory[0].Item.AsVariant1()
	if err != nil {
		t.Fatal(err)
	}
	if inventory.Inventory[0].ID != 732365689 || first.ID != 177 || first.Name != "Cobra Derringer" || first.Type != "Secondary" || !first.IsEquipped || first.IsFactionOwned || !first.IsPermanent {
		t.Fatalf("first slot: %#v", first)
	}
	uid, err := first.Uid.AsVariant1()
	if err != nil || uid != 18545986362 {
		t.Fatalf("first uid %d: %v", uid, err)
	}
	if _, err := first.Uid.AsVariant2(); err == nil {
		t.Fatal("concrete uid accepted as null")
	}
	second, err := inventory.Inventory[1].Item.AsVariant1()
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != 738 || second.Name != "Blood Bag : O+" || second.IsEquipped {
		t.Fatalf("second slot: %#v", second)
	}
	if _, err := second.Uid.AsVariant1(); err == nil {
		t.Fatal("null uid accepted as ItemUid")
	}
	if _, err := second.Uid.AsVariant2(); err != nil || string(second.Uid.RawJSON()) != "null" {
		t.Fatalf("null uid lost: %s %v", second.Uid.RawJSON(), err)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(payload, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("round trip changed payload: %s", encoded)
	}
}

func TestTravelInventoryNullItemAndRejections(t *testing.T) {
	var slot models.UserTravelInventorySlot
	if err := json.Unmarshal([]byte(`{"id":1,"item":null}`), &slot); err != nil {
		t.Fatal(err)
	}
	if _, err := slot.Item.AsVariant2(); err != nil {
		t.Fatal(err)
	}
	if _, err := slot.Item.AsVariant1(); err == nil {
		t.Fatal("null item accepted as UserTravelInventoryItem")
	}
	encoded, err := json.Marshal(slot)
	if err != nil || !bytes.Contains(encoded, []byte(`"item":null`)) {
		t.Fatalf("null item round trip: %s %v", encoded, err)
	}
	for _, invalid := range []string{
		`{"id":1}`,
		`{"id":1,"item":{"id":177,"uid":null,"name":"x","type":"y","is_equipped":true,"is_faction_owned":false}}`,
		`{"id":1,"item":{"id":177,"uid":"18545986362","name":"x","type":"y","is_equipped":true,"is_faction_owned":false,"is_permanent":true}}`,
		`{"id":1,"item":{"id":177,"name":"x","type":"y","is_equipped":true,"is_faction_owned":false,"is_permanent":true}}`,
	} {
		if err := json.Unmarshal([]byte(invalid), &slot); err == nil {
			t.Errorf("accepted malformed slot: %s", invalid)
		}
	}
	var capacity models.UserTravelInventoryCapacity
	if err := json.Unmarshal([]byte(`{"base":28}`), &capacity); err == nil {
		t.Fatal("accepted capacity without special")
	}
}

func TestJobPositionAndTerritoryWarEnums(t *testing.T) {
	var position models.JobPositionCasinoEnum
	if err := json.Unmarshal([]byte(`"Dealer"`), &position); err != nil || position != models.JobPositionCasinoEnumDealer {
		t.Fatalf("Dealer: %q %v", position, err)
	}
	var result models.FactionTerritoryWarResultEnum
	if err := json.Unmarshal([]byte(`"end_with_dirty_bomb"`), &result); err != nil || result != models.FactionTerritoryWarResultEnumEndWithDirtyBomb {
		t.Fatalf("end_with_dirty_bomb: %q %v", result, err)
	}
	if !position.IsKnown() || !result.IsKnown() {
		t.Fatal("documented values must be known")
	}
	// Undocumented values decode as unknown, case-sensitively, and round-trip.
	if err := json.Unmarshal([]byte(`"dealer"`), &position); err != nil || position.IsKnown() || position != "dealer" {
		t.Fatalf("enum matching must stay case-sensitive: %q %v", position, err)
	}
	if err := json.Unmarshal([]byte(`"end_with_bomb"`), &result); err != nil || result.IsKnown() {
		t.Fatalf("undocumented territory war result: %q %v", result, err)
	}
	if out, _ := json.Marshal(result); string(out) != `"end_with_bomb"` {
		t.Fatalf("unknown value round trip: %s", out)
	}
	if err := models.ValidateStrict("FactionTerritoryWarResultEnum", []byte(`"end_with_bomb"`)); err == nil {
		t.Fatal("strict validation accepted an undocumented territory war result")
	}
	for name, value := range map[string]string{"JobPositionCasinoEnum": `"Dealer"`, "FactionTerritoryWarResultEnum": `"end_with_dirty_bomb"`} {
		if err := models.Validate(name, []byte(value)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTravelInventoryRoutingAndTypedBatch(t *testing.T) {
	var capability *torn.SelectionCapability
	for _, c := range torn.Capabilities() {
		if c.Resource == "user" && c.Name == "travelinventory" {
			c := c
			capability = &c
		}
	}
	if capability == nil || !capability.Generic || capability.Standalone || capability.Legacy || capability.CSV || len(capability.Endpoints) != 1 || capability.Endpoints[0].Path != "/user/travelinventory" || capability.Endpoints[0].Schema != "UserTravelInventoryResponse" {
		t.Fatalf("travelinventory capability: %#v", capability)
	}
	plan, err := torn.PlanSelections("user", []string{"travelinventory", "job"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Calls) != 1 || plan.Calls[0].Operation.Path != "/user" || !reflect.DeepEqual(plan.Calls[0].Selections, []string{"travelinventory", "job"}) {
		t.Fatalf("combined plan: %+v", plan)
	}

	doc := loadContract(t, torn.APIVersion)
	payload := map[string]any{}
	if err := json.Unmarshal([]byte(travelInventorySample), &payload); err != nil {
		t.Fatal(err)
	}
	for k, v := range contractSample(doc.Components.Schemas["UserJobResponse"], doc.Components.Schemas, 1, 0).(map[string]any) {
		payload[k] = v
	}
	raw, _ := json.Marshal(payload)
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.Query().Get("selections"))
		if r.Header.Get("Authorization") != "ApiKey mock-only" || r.URL.Query().Get("key") != "" {
			t.Errorf("key must travel only in the Authorization header")
		}
		if r.URL.Path == "/user/travelinventory" {
			w.Write([]byte(travelInventorySample))
			return
		}
		w.Write(raw)
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	batch, travel := torn.NewBatch(torn.UserSelections.Travelinventory)
	job := torn.AddSelection(batch, torn.UserSelections.Job)
	report, err := batch.Execute(ctx, c, nil, torn.RequestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Calls) != 1 || len(paths) != 1 || paths[0] != "/user?travelinventory,job" {
		t.Fatalf("typed batch requests: %v", paths)
	}
	value, err := travel.Value()
	if err != nil || value.Travelinventory.Capacity.Base != 28 || len(value.Travelinventory.Inventory) != 2 {
		t.Fatalf("typed batch travel inventory: %#v %v", value, err)
	}
	if _, err := job.Value(); err != nil {
		t.Fatal(err)
	}
	helper, _, err := c.UserTravelinventory(ctx, nil, torn.RequestOptions{})
	if err != nil || helper.Travelinventory.Capacity.Base != 28 {
		t.Fatalf("typed helper: %#v %v", helper, err)
	}
	exact, _, err := c.GetMyTravelInventory(ctx, torn.GetMyTravelInventoryParams{})
	if err != nil || len(exact.Travelinventory.Inventory) != 2 {
		t.Fatalf("exact operation: %#v %v", exact, err)
	}
	if paths[len(paths)-1] != "/user/travelinventory?" {
		t.Fatalf("exact operation path: %v", paths)
	}
}

// An undocumented property status member is kept in AdditionalProperties,
// and a payload without it is valid in strict mode.
func TestPropertyStatusIsUndocumented(t *testing.T) {
	doc := loadContract(t, torn.APIVersion)
	sample := contractSample(doc.Components.Schemas["UserPropertyDetailsExtendedWithRent"], doc.Components.Schemas, 0, 0).(map[string]any)
	missing, _ := json.Marshal(sample)
	sample["status"] = "none"
	present, _ := json.Marshal(sample)
	var withStatus, without models.UserPropertyDetailsExtendedWithRent
	if err := json.Unmarshal(present, &withStatus); err != nil || string(withStatus.AdditionalProperties["status"]) != `"none"` {
		t.Fatalf("status present: %v %s", err, withStatus.AdditionalProperties["status"])
	}
	if err := json.Unmarshal(missing, &without); err != nil || without.AdditionalProperties["status"] != nil {
		t.Fatalf("status absent: %v", err)
	}
	if err := models.ValidateStrict("UserPropertyDetailsExtendedWithRent", missing); err != nil {
		t.Fatalf("strict validation: %v", err)
	}
	if out, _ := json.Marshal(withStatus); !bytes.Contains(out, []byte(`"status"`)) {
		t.Fatalf("present status dropped: %s", out)
	}
}

// assertRoundTrip checks that re-encoding a decoded model keeps the payload.
func assertRoundTrip(t *testing.T, payload []byte, value any) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(payload, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("round trip changed payload: %s", encoded)
	}
}

func TestUserGymUnlockedGymsLiveSample(t *testing.T) {
	payload := fixture(t, "user_gym")
	if err := models.ValidateStrict("UserGymResponse", payload); err != nil {
		t.Fatal(err)
	}
	var response models.UserGymResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	gym := response.Gym
	if gym.ID != 26 || gym.Name != "Frontline Fitness" || len(gym.UnlockedGyms) != 4 {
		t.Fatalf("gym shape: %#v", gym)
	}
	first, last := gym.UnlockedGyms[0], gym.UnlockedGyms[3]
	if first.ID != 1 || first.Name != "Premier Fitness" || !first.Available || last.ID != 25 || last.Name != "Balboas Gym" || last.Available {
		t.Fatalf("unlocked gyms: %#v %#v", first, last)
	}
	assertRoundTrip(t, payload, response)
	for _, invalid := range []string{
		`{"gym":{"id":1,"name":"x"}}`,
		`{"gym":{"id":1,"name":"x","unlocked_gyms":{}}}`,
		`{"gym":{"id":1,"name":"x","unlocked_gyms":[{"id":1,"name":"x"}]}}`,
		`{"gym":{"id":1,"name":"x","unlocked_gyms":[{"id":1,"name":"x","available":"yes"}]}}`,
		`{"gym":{"id":1,"name":"x","unlocked_gyms":[{"id":"1","name":"x","available":true}]}}`,
	} {
		var out models.UserGymResponse
		if err := json.Unmarshal([]byte(invalid), &out); err == nil {
			t.Errorf("accepted malformed gym: %s", invalid)
		}
		if err := models.Validate("UserGymResponse", []byte(invalid)); err == nil {
			t.Errorf("validated malformed gym: %s", invalid)
		}
	}
}

func TestTornCalendarActivityWindowLiveSample(t *testing.T) {
	payload := fixture(t, "torn_calendar")
	if err := models.ValidateStrict("TornCalendarResponse", payload); err != nil {
		t.Fatal(err)
	}
	var response models.TornCalendarResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	calendar := response.Calendar
	if len(calendar.Competitions) != 1 || len(calendar.Events) != 20 {
		t.Fatalf("calendar shape: %d competitions, %d events", len(calendar.Competitions), len(calendar.Events))
	}
	fixed := calendar.Competitions[0]
	if fixed.Title != "Elimination" || !fixed.FixedStartTime || fixed.EarliestStart != fixed.Start || fixed.LatestEnd != fixed.End || fixed.Start != 1788609600 {
		t.Fatalf("fixed competition: %#v", fixed)
	}
	personal := calendar.Events[2]
	if personal.Title != "Valentine's Day" || personal.FixedStartTime || personal.EarliestStart != 1770976800 || personal.LatestEnd != 1771171199 || personal.EarliestStart >= personal.Start || personal.LatestEnd <= personal.End {
		t.Fatalf("personal-time event: %#v", personal)
	}
	assertRoundTrip(t, payload, response)
	valid := `{"title":"t","description":"d","start":1,"end":2,"earliest_start":0,"latest_end":3,"fixed_start_time":false}`
	var activity models.TornCalendarActivity
	if err := json.Unmarshal([]byte(valid), &activity); err != nil || activity.LatestEnd != 3 {
		t.Fatalf("minimal activity: %#v %v", activity, err)
	}
	for _, invalid := range []string{
		`{"title":"t","description":"d","start":1,"end":2,"latest_end":3,"fixed_start_time":false}`,
		`{"title":"t","description":"d","start":1,"end":2,"earliest_start":0,"fixed_start_time":false}`,
		`{"title":"t","description":"d","start":1,"end":2,"earliest_start":0,"latest_end":3}`,
		`{"title":"t","description":"d","start":1,"end":2,"earliest_start":"0","latest_end":3,"fixed_start_time":false}`,
		`{"title":"t","description":"d","start":1,"end":2,"earliest_start":0,"latest_end":3,"fixed_start_time":"false"}`,
	} {
		if err := json.Unmarshal([]byte(invalid), &activity); err == nil {
			t.Errorf("accepted malformed activity: %s", invalid)
		}
	}
}

func TestAttackLogParticipantsLiveSample(t *testing.T) {
	payload := fixture(t, "torn_attacklog")
	if err := models.ValidateStrict("AttackLogResponse", payload); err != nil {
		t.Fatal(err)
	}
	var response models.AttackLogResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	log := response.Attacklog.Log
	if len(log) != 7 || len(response.Attacklog.Summary) != 5 {
		t.Fatalf("attack log shape: %d entries", len(log))
	}
	hit := log[3]
	attacker, err := hit.Attacker.AsVariant1()
	if err != nil {
		t.Fatal(err)
	}
	item, err := attacker.Item.AsVariant1()
	if err != nil || attacker.ID != 1001 || attacker.Name != "PlayerA" || item.ID != 177 || item.Name != "Cobra Derringer" {
		t.Fatalf("attacker: %#v %#v %v", attacker, item, err)
	}
	defender, err := hit.Defender.AsVariant1()
	if err != nil || defender.ID != 1002 || defender.Name != "PlayerB" {
		t.Fatalf("defender: %#v %v", defender, err)
	}
	if _, err := hit.Attacker.AsVariant2(); err == nil {
		t.Fatal("concrete attacker accepted as null")
	}
	if hit.AttackerItem.Present {
		t.Fatal("attacker_item is only sent for stealthed attackers")
	}
	stealthed := log[6]
	if _, err := stealthed.Attacker.AsVariant2(); err != nil || string(stealthed.Attacker.RawJSON()) != "null" {
		t.Fatalf("stealthed attacker: %s %v", stealthed.Attacker.RawJSON(), err)
	}
	if _, err := stealthed.Attacker.AsVariant1(); err == nil {
		t.Fatal("null attacker accepted as AttackLogAttacker")
	}
	if _, err := stealthed.Defender.AsVariant2(); err != nil {
		t.Fatalf("stealthed defender: %v", err)
	}
	if !stealthed.AttackerItem.Present || !stealthed.AttackerItem.Null {
		t.Fatalf("stealthed attacker_item: %#v", stealthed.AttackerItem)
	}
	assertRoundTrip(t, payload, response)

	var resolved models.AttackLog
	if err := json.Unmarshal([]byte(`{"text":"x","timestamp":1,"action":"hit","icon":"i","attacker":null,"defender":null,"attacker_item":{"id":814,"name":"Tyrosine"}}`), &resolved); err != nil {
		t.Fatal(err)
	}
	if got, err := resolved.AttackerItem.Value.AsVariant1(); err != nil || got.ID != 814 || got.Name != "Tyrosine" {
		t.Fatalf("resolved attacker_item: %#v %v", got, err)
	}
	for _, invalid := range []string{
		`{"text":"x","timestamp":1,"action":"hit","icon":"i","defender":null}`,
		`{"text":"x","timestamp":1,"action":"hit","icon":"i","attacker":null}`,
		`{"text":"x","timestamp":1,"action":"hit","icon":"i","attacker":{"id":1,"name":"a"},"defender":null}`,
		`{"text":"x","timestamp":1,"action":"hit","icon":"i","attacker":null,"defender":null,"attacker_item":{"id":1}}`,
		`{"text":"x","timestamp":1,"action":"hit","icon":"i","attacker":null,"defender":{"id":"1","name":"d"}}`,
	} {
		var out models.AttackLog
		if err := json.Unmarshal([]byte(invalid), &out); err == nil {
			t.Errorf("accepted malformed attack log entry: %s", invalid)
		}
	}
}

func TestStockAnalysisRestockTimestamp(t *testing.T) {
	payload := fixture(t, "faction_reports_stockanalysis")
	if err := models.ValidateStrict("ReportsResponse", payload); err != nil {
		t.Fatal(err)
	}
	var response models.ReportsResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Reports) != 1 || response.Reports[0].Type != models.ReportTypeEnumStockanalysis {
		t.Fatalf("reports: %#v", response.Reports)
	}
	analysis, err := response.Reports[0].Report.AsVariant8()
	if err != nil || len(analysis.Items) != 2 {
		t.Fatalf("stock analysis: %#v %v", analysis, err)
	}
	pending, restocked := analysis.Items[0], analysis.Items[1]
	if _, err := pending.RestockTimestamp.AsVariant2(); err != nil || string(pending.RestockTimestamp.RawJSON()) != "null" {
		t.Fatalf("null restock_timestamp: %s %v", pending.RestockTimestamp.RawJSON(), err)
	}
	if _, err := pending.RestockTimestamp.AsVariant1(); err == nil {
		t.Fatal("null restock_timestamp accepted as integer")
	}
	if ts, err := restocked.RestockTimestamp.AsVariant1(); err != nil || ts != 1794231200 {
		t.Fatalf("restock_timestamp %d: %v", ts, err)
	}
	if pending.Item.Stock != 1520 || restocked.Item.Stock != 0 || pending.Country != models.CountryEnumMexico {
		t.Fatalf("typed stock: %#v %#v", pending.Item, restocked.Item)
	}
	assertRoundTrip(t, payload, response)
	item := `"item":{"id":1,"name":"x","stock":1,"price":1,"value":1,"due":null}`
	var row models.ReportStockAnalysisItemsItem
	for _, invalid := range []string{
		`{"country":"Mexico",` + item + `,"trip_duration":1,"hourly_profit":1}`,
		`{"country":"Mexico",` + item + `,"trip_duration":1,"hourly_profit":1,"restock_timestamp":"1"}`,
		`{"country":"Mexico","item":{"id":1,"name":"x","stock":"1","price":1,"value":1,"due":null},"trip_duration":1,"hourly_profit":1,"restock_timestamp":null}`,
	} {
		if err := json.Unmarshal([]byte(invalid), &row); err == nil {
			t.Errorf("accepted malformed stock analysis row: %s", invalid)
		}
	}
}

func TestRacingRacesCategoryEnum(t *testing.T) {
	if got := models.RacingRacesCategoryEnumValues(); !reflect.DeepEqual(got, []models.RacingRacesCategoryEnum{models.RacingRacesCategoryEnumOfficial, models.RacingRacesCategoryEnumCustom, models.RacingRacesCategoryEnumAvailable}) {
		t.Fatalf("values: %v", got)
	}
	for _, value := range []string{"official", "custom", "available"} {
		var cat models.RacingRacesCategoryEnum
		if err := json.Unmarshal([]byte(`"`+value+`"`), &cat); err != nil || string(cat) != value || !cat.IsKnown() {
			t.Fatalf("%s: %q %v", value, cat, err)
		}
		if err := models.ValidateStrict("RacingRacesCategoryEnum", []byte(`"`+value+`"`)); err != nil {
			t.Fatalf("strict %s: %v", value, err)
		}
	}
	// Near misses decode as unknown values and fail strict validation.
	var cat models.RacingRacesCategoryEnum
	if err := json.Unmarshal([]byte(`"Available"`), &cat); err != nil || cat.IsKnown() {
		t.Fatalf("near miss: %q %v", cat, err)
	}
	if err := models.ValidateStrict("RacingRacesCategoryEnum", []byte(`"Available"`)); err == nil {
		t.Fatal("strict validation accepted a near miss")
	}
	// RacingRaceTypeEnum (user races, selection categories) does not gain the value.
	if models.RacingRaceTypeEnum("available").IsKnown() {
		t.Fatal("available must stay a racing/races-only category")
	}
	generic, err := models.NewGetRacingGenericParamCatVariant1(models.RacingRacesCategoryEnumAvailable)
	if err != nil || string(generic.RawJSON()) != `"available"` {
		t.Fatalf("generic racing cat: %s %v", generic.RawJSON(), err)
	}
}

func TestRacingRacesAvailableRequestAndDecode(t *testing.T) {
	payload := fixture(t, "racing_races_available")
	if err := models.ValidateStrict("RacingRacesResponse", payload); err != nil {
		t.Fatal(err)
	}
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path+"?"+r.URL.RawQuery)
		if r.URL.Query().Get("key") != "" || r.Header.Get("Authorization") != "ApiKey mock-only" {
			t.Errorf("key must travel only in the Authorization header")
		}
		w.Write(payload)
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	available := models.RacingRacesCategoryEnumAvailable
	exact, _, err := c.GetRacingRaces(ctx, torn.GetRacingRacesParams{Cat: &available})
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0] != "/racing/races?cat=available" {
		t.Fatalf("exact request: %v", requests)
	}
	if len(exact.Races) != 3 {
		t.Fatalf("races: %d", len(exact.Races))
	}
	for _, race := range exact.Races {
		if _, err := race.Schedule.End.AsVariant2(); err != nil || race.Status != models.RaceStatusEnumOpen || race.Schedule.Start <= race.Schedule.JoinFrom {
			t.Fatalf("not-yet-started race %d: %#v %v", race.ID, race.Schedule, err)
		}
	}
	if car, err := exact.Races[1].Requirements.CarItemId.AsVariant1(); err != nil || car != 91 {
		t.Fatalf("car requirement: %d %v", car, err)
	}
	assertRoundTrip(t, payload, exact)

	plan, err := torn.PlanSelections("racing", []string{"races"}, map[string]any{"cat": "available"})
	if err != nil || len(plan.Calls) != 1 || plan.Calls[0].Params["cat"] != "available" {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	helper, _, err := c.RacingRaces(ctx, map[string]any{"cat": "available"}, torn.RequestOptions{})
	if err != nil || len(helper.Races) != 3 {
		t.Fatalf("typed helper: %v", err)
	}
	if last := requests[len(requests)-1]; !strings.Contains(last, "cat=available") {
		t.Fatalf("typed helper request: %s", last)
	}
}

func TestMultiIDPathParametersStayCommaJoined(t *testing.T) {
	doc := loadContract(t, torn.APIVersion)
	sample := func(schema string) []byte {
		raw, _ := json.Marshal(contractSample(doc.Components.Schemas[schema], doc.Components.Schemas, 0, 0))
		return raw
	}
	bodies := map[string][]byte{
		"/torn/1,2/items":     sample("TornItemsResponse"),
		"/torn/3,4/medals":    sample("TornMedalsResponse"),
		"/forum/5,6/threads":  sample("ForumThreadsResponse"),
		"/torn/7,8/itemstats": sample("TornItemStatsResponse"),
	}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		body, ok := bodies[r.URL.EscapedPath()]
		if !ok {
			t.Errorf("unexpected path %s", r.URL.EscapedPath())
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, _, err := c.GetTornItemsSpecific(ctx, torn.GetTornItemsSpecificParams{Ids: []models.ItemId{1, 2}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.GetTornMedalsSpecific(ctx, torn.GetTornMedalsSpecificParams{Ids: []models.MedalId{3, 4}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.GetForumThreads(ctx, torn.GetForumThreadsParams{CategoryIds: []models.ForumId{5, 6}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.GetTornItemStats(ctx, torn.GetTornItemStatsParams{Ids: []models.ItemUid{7, 8}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/torn/1,2/items", "/torn/3,4/medals", "/forum/5,6/threads", "/torn/7,8/itemstats"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths %v; want %v", paths, want)
	}
}

func TestUserLogNanostampPrevLinkPreserved(t *testing.T) {
	sample := fixture(t, "user_log")
	if err := models.ValidateStrict("UserLogsResponse", sample); err != nil {
		t.Fatal(err)
	}
	var queries []string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Path+"?"+r.URL.RawQuery)
		if r.URL.Query().Has("key") || r.Header.Get("Authorization") != "ApiKey mock-only" {
			t.Errorf("key must travel only in the Authorization header: %s", r.URL.RawQuery)
		}
		if r.URL.Query().Has("nanostamp") {
			w.Write([]byte(`{"log":[],"_metadata":{"links":{"prev":null,"next":null}}}`))
			return
		}
		// The live prev link, re-pointed at the mock host and carrying a key
		// that the pager must drop.
		body := bytes.Replace(sample, []byte("https://api.torn.com/v2/user/log?&limit=3"), []byte(srv.URL+"/user/log?&limit=3&key=mock-only"), 1)
		w.Write(body)
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	limit := int64(3)
	pager := c.GetMyLogsPager(torn.GetMyLogsParams{Limit: &limit})
	first, ok, err := pager.Next(ctx)
	if err != nil || !ok {
		t.Fatalf("first page: %v %v", ok, err)
	}
	if !first.Value.Metadata.Nanostamp.Present || first.Value.Metadata.Nanostamp.Value != "1794235873988461998" || len(first.Value.Log) != 3 {
		t.Fatalf("nanostamp metadata: %#v", first.Value.Metadata)
	}
	if strings.Contains(first.Prev, "key=") || !strings.Contains(first.Prev, "nanostamp=1794235873988461998") {
		t.Fatalf("exposed prev link: %s", first.Prev)
	}
	if first.Value.Log[1].Details.ID != 5300 || string(first.Value.Log[1].Data["strength_before"]) != `"491781189.64563"` {
		t.Fatalf("log entry: %#v", first.Value.Log[1])
	}
	if _, ok, err := pager.Prev(ctx); err != nil || !ok {
		t.Fatalf("prev page: %v %v", ok, err)
	}
	if len(queries) != 2 || queries[0] != "/user/log?limit=3" || !strings.HasPrefix(queries[1], "/user/log?") || !strings.Contains(queries[1], "nanostamp=1794235873988461998") || !strings.Contains(queries[1], "limit=3") {
		t.Fatalf("requests: %v", queries)
	}
	// A response without the cursor still decodes (the property is optional).
	var bare models.UserLogsResponse
	if err := json.Unmarshal([]byte(`{"log":[],"_metadata":{"links":{"prev":null,"next":null}}}`), &bare); err != nil || bare.Metadata.Nanostamp.Present {
		t.Fatalf("absent nanostamp: %#v %v", bare.Metadata, err)
	}
}

// Search filters are unions of a known keyword or a free-form expression.
func TestSearchFilterUnions(t *testing.T) {
	if len(models.GetUsersSearchParamFiltersItemVariant1Values()) != 24 || len(models.GetFactionSearchParamFiltersItemVariant1Values()) != 4 || len(models.GetCompaniesSearchParamFiltersItemVariant1Values()) != 2 {
		t.Fatal("filter keyword lists")
	}
	company, err := models.NewGetCompaniesSearchParamFiltersItemVariant2("rating:>=:5")
	if err != nil {
		t.Fatal(err)
	}
	user, err := models.NewGetUsersSearchParamFiltersItemVariant3("factions:1;2")
	if err != nil {
		t.Fatal(err)
	}
	faction, err := models.NewGetFactionSearchParamFiltersItemVariant1(models.GetFactionSearchParamFiltersItemVariant1Recruiting)
	if err != nil {
		t.Fatal(err)
	}
	filters := []models.GetCompaniesSearchParamFiltersItem{company}
	params := torn.GetCompaniesSearchParams{Filters: &filters}
	if (*params.Filters)[0].WhichName() == "" || user.Which() != 3 || faction.Which() != 1 {
		t.Fatalf("filter unions: %s %d %d", (*params.Filters)[0].WhichName(), user.Which(), faction.Which())
	}
}

func TestHeadlinesSamples(t *testing.T) {
	for _, tt := range []struct{ fixture, schema string }{{"torn_headlines", "TornHeadlinesResponse"}, {"faction_headlines", "FactionHeadlinesResponse"}} {
		payload := fixture(t, tt.fixture)
		if err := models.ValidateStrict(tt.schema, payload); err != nil {
			t.Fatalf("%s: %v", tt.fixture, err)
		}
	}
	payload := fixture(t, "torn_headlines")
	var response models.TornHeadlinesResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Headlines) != 3 {
		t.Fatalf("headlines: %d", len(response.Headlines))
	}
	first, urgent := response.Headlines[0], response.Headlines[2]
	if id, err := first.ID.AsVariant1(); err != nil || id != 51 || first.Importance != models.TornHeadlineImportanceNormal || first.HasCountdown || first.StartAt != 1795653004 {
		t.Fatalf("first headline: %#v %v", first, err)
	}
	if link, err := first.Link.AsVariant1(); err != nil || link != "https://www.torn.com/page.php?sid=stocks" || !strings.Contains(first.Headline, "<b>Yazoo</b>") {
		t.Fatalf("link %q %v", link, err)
	}
	if _, err := urgent.ID.AsVariant2(); err != nil || string(urgent.ID.RawJSON()) != "null" || string(urgent.Link.RawJSON()) != "null" {
		t.Fatalf("null id/link: %s %s %v", urgent.ID.RawJSON(), urgent.Link.RawJSON(), err)
	}
	if _, err := urgent.ID.AsVariant1(); err == nil {
		t.Fatal("null id accepted as integer")
	}
	if urgent.Importance != models.TornHeadlineImportanceUrgent || !urgent.Importance.IsKnown() || !urgent.HasCountdown || urgent.Type != "announcement" {
		t.Fatalf("urgent headline: %#v", urgent)
	}
	assertRoundTrip(t, payload, response)

	var faction models.FactionHeadlinesResponse
	if err := json.Unmarshal(fixture(t, "faction_headlines"), &faction); err != nil || len(faction.Headlines) != 2 || faction.Headlines[1].Importance != models.TornHeadlineImportanceUrgent {
		t.Fatalf("faction headlines: %#v %v", faction, err)
	}
	valid := `{"id":1,"headline":"h","link":null,"type":"t","importance":"normal","start_at":1,"end_at":2,"has_countdown":false}`
	var headline models.TornHeadline
	if err := json.Unmarshal([]byte(valid), &headline); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		`{"headline":"h","link":null,"type":"t","importance":"normal","start_at":1,"end_at":2,"has_countdown":false}`,
		`{"id":1,"headline":"h","type":"t","importance":"normal","start_at":1,"end_at":2,"has_countdown":false}`,
		`{"id":"1","headline":"h","link":null,"type":"t","importance":"normal","start_at":1,"end_at":2,"has_countdown":false}`,
		`{"id":1,"headline":"h","link":null,"type":"t","importance":"normal","start_at":1,"end_at":2,"has_countdown":"no"}`,
	} {
		if err := json.Unmarshal([]byte(invalid), &headline); err == nil {
			t.Errorf("accepted malformed headline: %s", invalid)
		}
	}
	// A new importance level decodes as an unknown value.
	if err := json.Unmarshal([]byte(strings.Replace(valid, `"normal"`, `"critical"`, 1)), &headline); err != nil || headline.Importance.IsKnown() {
		t.Fatalf("unknown importance: %q %v", headline.Importance, err)
	}
	if err := models.ValidateStrict("TornHeadline", []byte(strings.Replace(valid, `"normal"`, `"critical"`, 1))); err == nil {
		t.Fatal("strict validation accepted an unknown importance")
	}
}

func TestOrganizedCrimeHistorySample(t *testing.T) {
	payload := fixture(t, "faction_ochistory")
	// The fixture ends with a forward-compat entry whose action is unknown, so
	// only tolerant validation accepts the whole payload.
	if err := models.Validate("FactionOcHistoryResponse", payload); err != nil {
		t.Fatal(err)
	}
	if err := models.ValidateStrict("FactionOcHistoryResponse", payload); err == nil {
		t.Fatal("strict validation accepted an unknown action")
	}
	var response models.FactionOcHistoryResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	history := response.Ochistory.History
	if response.Ochistory.CrimeId != 123456 || len(history) != 11 {
		t.Fatalf("history shape: %d entries", len(history))
	}
	// The endpoint description maps each action to its details branch.
	wantVariant := map[models.FactionOcHistoryActionEnum]int{
		models.FactionOcHistoryActionEnumJoined: 1, models.FactionOcHistoryActionEnumLeft: 1, models.FactionOcHistoryActionEnumKicked: 1,
		models.FactionOcHistoryActionEnumRoleChanged: 2, models.FactionOcHistoryActionEnumSpawned: 3,
		models.FactionOcHistoryActionEnumItemUsed: 4, models.FactionOcHistoryActionEnumItemLost: 4,
		models.FactionOcHistoryActionEnumJailed: 5, models.FactionOcHistoryActionEnumHospitalized: 5,
		models.FactionOcHistoryActionEnumInjured: 6, models.FactionOcHistoryActionEnumPayout: 7, models.FactionOcHistoryActionEnumPayoutReceived: 8,
		models.FactionOcHistoryActionEnumCompleted: 9, models.FactionOcHistoryActionEnumFailed: 9, models.FactionOcHistoryActionEnumExpired: 9,
	}
	for _, entry := range history {
		want, known := wantVariant[entry.Action]
		if known != entry.Action.IsKnown() {
			t.Fatalf("entry %d action %q known=%v", entry.ID, entry.Action, entry.Action.IsKnown())
		}
		if !known {
			want = 9 // the unknown future action carries null details
		}
		// Branches overlap (role details also fit PayoutReceived), so the
		// action picks the AsVariantN to call, as for other action-keyed unions.
		if !entry.Details.Matches(want) {
			t.Errorf("entry %d (%s) details do not match variant %d (first match %s)", entry.ID, entry.Action, want, entry.Details.WhichName())
		}
	}
	received, err := history[0].Details.AsVariant8()
	if err != nil || received.Type != models.FactionOcHistoryPayoutTypeEnumMoney || received.Percentage.String() != "25.0" {
		t.Fatalf("payout received: %#v %v", received, err)
	}
	if dest, err := received.Destination.AsVariant1(); err != nil || dest != models.FactionOcHistoryPayoutDestinationEnumWallet {
		t.Fatalf("destination %q %v", dest, err)
	}
	if money, err := received.Money.AsVariant1(); err != nil || money != 2500000 {
		t.Fatalf("money %d %v", money, err)
	}
	if role, err := received.Role.ID.AsVariant1(); err != nil || role != "P1" || received.Role.Label != "Muscle" {
		t.Fatalf("role %q %v", role, err)
	}
	if user, err := history[0].User.AsVariant1(); err != nil || user.ID != 2001 || string(history[0].PerformedBy.RawJSON()) != "null" {
		t.Fatalf("user/performed_by: %#v %v", user, err)
	}
	payout, err := history[1].Details.AsVariant7()
	if err != nil || payout.Type != models.FactionOcHistoryPayoutTypeEnumItem || len(payout.Items) != 1 || payout.Items[0].ItemId != 206 || len(payout.Participants) != 2 {
		t.Fatalf("payout: %#v %v", payout, err)
	}
	if _, err := payout.Destination.AsVariant2(); err != nil {
		t.Fatalf("null destination: %v", err)
	}
	if _, err := payout.Money.AsVariant2(); err != nil {
		t.Fatalf("null money: %v", err)
	}
	if jailed, err := history[4].Details.AsVariant5(); err != nil || jailed.Duration != 3600 || string(jailed.Reason.RawJSON()) != "null" {
		t.Fatalf("jailed: %#v %v", jailed, err)
	}
	if changed, err := history[6].Details.AsVariant2(); err != nil || changed.OldRole.Label != "Picklock" || changed.NewRole.Label != "Muscle" {
		t.Fatalf("role change: %#v %v", changed, err)
	}
	kicked, err := history[8].Details.AsVariant1()
	if err != nil || kicked.Role.Label != "Unassigned" {
		t.Fatalf("kicked: %#v %v", kicked, err)
	}
	if _, err := kicked.Role.ID.AsVariant2(); err != nil {
		t.Fatalf("unassigned role id: %v", err)
	}
	if _, err := history[7].Details.AsVariant1(); err == nil {
		t.Fatal("spawn details accepted as role details")
	}
	assertRoundTrip(t, payload, response)

	// Details are matched by shape, so a mismatched action/details pair and an
	// unknown action with documented details still decode.
	var entry models.FactionOcHistoryEntry
	for _, tolerated := range []string{
		`{"id":1,"timestamp":1,"action":"Joined","user":null,"performed_by":null,"text":"t","details":{"scope":2}}`,
		`{"id":1,"timestamp":1,"action":"Promoted","user":null,"performed_by":null,"text":"t","details":{"role":{"id":"P3","label":"Thief"}}}`,
	} {
		if err := json.Unmarshal([]byte(tolerated), &entry); err != nil {
			t.Errorf("rejected %s: %v", tolerated, err)
		}
	}
	for _, invalid := range []string{
		`{"id":1,"timestamp":1,"action":"Joined","user":null,"performed_by":null,"text":"t"}`,
		`{"id":1,"timestamp":1,"action":"Joined","user":null,"text":"t","details":null}`,
		`{"id":"1","timestamp":1,"action":"Joined","user":null,"performed_by":null,"text":"t","details":null}`,
	} {
		if err := json.Unmarshal([]byte(invalid), &entry); err == nil {
			t.Errorf("accepted malformed history entry: %s", invalid)
		}
	}
	// Details shapes the pinned spec does not know are kept, not rejected.
	unknown := `{"id":1,"timestamp":1,"action":"Joined","user":null,"performed_by":null,"text":"t","details":{"role":{"id":1,"label":"x"}}}`
	if err := json.Unmarshal([]byte(unknown), &entry); err != nil || entry.Details.IsKnown() || entry.Details.Which() != 0 {
		t.Errorf("unknown details shape: %v", err)
	}
	if err := models.Validate("FactionOcHistoryEntry", []byte(unknown)); err == nil {
		t.Error("strict validation accepted an unknown details shape")
	}
}

func TestMarketHistorySamples(t *testing.T) {
	for _, tt := range []struct{ fixture, schema string }{{"market_pointshistory", "MarketPointsHistoryResponse"}, {"market_itemhistory", "MarketItemHistoryResponse"}} {
		if err := models.ValidateStrict(tt.schema, fixture(t, tt.fixture)); err != nil {
			t.Fatalf("%s: %v", tt.fixture, err)
		}
	}
	payload := fixture(t, "market_pointshistory")
	var points models.MarketPointsHistoryResponse
	if err := json.Unmarshal(payload, &points); err != nil {
		t.Fatal(err)
	}
	if len(points.Pointshistory) != 4 {
		t.Fatalf("points history: %d", len(points.Pointshistory))
	}
	if price, err := points.Pointshistory[0].Price.AsVariant1(); err != nil || price != 33454 || points.Pointshistory[0].Timestamp != 1795478400 {
		t.Fatalf("price %d %v", price, err)
	}
	gap := points.Pointshistory[3]
	if _, err := gap.Price.AsVariant2(); err != nil {
		t.Fatalf("null price: %v", err)
	}
	if _, err := gap.Circulation.AsVariant2(); err != nil {
		t.Fatalf("null circulation: %v", err)
	}
	if _, err := gap.Price.AsVariant1(); err == nil {
		t.Fatal("null price accepted as integer")
	}
	assertRoundTrip(t, payload, points)
	payload = fixture(t, "market_itemhistory")
	var items models.MarketItemHistoryResponse
	if err := json.Unmarshal(payload, &items); err != nil {
		t.Fatal(err)
	}
	last := items.Itemhistory[3]
	if circulation, err := last.Circulation.AsVariant1(); err != nil || circulation != 9450000 || string(last.Price.RawJSON()) != "null" {
		t.Fatalf("item history gap: %#v %v", last, err)
	}
	assertRoundTrip(t, payload, items)
	for _, invalid := range []string{
		`{"timestamp":1,"price":1}`,
		`{"timestamp":1,"circulation":1}`,
		`{"timestamp":"1","price":1,"circulation":1}`,
		`{"timestamp":1,"price":"1","circulation":1}`,
	} {
		var entry models.MarketHistoryEntry
		if err := json.Unmarshal([]byte(invalid), &entry); err == nil {
			t.Errorf("accepted malformed history entry: %s", invalid)
		}
	}
}

func TestCriminalRecordVersions(t *testing.T) {
	v2 := fixture(t, "user_criminalrecord_v2")
	v1 := fixture(t, "user_criminalrecord_v1")
	for _, payload := range [][]byte{v1, v2} {
		if err := models.ValidateStrict("UserCriminalRecordResponse", payload); err != nil {
			t.Fatal(err)
		}
	}
	var current models.UserCriminalRecordResponse
	if err := json.Unmarshal(v2, &current); err != nil {
		t.Fatal(err)
	}
	if current.Criminalrecord.Which() != 1 || current.Criminalrecord.Matches(2) {
		t.Fatalf("v2 record matched %d", current.Criminalrecord.Which())
	}
	record, err := current.Criminalrecord.AsVariant1()
	if err != nil || record.Version != "v2" || record.Total != 3797 || record.IllicitServices != 35 || record.Counterfeiting != 2121 {
		t.Fatalf("v2 record: %#v %v", record, err)
	}
	if _, err := current.Criminalrecord.AsVariant2(); err == nil {
		t.Fatal("v2 record accepted as v1")
	}
	assertRoundTrip(t, v2, current)
	var legacy models.UserCriminalRecordResponse
	if err := json.Unmarshal(v1, &legacy); err != nil {
		t.Fatal(err)
	}
	old, err := legacy.Criminalrecord.AsVariant2()
	if err != nil || legacy.Criminalrecord.Which() != 2 || old.Version != "v1" || old.SellIllegalGoods != 12 || old.Total != 434 {
		t.Fatalf("v1 record: %#v %v", old, err)
	}
	assertRoundTrip(t, v1, legacy)
	for _, invalid := range []string{
		`{}`,
	} {
		var out models.UserCriminalRecordResponse
		if err := json.Unmarshal([]byte(invalid), &out); err == nil {
			t.Errorf("accepted malformed criminal record: %s", invalid)
		}
	}
}

func TestBazaarAndDisplaySamples(t *testing.T) {
	for _, tt := range []struct{ fixture, schema string }{{"user_bazaar", "UserBazaarResponse"}, {"user_bazaar_empty", "UserBazaarResponse"}, {"user_display", "UserDisplayResponse"}} {
		if err := models.ValidateStrict(tt.schema, fixture(t, tt.fixture)); err != nil {
			t.Fatalf("%s: %v", tt.fixture, err)
		}
	}
	payload := fixture(t, "user_bazaar")
	var bazaar models.UserBazaarResponse
	if err := json.Unmarshal(payload, &bazaar); err != nil {
		t.Fatal(err)
	}
	if !bazaar.Bazaar.Exists || !bazaar.Bazaar.IsOpen || len(bazaar.Bazaar.Items) != 2 {
		t.Fatalf("bazaar: %#v", bazaar.Bazaar)
	}
	stack, knife := bazaar.Bazaar.Items[0], bazaar.Bazaar.Items[1]
	if price, err := stack.Price.AsVariant1(); err != nil || price != 830000 || stack.Quantity != 25 || len(stack.Uids) != 0 || stack.Type != models.TornInventoryItemType("Drug") {
		t.Fatalf("stacked item: %#v %v", stack, err)
	}
	if _, err := stack.ItemDetails.AsVariant2(); err != nil {
		t.Fatalf("null item_details: %v", err)
	}
	if _, err := knife.Price.AsVariant2(); err != nil || len(knife.Uids) != 2 || knife.Uids[1].Uid != 10000000002 || knife.Uids[1].Price != 960000 {
		t.Fatalf("priced uids: %#v %v", knife, err)
	}
	details, err := knife.ItemDetails.AsVariant1()
	if err != nil {
		t.Fatal(err)
	}
	stats, err := details.Stats.AsVariant1()
	if err != nil || stats.Quality.String() != "51.7" || string(stats.Armor.RawJSON()) != "null" {
		t.Fatalf("stats: %#v %v", stats, err)
	}
	if _, err := details.Rarity.AsVariant2(); err != nil || len(details.Bonuses) != 0 {
		t.Fatalf("null rarity: %v", err)
	}
	assertRoundTrip(t, payload, bazaar)
	var empty models.UserBazaarResponse
	if err := json.Unmarshal(fixture(t, "user_bazaar_empty"), &empty); err != nil || empty.Bazaar.IsOpen || !empty.Bazaar.Exists || len(empty.Bazaar.Items) != 0 {
		t.Fatalf("empty bazaar: %#v %v", empty, err)
	}

	payload = fixture(t, "user_display")
	var display models.UserDisplayResponse
	if err := json.Unmarshal(payload, &display); err != nil {
		t.Fatal(err)
	}
	if len(display.Display.Items) != 3 || display.Display.Items[0].Circulation != 28795 {
		t.Fatalf("display: %#v", display.Display)
	}
	weapon := display.Display.Items[2]
	wd, err := weapon.ItemDetails.AsVariant1()
	if err != nil || len(weapon.Uids) != 1 || weapon.Uids[0] != 10000000000 || len(wd.Bonuses) != 1 || wd.Bonuses[0].Title != "Empower" {
		t.Fatalf("display weapon: %#v %v", weapon, err)
	}
	if rarity, err := wd.Rarity.AsVariant1(); err != nil || rarity != models.UserArmouryItemDetailsRarityVariant1Yellow || !rarity.IsKnown() {
		t.Fatalf("rarity %q %v", rarity, err)
	}
	if ws, err := wd.Stats.AsVariant1(); err != nil || string(ws.Armor.RawJSON()) != "null" {
		t.Fatalf("display stats: %v", err)
	}
	link, err := display.Metadata.Links.Next.AsVariant1()
	if next, perr := url.Parse(link); err != nil || perr != nil || next.Query().Get("offset") != "3" {
		t.Fatalf("offset next link %q: %v", link, err)
	}
	assertRoundTrip(t, payload, display)
	for _, invalid := range []string{
		`{"bazaar":{"exists":true,"is_open":true}}`,
		`{"bazaar":{"exists":true,"is_open":true,"items":[{"id":1,"uids":[{"uid":1}],"name":"x","type":"Melee","quantity":1,"price":null,"market_price":1,"item_details":null}]}}`,
		`{"bazaar":{"exists":true,"is_open":true,"items":[{"id":1,"uids":[],"name":"x","type":"Melee","quantity":1,"price":"1","market_price":1,"item_details":null}]}}`,
	} {
		var out models.UserBazaarResponse
		if err := json.Unmarshal([]byte(strings.Replace(invalid, "}}", `},"_metadata":{"links":{"prev":null,"next":null}}}`, 1)), &out); err == nil {
			t.Errorf("accepted malformed bazaar: %s", invalid)
		}
	}
}

func TestAuctionHouseSamples(t *testing.T) {
	payload := fixture(t, "user_auctionhouse")
	if err := models.ValidateStrict("UserAuctionHouseResponse", payload); err != nil {
		t.Fatal(err)
	}
	var mine models.UserAuctionHouseResponse
	if err := json.Unmarshal(payload, &mine); err != nil {
		t.Fatal(err)
	}
	if len(mine.Auctionhouse) != 3 || mine.Auctionhouse[0].Buyer.ID != 1001 || mine.Auctionhouse[0].Bids != 6 {
		t.Fatalf("user auction house: %#v", mine.Auctionhouse)
	}
	weapon, err := mine.Auctionhouse[0].Item.AsVariant2()
	if err != nil || weapon.ID != 224 || weapon.Uid != 20000000039 || weapon.Name != "Swiss Army Knife" {
		t.Fatalf("weapon item: %#v %v", weapon, err)
	}
	assertRoundTrip(t, payload, mine)

	payload = fixture(t, "market_auctionhouse_ongoing")
	if err := models.ValidateStrict("AuctionHouseResponse", payload); err != nil {
		t.Fatal(err)
	}
	var ongoing models.AuctionHouseResponse
	if err := json.Unmarshal(payload, &ongoing); err != nil {
		t.Fatal(err)
	}
	if !ongoing.AuctionhouseTimestamp.Present || ongoing.AuctionhouseTimestamp.Value != 1795651880 || !ongoing.AuctionhouseDelay.Present || ongoing.AuctionhouseDelay.Value != 900 || len(ongoing.Auctionhouse) != 2 {
		t.Fatalf("ongoing cache fields: %#v %#v", ongoing.AuctionhouseTimestamp, ongoing.AuctionhouseDelay)
	}
	assertRoundTrip(t, payload, ongoing)
	// Completed listings omit both cache fields.
	var complete models.AuctionHouseResponse
	if err := json.Unmarshal([]byte(`{"auctionhouse":[],"_metadata":{"links":{"prev":null,"next":null}}}`), &complete); err != nil || complete.AuctionhouseTimestamp.Present || complete.AuctionhouseDelay.Present {
		t.Fatalf("complete listings: %#v %v", complete, err)
	}
	if err := json.Unmarshal([]byte(`{"auctionhouse":[],"auctionhouse_delay":"900","_metadata":{"links":{"prev":null,"next":null}}}`), &complete); err == nil {
		t.Fatal("accepted a string auctionhouse_delay")
	}
}

func TestHonorsAndMedalsCategories(t *testing.T) {
	basic := fixture(t, "user_honors_basic")
	honors := fixture(t, "user_honors_detailed")
	medals := fixture(t, "user_medals_detailed")
	if err := models.ValidateStrict("UserHonorsResponse", basic); err != nil {
		t.Fatal(err)
	}
	if err := models.ValidateStrict("UserHonorsDetailedResponse", honors); err != nil {
		t.Fatal(err)
	}
	if err := models.ValidateStrict("UserMedalsDetailedResponse", medals); err != nil {
		t.Fatal(err)
	}
	var detailed models.UserHonorsDetailedResponse
	if err := json.Unmarshal(honors, &detailed); err != nil {
		t.Fatal(err)
	}
	locked, unlocked := detailed.Honors[0], detailed.Honors[2]
	if progress, err := locked.Progress.AsVariant1(); err != nil || locked.IsUnlocked || !locked.IsTracked || progress.Current != 5 || progress.Target != 8 {
		t.Fatalf("locked honor: %#v %v", locked, err)
	}
	if _, err := locked.Timestamp.AsVariant2(); err != nil {
		t.Fatalf("locked honor timestamp: %v", err)
	}
	if ts, err := unlocked.Timestamp.AsVariant1(); err != nil || ts != 1764862259 || !unlocked.IsUnlocked || string(unlocked.Progress.RawJSON()) != "null" {
		t.Fatalf("unlocked honor: %#v %v", unlocked, err)
	}
	assertRoundTrip(t, honors, detailed)
	var medalList models.UserMedalsDetailedResponse
	if err := json.Unmarshal(medals, &medalList); err != nil || len(medalList.Medals) != 4 {
		t.Fatalf("medals: %v", err)
	}
	if p, err := medalList.Medals[0].Progress.AsVariant1(); err != nil || p.Current != 88 || p.Target != 90 || medalList.Medals[0].ID != 51 {
		t.Fatalf("medal progress: %#v %v", p, err)
	}
	if _, err := medalList.Medals[2].Progress.AsVariant2(); err != nil {
		t.Fatalf("unlocked medal progress: %v", err)
	}
	// The basic shape is unchanged: a detailed payload is not a basic one.
	var plain models.UserHonorsResponse
	if err := json.Unmarshal(basic, &plain); err != nil || len(plain.Honors) != 3 || plain.Honors[1].ID != 3 {
		t.Fatalf("basic honors: %#v %v", plain, err)
	}
	if err := json.Unmarshal(honors, &plain); err == nil {
		t.Fatal("detailed honors with null timestamps decoded as the basic shape")
	}
	if err := json.Unmarshal([]byte(`{"honors":[{"id":1,"name":"n","description":"d","is_unlocked":true,"is_tracked":false,"timestamp":1}]}`), &detailed); err == nil {
		t.Fatal("accepted a detailed honor without progress")
	}
	// DecodeOperation keeps the exact contract: a union of both shapes.
	for _, tt := range []struct {
		payload []byte
		which   int
	}{{basic, 1}, {honors, 2}} {
		decoded, err := torn.DecodeOperation("getMyHonors", tt.payload)
		if err != nil {
			t.Fatal(err)
		}
		body, ok := decoded.(*models.GetMyHonorsResponseBody)
		if !ok || body.Which() != tt.which {
			t.Fatalf("DecodeOperation: %T %v", decoded, decoded)
		}
	}

	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path+"?"+r.URL.RawQuery)
		switch {
		case r.URL.Path == "/user/honors" && r.URL.Query().Get("cat") != "" && r.URL.Query().Get("cat") != "all":
			w.Write(honors)
		case r.URL.Path == "/user/honors" || r.URL.Path == "/user" && r.URL.Query().Get("selections") == "honors":
			w.Write(basic)
		case r.URL.Path == "/user/medals":
			w.Write(medals)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	got, _, err := c.GetMyHonors(ctx, torn.GetMyHonorsParams{})
	if err != nil || len(got.Honors) != 3 {
		t.Fatalf("GetMyHonors: %v", err)
	}
	all := models.UserHonorsCategoryAll
	if _, _, err := c.GetMyHonors(ctx, torn.GetMyHonorsParams{Cat: &all}); err != nil {
		t.Fatalf("GetMyHonors cat=all: %v", err)
	}
	crimes := models.UserHonorsCategoryCrimes
	var validation *torn.ValidationError
	if _, _, err := c.GetMyHonors(ctx, torn.GetMyHonorsParams{Cat: &crimes}); !errors.As(err, &validation) || !strings.Contains(err.Error(), "GetMyHonorsDetailed") {
		t.Fatalf("GetMyHonors with a category: %v", err)
	}
	if _, _, err := c.GetMyHonorsDetailed(ctx, torn.GetMyHonorsParams{}); !errors.As(err, &validation) {
		t.Fatalf("GetMyHonorsDetailed without a category: %v", err)
	}
	if _, _, err := c.GetMyHonorsDetailed(ctx, torn.GetMyHonorsParams{Cat: &all}); !errors.As(err, &validation) {
		t.Fatalf("GetMyHonorsDetailed cat=all: %v", err)
	}
	full, _, err := c.GetMyHonorsDetailed(ctx, torn.GetMyHonorsParams{Cat: &crimes})
	if err != nil || len(full.Honors) != 4 {
		t.Fatalf("GetMyHonorsDetailed: %v", err)
	}
	latest := models.UserMedalsCategoryLatest
	m, _, err := c.GetMyMedalsDetailed(ctx, torn.GetMyMedalsParams{Cat: &latest})
	if err != nil || len(m.Medals) != 4 {
		t.Fatalf("GetMyMedalsDetailed: %v", err)
	}
	if want := []string{"/user/honors?", "/user/honors?cat=all", "/user/honors?cat=crimes", "/user/medals?cat=latest"}; !reflect.DeepEqual(requests, want) {
		t.Fatalf("requests %v; want %v", requests, want)
	}
	// The default-shape selection keeps its typed helper and batch token.
	helper, _, err := c.UserHonors(ctx, nil, torn.RequestOptions{})
	if err != nil || len(helper.Honors) != 3 || requests[len(requests)-1] != "/user?selections=honors" {
		t.Fatalf("UserHonors helper: %v %v", err, requests)
	}
	var _ torn.Selection[torn.UserResource, models.UserHonorsResponse] = torn.UserSelections.Honors
	var _ torn.Selection[torn.UserResource, models.UserMedalsResponse] = torn.UserSelections.Medals
}

func TestKeyInfoAccessFlags(t *testing.T) {
	payload := fixture(t, "key_info")
	if err := models.ValidateStrict("KeyInfoResponse", payload); err != nil {
		t.Fatal(err)
	}
	var info models.KeyInfoResponse
	if err := json.Unmarshal(payload, &info); err != nil {
		t.Fatal(err)
	}
	access := info.Info.Access
	if !access.SensitiveData || access.LegacyPermissions || access.Level != 4 {
		t.Fatalf("key access: %#v", access)
	}
	assertRoundTrip(t, payload, info)
	for _, flag := range []string{`"sensitive_data": true,`, `"legacy_permissions": false,`} {
		var out models.KeyInfoResponse
		if err := json.Unmarshal([]byte(strings.Replace(string(payload), flag, "", 1)), &out); err == nil {
			t.Errorf("accepted key info without %s", flag)
		}
	}
	var out models.KeyInfoResponse
	if err := json.Unmarshal([]byte(strings.Replace(string(payload), `"sensitive_data": true`, `"sensitive_data": "yes"`, 1)), &out); err == nil {
		t.Error("accepted a string sensitive_data")
	}
}

func TestRankedWarTemplate(t *testing.T) {
	payload := fixture(t, "faction_rankedwars")
	if err := models.ValidateStrict("FactionRankedWarResponse", payload); err != nil {
		t.Fatal(err)
	}
	var response models.FactionRankedWarResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	named, plain := response.Rankedwars[0].Template, response.Rankedwars[1].Template
	mode, err := named.Mode.AsVariant1()
	if err != nil {
		t.Fatal(err)
	}
	if known, err := mode.AsVariant1(); err != nil || known != models.FactionRankedWarModeVariant1TugOfWar || !known.IsKnown() {
		t.Fatalf("mode %q %v", known, err)
	}
	if len(named.Rules) != 1 {
		t.Fatalf("rules: %v", named.Rules)
	}
	if rule, err := named.Rules[0].AsVariant1(); err != nil || rule != models.FactionRankedWarRuleVariant1DayWar {
		t.Fatalf("rule %q %v", rule, err)
	}
	if _, err := plain.Mode.AsVariant2(); err != nil || len(plain.Rules) != 0 {
		t.Fatalf("null mode: %s %v", plain.Mode.RawJSON(), err)
	}
	assertRoundTrip(t, payload, response)
	// Modes and rules are open strings: new ones decode as plain strings.
	var template models.FactionRankedWarTemplate
	if err := json.Unmarshal([]byte(`{"mode":"Blitz","rules":["Frying Pans","No Medical"]}`), &template); err != nil {
		t.Fatal(err)
	}
	if m, _ := template.Mode.AsVariant1(); m.Matches(1) || m.Which() != 2 {
		t.Fatalf("open mode: %s", m.RawJSON())
	}
	if r, err := template.Rules[0].AsVariant1(); err != nil || r != models.FactionRankedWarRuleVariant1FryingPans {
		t.Fatalf("known rule %q %v", r, err)
	}
	if s, err := template.Rules[1].AsVariant2(); err != nil || s != "No Medical" || template.Rules[1].Matches(1) {
		t.Fatalf("open rule %q %v", s, err)
	}
	for _, invalid := range []string{`{"rules":[]}`, `{"mode":null}`, `{"mode":1,"rules":[]}`, `{"mode":null,"rules":"Day War"}`} {
		if err := json.Unmarshal([]byte(invalid), &template); err == nil {
			t.Errorf("accepted malformed template: %s", invalid)
		}
	}
	// template is required on ranked wars (required fields are enforced).
	var war models.FactionRankedWarDetails
	if err := json.Unmarshal([]byte(`{"id":1,"start":1,"end":0,"target":1,"winner":null,"factions":[]}`), &war); err == nil {
		t.Fatal("accepted a ranked war without template")
	}
}

func TestRecentEnumValues(t *testing.T) {
	type enumCase struct {
		schema   string
		values   []string
		nearMiss string
		known    func(string) bool
	}
	cases := []enumCase{
		{"FactionOcHistoryActionEnum", []string{"Joined", "Left", "Kicked", "RoleChanged", "Spawned", "ItemUsed", "ItemLost", "Jailed", "Hospitalized", "Injured", "Completed", "Failed", "Expired", "Payout", "PayoutReceived"}, "joined", func(s string) bool { return models.FactionOcHistoryActionEnum(s).IsKnown() }},
		{"FactionOcHistoryPayoutTypeEnum", []string{"money", "item"}, "Money", func(s string) bool { return models.FactionOcHistoryPayoutTypeEnum(s).IsKnown() }},
		{"FactionOcHistoryPayoutDestinationEnum", []string{"wallet", "balance"}, "Wallet", func(s string) bool { return models.FactionOcHistoryPayoutDestinationEnum(s).IsKnown() }},
		{"MarketAuctionHouseCategory", []string{"complete", "ongoing"}, "completed", func(s string) bool { return models.MarketAuctionHouseCategory(s).IsKnown() }},
		{"UserAuctionHouseCategory", []string{"all", "ongoing", "complete"}, "All", func(s string) bool { return models.UserAuctionHouseCategory(s).IsKnown() }},
		{"UserItemsCategory", []string{"All", "Melee", "Primary", "Energy Drink", "Supply Pack"}, "melee", func(s string) bool { return models.UserItemsCategory(s).IsKnown() }},
		{"UserHonorsCategory", []string{"all", "latest", "crimes", "misc"}, "Latest", func(s string) bool { return models.UserHonorsCategory(s).IsKnown() }},
		{"UserMedalsCategory", []string{"all", "latest", "level", "networth"}, "levels", func(s string) bool { return models.UserMedalsCategory(s).IsKnown() }},
	}
	for _, tt := range cases {
		for _, v := range tt.values {
			raw, _ := json.Marshal(v)
			if !tt.known(v) {
				t.Errorf("%s %q unknown", tt.schema, v)
			}
			if err := models.ValidateStrict(tt.schema, raw); err != nil {
				t.Errorf("strict %s %q: %v", tt.schema, v, err)
			}
		}
		// Near misses are unknown values, accepted tolerantly, rejected strictly.
		raw, _ := json.Marshal(tt.nearMiss)
		if tt.known(tt.nearMiss) || models.Validate(tt.schema, raw) != nil || models.ValidateStrict(tt.schema, raw) == nil {
			t.Errorf("%s near miss %q", tt.schema, tt.nearMiss)
		}
	}
	if len(models.FactionOcHistoryActionEnumValues()) != 15 || len(models.UserHonorsCategoryValues()) != 20 || len(models.UserMedalsCategoryValues()) != 9 {
		t.Fatal("enum inventories")
	}
	var action models.FactionOcHistoryActionEnum
	if err := json.Unmarshal([]byte(`"PayoutReceived"`), &action); err != nil || action != models.FactionOcHistoryActionEnumPayoutReceived {
		t.Fatalf("decode %q %v", action, err)
	}
	if !models.FactionRankedWarModeVariant1TugOfWar.IsKnown() || !models.FactionRankedWarRuleVariant1N50ReducedScoreRequirement.IsKnown() || models.FactionRankedWarRuleVariant1("Day war").IsKnown() {
		t.Fatal("ranked war template enums")
	}
	// Selection-name additions.
	for _, v := range []models.UserSelectionNameVariant1{models.UserSelectionNameVariant1Auctionhouse, models.UserSelectionNameVariant1Bazaar, models.UserSelectionNameVariant1Criminalrecord, models.UserSelectionNameVariant1Display, models.UserSelectionNameVariant1Itemmods, models.UserSelectionNameVariant1Organizedcrimes, models.UserSelectionNameVariant1Virus} {
		if !v.IsKnown() {
			t.Errorf("user selection %q", v)
		}
	}
	for _, v := range []models.FactionSelectionNameVariant1{models.FactionSelectionNameVariant1Dirtybombs, models.FactionSelectionNameVariant1Headlines, models.FactionSelectionNameVariant1Inventory, models.FactionSelectionNameVariant1Ochistory, models.FactionSelectionNameVariant1Warfare} {
		if !v.IsKnown() {
			t.Errorf("faction selection %q", v)
		}
	}
	if !models.TornSelectionNameVariant1Headlines.IsKnown() || !models.MarketSelectionNameVariant1Itemhistory.IsKnown() || !models.MarketSelectionNameVariant1Pointshistory.IsKnown() {
		t.Fatal("torn/market selection names")
	}
	// Values no longer in the spec stay sendable but report unknown.
	for _, dropped := range []interface{ IsKnown() bool }{models.UserSelectionNameVariant1("factionbalance"), models.UserSelectionNameVariant1("snapshot"), models.FactionSelectionNameVariant1("search"), models.CompanySelectionNameVariant1("snapshot")} {
		if dropped.IsKnown() {
			t.Errorf("dropped selection %v still known", dropped)
		}
	}
	for _, name := range models.SchemaNames() {
		if name == "UserFactionBalance" || name == "UserFactionBalanceResponse" {
			t.Errorf("%s is no longer an official schema", name)
		}
	}
}

func TestNewExactOperationsRequestPaths(t *testing.T) {
	fixtures := map[string]string{
		"/torn/headlines":           "torn_headlines",
		"/faction/headlines":        "faction_headlines",
		"/faction/123456/ochistory": "faction_ochistory",
		"/market/pointshistory":     "market_pointshistory",
		"/market/206/itemhistory":   "market_itemhistory",
		"/market/auctionhouse":      "market_auctionhouse_ongoing",
		"/user/auctionhouse":        "user_auctionhouse",
		"/user/bazaar":              "user_bazaar",
		"/user/display":             "user_display",
		"/user/7/display":           "user_display",
		"/user/criminalrecord":      "user_criminalrecord_v2",
		"/user/1/criminalrecord":    "user_criminalrecord_v2",
		"/user/honors":              "user_honors_detailed",
		"/key/info":                 "key_info",
		"/faction/rankedwars":       "faction_rankedwars",
	}
	var requests []*url.URL
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL)
		if r.URL.Query().Has("key") || r.Header.Get("Authorization") != "ApiKey mock-only" {
			t.Errorf("key must travel only in the Authorization header")
		}
		name, ok := fixtures[r.URL.Path]
		if !ok || name == "" {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Write(fixture(t, name))
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	check := func(path string, query url.Values) {
		t.Helper()
		last := requests[len(requests)-1]
		if last.Path != path || !reflect.DeepEqual(last.Query(), query) {
			t.Errorf("request %s; want %s?%s", last, path, query.Encode())
		}
	}
	keep := models.GetTornHeadlinesParamStriptagsFalse
	if h, _, err := c.GetTornHeadlines(ctx, torn.GetTornHeadlinesParams{Striptags: &keep}); err != nil || len(h.Headlines) != 3 {
		t.Fatalf("GetTornHeadlines: %v", err)
	}
	check("/torn/headlines", url.Values{"striptags": {"false"}})
	if h, _, err := c.GetMyFactionHeadlines(ctx, torn.GetMyFactionHeadlinesParams{}); err != nil || len(h.Headlines) != 2 {
		t.Fatalf("GetMyFactionHeadlines: %v", err)
	}
	check("/faction/headlines", url.Values{})
	if h, _, err := c.GetMyFactionOrganizedCrimeHistory(ctx, torn.GetMyFactionOrganizedCrimeHistoryParams{CrimeId: 123456}); err != nil || len(h.Ochistory.History) != 11 {
		t.Fatalf("GetMyFactionOrganizedCrimeHistory: %v", err)
	}
	check("/faction/123456/ochistory", url.Values{})
	limit := int64(500)
	if p, _, err := c.GetMarketPointsHistory(ctx, torn.GetMarketPointsHistoryParams{Limit: &limit}); err != nil || len(p.Pointshistory) != 4 {
		t.Fatalf("GetMarketPointsHistory: %v", err)
	}
	check("/market/pointshistory", url.Values{"limit": {"500"}})
	three, desc := int64(3), models.GetMarketItemHistoryParamSortDESC
	if p, _, err := c.GetMarketItemHistory(ctx, torn.GetMarketItemHistoryParams{ID: 206, Limit: &three, Sort: &desc}); err != nil || len(p.Itemhistory) != 4 {
		t.Fatalf("GetMarketItemHistory: %v", err)
	}
	check("/market/206/itemhistory", url.Values{"limit": {"3"}, "sort": {"DESC"}})
	// ApiLimit1000Default100 bounds the history limit to 1..1000.
	tooMany := int64(1001)
	var validation *torn.ValidationError
	if _, _, err := c.GetMarketItemHistory(ctx, torn.GetMarketItemHistoryParams{ID: 206, Limit: &tooMany}); !errors.As(err, &validation) {
		t.Fatalf("limit 1001: %v", err)
	}
	ongoing := models.MarketAuctionHouseCategoryOngoing
	if a, _, err := c.GetMarketAuctionHouse(ctx, torn.GetMarketAuctionHouseParams{Cat: &ongoing}); err != nil || !a.AuctionhouseDelay.Present {
		t.Fatalf("GetMarketAuctionHouse: %v", err)
	}
	check("/market/auctionhouse", url.Values{"cat": {"ongoing"}})
	if a, _, err := c.GetMyAuctionHouseListings(ctx, torn.GetMyAuctionHouseListingsParams{}); err != nil || len(a.Auctionhouse) != 3 {
		t.Fatalf("GetMyAuctionHouseListings: %v", err)
	}
	if b, _, err := c.GetMyBazaar(ctx, torn.GetMyBazaarParams{}); err != nil || len(b.Bazaar.Items) != 2 {
		t.Fatalf("GetMyBazaar: %v", err)
	}
	melee, offset := models.UserItemsCategoryMelee, int64(3)
	if d, _, err := c.GetMyDisplayCase(ctx, torn.GetMyDisplayCaseParams{Cat: &melee, Offset: &offset}); err != nil || len(d.Display.Items) != 3 {
		t.Fatalf("GetMyDisplayCase: %v", err)
	}
	check("/user/display", url.Values{"cat": {"Melee"}, "offset": {"3"}})
	seven, _ := models.NewUserDiscordPathIdVariant1(models.UserId(7))
	if _, _, err := c.GetUserDisplayCase(ctx, torn.GetUserDisplayCaseParams{ID: seven}); err != nil {
		t.Fatalf("GetUserDisplayCase: %v", err)
	}
	check("/user/7/display", url.Values{})
	if r, _, err := c.GetMyCriminalRecord(ctx, torn.GetMyCriminalRecordParams{}); err != nil || r.Criminalrecord.Which() != 1 {
		t.Fatalf("GetMyCriminalRecord: %v", err)
	}
	one, err := models.NewUserDiscordPathIdVariant1(models.UserId(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.GetUserCriminalRecord(ctx, torn.GetUserCriminalRecordParams{ID: one}); err != nil {
		t.Fatalf("GetUserCriminalRecord: %v", err)
	}
	check("/user/1/criminalrecord", url.Values{})
	crimes := models.UserHonorsCategoryCrimes
	if _, _, err := c.GetMyHonorsDetailed(ctx, torn.GetMyHonorsParams{Cat: &crimes}); err != nil {
		t.Fatalf("GetMyHonorsDetailed: %v", err)
	}
	check("/user/honors", url.Values{"cat": {"crimes"}})
	if k, _, err := c.GetKeyInfo(ctx, torn.GetKeyInfoParams{}); err != nil || !k.Info.Access.SensitiveData {
		t.Fatalf("GetKeyInfo: %v", err)
	}
	if w, _, err := c.GetMyFactionRankedWarsHistory(ctx, torn.GetMyFactionRankedWarsHistoryParams{}); err != nil || len(w.Rankedwars) != 2 {
		t.Fatalf("GetMyFactionRankedWars: %v", err)
	}
}

func TestHistoryAndDisplayPagersFollowNextLinks(t *testing.T) {
	var queries []url.Values
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		if r.URL.Query().Has("key") || r.Header.Get("Authorization") != "ApiKey mock-only" {
			t.Errorf("key must travel only in the Authorization header: %s", r.URL.RawQuery)
		}
		switch {
		case r.URL.Path == "/market/206/itemhistory" && r.URL.Query().Has("to"):
			w.Write([]byte(`{"itemhistory":[],"_metadata":{"links":{"prev":null,"next":null}}}`))
		case r.URL.Path == "/market/206/itemhistory":
			// The live link shape, re-pointed at the mock host with a key the
			// pager must drop.
			body := strings.Replace(string(fixture(t, "market_itemhistory")), `"next": null`, `"next": "https://api.torn.com/v2/market/206/itemhistory?&limit=3&sort=desc&to=1795305599&key=mock-only"`, 1)
			w.Write([]byte(strings.ReplaceAll(body, "https://api.torn.com/v2", srv.URL)))
		case r.URL.Path == "/user/display" && r.URL.Query().Get("offset") == "3":
			w.Write([]byte(`{"display":{"items":[]},"_metadata":{"links":{"prev":null,"next":null}}}`))
		case r.URL.Path == "/user/display":
			body := strings.Replace(string(fixture(t, "user_display")), "https://api.torn.com/v2/user/display?", srv.URL+"/user/display?key=mock-only&", 1)
			w.Write([]byte(body))
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	three := int64(3)
	history := c.GetMarketItemHistoryPager(torn.GetMarketItemHistoryParams{ID: 206, Limit: &three})
	first, ok, err := history.Next(ctx)
	if err != nil || !ok || len(first.Value.Itemhistory) != 4 {
		t.Fatalf("first history page: %v %v", ok, err)
	}
	if strings.Contains(first.Next, "key=") || !strings.Contains(first.Next, "to=1795305599") {
		t.Fatalf("exposed next link: %s", first.Next)
	}
	second, ok, err := history.Next(ctx)
	if err != nil || !ok || len(second.Value.Itemhistory) != 0 {
		t.Fatalf("second history page: %v %v", ok, err)
	}
	if _, ok, err := history.Next(ctx); ok || err != nil {
		t.Fatalf("history pager did not stop: %v %v", ok, err)
	}
	if len(queries) != 2 || queries[1].Get("to") != "1795305599" || queries[1].Get("limit") != "3" {
		t.Fatalf("history requests: %v", queries)
	}
	var entries int
	for entry, err := range c.GetMarketItemHistoryItems(ctx, torn.GetMarketItemHistoryParams{ID: 206, Limit: &three}) {
		if err != nil {
			t.Fatal(err)
		}
		if entry.Timestamp == 0 {
			t.Fatal("empty entry")
		}
		entries++
	}
	if entries != 4 {
		t.Fatalf("history items: %d", entries)
	}
	queries = nil
	display := c.GetMyDisplayCasePager(torn.GetMyDisplayCaseParams{Limit: &three})
	page, ok, err := display.Next(ctx)
	if err != nil || !ok || len(page.Value.Display.Items) != 3 || strings.Contains(page.Next, "key=") {
		t.Fatalf("first display page: %v %v %s", ok, err, page.Next)
	}
	if _, ok, err := display.Next(ctx); err != nil || !ok {
		t.Fatalf("second display page: %v %v", ok, err)
	}
	if len(queries) != 2 || queries[1].Get("offset") != "3" || queries[1].Get("cat") != "All" {
		t.Fatalf("display requests: %v", queries)
	}
	// The item iterator reaches the list nested under "display" and keeps
	// following the offset link.
	queries = nil
	var names []string
	for item, err := range c.GetMyDisplayCaseItems(ctx, torn.GetMyDisplayCaseParams{Limit: &three}) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, item.Name)
	}
	if len(names) != 3 || names[2] != "Diamond Bladed Knife" || len(queries) != 2 {
		t.Fatalf("display items: %v after %d requests", names, len(queries))
	}
}

// mergeSamples joins JSON objects as Torn joins the selections of one call.
func mergeSamples(t *testing.T, parts ...[]byte) []byte {
	t.Helper()
	merged := map[string]any{}
	for _, part := range parts {
		var m map[string]any
		if err := json.Unmarshal(part, &m); err != nil {
			t.Fatal(err)
		}
		for k, v := range m {
			merged[k] = v
		}
	}
	raw, _ := json.Marshal(merged)
	return raw
}

// typedPair executes a two-selection typed batch against a mock server and
// checks that it is one request with the expected path and selections.
func typedPair[R, A, B any](t *testing.T, first torn.Selection[R, A], second torn.Selection[R, B], body []byte, params map[string]any, path, selections string) (A, B) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != path || r.URL.Query().Get("selections") != selections {
			t.Errorf("batch request %s", r.URL)
		}
		w.Write(body)
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	batch, a := torn.NewBatch(first)
	b := torn.AddSelection(batch, second)
	if _, err := batch.Execute(context.Background(), c, params, torn.RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("batch made %d requests", calls)
	}
	va, err := a.Value()
	if err != nil {
		t.Fatalf("%s: %v", selections, err)
	}
	vb, err := b.Value()
	if err != nil {
		t.Fatalf("%s: %v", selections, err)
	}
	return va, vb
}

func TestNewSelectionsRouteAndBatch(t *testing.T) {
	doc := loadContract(t, torn.APIVersion)
	sample := func(schema string) []byte {
		raw, _ := json.Marshal(contractSample(doc.Components.Schemas[schema], doc.Components.Schemas, 1, 0))
		return raw
	}
	caps := map[string]torn.SelectionCapability{}
	for _, c := range torn.Capabilities() {
		caps[c.Resource+"/"+c.Name] = c
	}
	for _, tt := range []struct {
		key, path, schema, companion string
		params                       map[string]any
	}{
		{"torn/headlines", "/torn/headlines", "TornHeadlinesResponse", "calendar", nil},
		{"faction/headlines", "/faction/headlines", "FactionHeadlinesResponse", "basic", nil},
		{"faction/ochistory", "/faction/{crimeId}/ochistory", "FactionOcHistoryResponse", "timestamp", map[string]any{"crimeId": 123456}},
		{"market/pointshistory", "/market/pointshistory", "MarketPointsHistoryResponse", "timestamp", nil},
		{"market/itemhistory", "/market/{id}/itemhistory", "MarketItemHistoryResponse", "itemmarket", map[string]any{"id": 206}},
		{"user/auctionhouse", "/user/auctionhouse", "UserAuctionHouseResponse", "profile", nil},
		{"user/bazaar", "/user/bazaar", "UserBazaarResponse", "profile", nil},
		{"user/display", "/user/display", "UserDisplayResponse", "profile", nil},
		{"user/criminalrecord", "/user/criminalrecord", "UserCriminalRecordResponse", "profile", nil},
		{"user/honors", "/user/honors", "UserHonorsResponse", "medals", nil},
	} {
		c, ok := caps[tt.key]
		if !ok || !c.Generic || c.Legacy || c.Standalone || c.CSV || len(c.Endpoints) == 0 || c.Endpoints[0].Path != tt.path || c.Endpoints[0].Schema != tt.schema {
			t.Errorf("%s capability: %+v", tt.key, c)
			continue
		}
		resource, name, _ := strings.Cut(tt.key, "/")
		plan, err := torn.PlanSelections(resource, []string{name, tt.companion}, tt.params)
		if err != nil || len(plan.Calls) != 1 || plan.Calls[0].Operation.Path != "/"+resource || strings.Join(plan.Calls[0].Selections, ",") != name+","+tt.companion {
			t.Errorf("%s plan: %+v %v", tt.key, plan, err)
		}
	}
	// Removed and renamed selections are gone from the catalogue.
	for _, gone := range []string{"user/factionbalance", "user/itemmod", "faction/dirtbombs"} {
		if _, ok := caps[gone]; ok {
			t.Errorf("%s still catalogued", gone)
		}
	}
	// v1-era bazaar, display and criminalrecord are native v2 selections now.
	for _, native := range []string{"user/bazaar", "user/display", "user/criminalrecord"} {
		if caps[native].Legacy || caps[native].V2Fallback {
			t.Errorf("%s still legacy", native)
		}
	}

	profile := sample("UserProfileResponse")
	h, cal := typedPair(t, torn.TornSelections.Headlines, torn.TornSelections.Calendar, mergeSamples(t, fixture(t, "torn_headlines"), sample("TornCalendarResponse")), nil, "/torn", "headlines,calendar")
	if len(h.Headlines) != 3 || len(cal.Calendar.Events) == 0 {
		t.Fatal("torn headlines batch")
	}
	fh, basic := typedPair(t, torn.FactionSelections.Headlines, torn.FactionSelections.Basic, mergeSamples(t, fixture(t, "faction_headlines"), sample("FactionBasicResponse")), nil, "/faction", "headlines,basic")
	if len(fh.Headlines) != 2 || basic.Basic.ID == 0 {
		t.Fatal("faction headlines batch")
	}
	oc, _ := typedPair(t, torn.FactionSelections.Ochistory, torn.FactionSelections.Timestamp, mergeSamples(t, fixture(t, "faction_ochistory"), sample("TimestampResponse")), map[string]any{"crimeId": 123456}, "/faction", "ochistory,timestamp")
	if oc.Ochistory.CrimeId != 123456 {
		t.Fatal("ochistory batch")
	}
	ph, _ := typedPair(t, torn.MarketSelections.Pointshistory, torn.MarketSelections.Timestamp, mergeSamples(t, fixture(t, "market_pointshistory"), sample("TimestampResponse")), nil, "/market", "pointshistory,timestamp")
	if len(ph.Pointshistory) != 4 {
		t.Fatal("pointshistory batch")
	}
	ih, _ := typedPair(t, torn.MarketSelections.Itemhistory, torn.MarketSelections.Timestamp, mergeSamples(t, fixture(t, "market_itemhistory"), sample("TimestampResponse")), map[string]any{"id": 206}, "/market", "itemhistory,timestamp")
	if len(ih.Itemhistory) != 4 {
		t.Fatal("itemhistory batch")
	}
	ah, p := typedPair(t, torn.UserSelections.Auctionhouse, torn.UserSelections.Profile, mergeSamples(t, fixture(t, "user_auctionhouse"), profile), nil, "/user", "auctionhouse,profile")
	if len(ah.Auctionhouse) != 3 || p.Profile.ID == 0 {
		t.Fatal("auctionhouse batch")
	}
	bz, _ := typedPair(t, torn.UserSelections.Bazaar, torn.UserSelections.Profile, mergeSamples(t, fixture(t, "user_bazaar"), profile), nil, "/user", "bazaar,profile")
	if len(bz.Bazaar.Items) != 2 {
		t.Fatal("bazaar batch")
	}
	dc, _ := typedPair(t, torn.UserSelections.Display, torn.UserSelections.Profile, mergeSamples(t, fixture(t, "user_display"), profile), map[string]any{"id": 7}, "/user", "display,profile")
	if len(dc.Display.Items) != 3 {
		t.Fatal("display batch")
	}
	cr, _ := typedPair(t, torn.UserSelections.Criminalrecord, torn.UserSelections.Profile, mergeSamples(t, fixture(t, "user_criminalrecord_v2"), profile), nil, "/user", "criminalrecord,profile")
	if cr.Criminalrecord.Which() != 1 {
		t.Fatal("criminalrecord batch")
	}
	hn, _ := typedPair(t, torn.UserSelections.Honors, torn.UserSelections.Profile, mergeSamples(t, fixture(t, "user_honors_basic"), profile), nil, "/user", "honors,profile")
	if len(hn.Honors) != 3 {
		t.Fatal("honors batch")
	}
	// The selection tokens are typed with the native v2 models.
	var _ torn.Selection[torn.UserResource, models.UserBazaarResponse] = torn.UserSelections.Bazaar
	var _ torn.Selection[torn.UserResource, models.UserDisplayResponse] = torn.UserSelections.Display
	var _ torn.Selection[torn.UserResource, models.UserCriminalRecordResponse] = torn.UserSelections.Criminalrecord
}

func TestSelectionAliasesRequestRenamedSelections(t *testing.T) {
	doc := loadContract(t, torn.APIVersion)
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path+"?"+r.URL.RawQuery)
		schema := map[string]string{"/faction": "FactionWarfareDirtyBombsResponse", "/user": "UserItemModsResponse"}[r.URL.Path]
		raw, _ := json.Marshal(contractSample(doc.Components.Schemas[schema], doc.Components.Schemas, 1, 0))
		w.Write(raw)
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, _, err := c.FactionDirtbombs(ctx, nil, torn.RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.UserItemmod(ctx, nil, torn.RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RawFactionDirtbombs(ctx, nil, torn.RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RawUserItemmod(ctx, nil, torn.RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/faction?selections=dirtybombs", "/user?selections=itemmods", "/faction?selections=dirtybombs", "/user?selections=itemmods"}; !reflect.DeepEqual(requests, want) {
		t.Fatalf("requests %v; want %v", requests, want)
	}
}

// TestRankedWarTemplates covers the 6.22.0 endpoint: the exact operation, the
// typed resource helper (a capability selection) and a one-request batch.
func TestRankedWarTemplates(t *testing.T) {
	payload := fixture(t, "torn_rankedwartemplates")
	if err := models.ValidateStrict("TornRankedWarTemplatesResponse", payload); err != nil {
		t.Fatal(err)
	}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.RawQuery)
		if r.URL.Query().Get("selections") == "rankedwartemplates,timestamp" {
			w.Write([]byte(strings.TrimSuffix(strings.TrimSpace(string(payload)), "}") + `,"timestamp":1795000000}`))
			return
		}
		w.Write(payload)
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	exact, _, err := c.GetTornRankedWarTemplates(ctx, torn.GetTornRankedWarTemplatesParams{})
	if err != nil || len(exact.Rankedwartemplates.Modes) != 1 || len(exact.Rankedwartemplates.Rules) != 2 {
		t.Fatalf("exact: %+v %v", exact, err)
	}
	if d := exact.Rankedwartemplates.Modes[0].Description; d.WhichName() != "null" {
		t.Fatalf("null description: %s", d.WhichName())
	}
	if s, err := exact.Rankedwartemplates.Rules[1].Description.AsVariant1(); err != nil || !strings.HasPrefix(s, "If no faction") {
		t.Fatalf("description: %q %v", s, err)
	}
	helper, _, err := c.TornRankedwartemplates(ctx, nil, torn.RequestOptions{})
	if err != nil || helper.Rankedwartemplates.Rules[0].Name != "50% Reduced score requirement" {
		t.Fatalf("helper: %+v %v", helper, err)
	}
	batch, templates := torn.NewBatch(torn.TornSelections.Rankedwartemplates)
	ts := torn.AddSelection(batch, torn.TornSelections.Timestamp)
	if _, err := batch.Execute(ctx, c, nil, torn.RequestOptions{}); err != nil {
		t.Fatal(err)
	}
	if v, err := templates.Value(); err != nil || len(v.Rankedwartemplates.Modes) != 1 {
		t.Fatalf("batch slot: %v", err)
	}
	if v, err := ts.Value(); err != nil || v.Timestamp != 1795000000 {
		t.Fatalf("timestamp slot: %v", err)
	}
	want := []string{"/torn/rankedwartemplates?", "/torn?selections=rankedwartemplates", "/torn?selections=rankedwartemplates%2Ctimestamp"}
	if strings.Join(paths, " ") != strings.Join(want, " ") {
		t.Fatalf("requests %v want %v", paths, want)
	}
	if level, ok := torn.SelectionAccessLevel("torn", "rankedwartemplates"); !ok || level != torn.AccessPublic {
		t.Fatalf("selection access %q", level)
	}
	if !models.TornSelectionNameVariant1Rankedwartemplates.IsKnown() {
		t.Fatal("rankedwartemplates selection name")
	}
}

// TestInventoryAndDisplayCaseRequestShapes covers 6.22.0 request changes: getMyInventory needs
// cat, and the display case path id accepts a user id or a Discord id.
func TestInventoryAndDisplayCaseRequestShapes(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/user/inventory":
			w.Write([]byte(`{"inventory":{"items":[],"timestamp":1,"lastUpdated":1},"_metadata":{"links":{"next":null,"prev":null}}}`))
		default:
			w.Write(fixture(t, "user_display"))
		}
	}))
	defer srv.Close()
	c, err := torn.NewClient(torn.Config{APIKeys: []string{"mock-only"}, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, _, err := c.GetMyInventory(ctx, torn.GetMyInventoryParams{}); err == nil {
		t.Fatal("GetMyInventory without cat was sent")
	}
	_, _, _ = c.GetMyInventory(ctx, torn.GetMyInventoryParams{Cat: models.TornInventoryItemType("Melee")})
	discord, err := models.NewUserDiscordPathIdVariant2("123456789012345678")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.GetUserDisplayCase(ctx, torn.GetUserDisplayCaseParams{ID: discord}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !strings.HasPrefix(got[0], "/user/inventory?cat=Melee") || got[1] != "/user/123456789012345678/display?" {
		t.Fatalf("requests %v", got)
	}
	if q, _ := url.ParseQuery(strings.SplitN(got[0], "?", 2)[1]); q.Get("cat") != "Melee" {
		t.Fatalf("cat %v", q)
	}
}

// Strict unknown-property checks judge an allOf schema against the union of
// every branch's properties: a valid UserPropertyDetailsExtendedWithRent
// (UserPropertyBasicDetails + used_by/rented_by) is accepted strictly, alone
// and inside the property response, and an undocumented member is still
// reported.
func TestStrictAllOfUsesEveryBranch(t *testing.T) {
	doc := loadContract(t, torn.APIVersion)
	for variant := 0; variant < 3; variant++ {
		sample := contractSample(doc.Components.Schemas["UserPropertyDetailsExtendedWithRent"], doc.Components.Schemas, variant, 0).(map[string]any)
		sample["used_by"] = []any{map[string]any{"id": 1, "name": "a"}}
		sample["rented_by"] = map[string]any{"id": 2, "name": "b"}
		raw, _ := json.Marshal(sample)
		if err := models.ValidateStrict("UserPropertyDetailsExtendedWithRent", raw); err != nil {
			t.Fatalf("variant %d rejected strictly: %v\n%s", variant, err, raw)
		}
		var v models.UserPropertyDetailsExtendedWithRent
		if err := json.Unmarshal(raw, &v); err != nil || len(v.UsedBy) != 1 || len(v.AdditionalProperties) != 0 {
			t.Fatalf("decode: %v %+v", err, v.AdditionalProperties)
		}
		sample["surprise"] = true
		raw, _ = json.Marshal(sample)
		if err := models.ValidateStrict("UserPropertyDetailsExtendedWithRent", raw); err == nil || !strings.Contains(err.Error(), "surprise") {
			t.Fatalf("undocumented member not reported: %v", err)
		}
	}
	resp := contractSample(doc.Components.Schemas["PropertyPropertyResponse"], doc.Components.Schemas, 1, 0)
	raw, _ := json.Marshal(resp)
	if err := models.ValidateStrict("PropertyPropertyResponse", raw); err != nil {
		t.Fatalf("property response rejected strictly: %v\n%s", err, raw)
	}
}
