package torn_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	torn "github.com/swervelord/Torn-Go-SDK"
)

// TestOperationMetadataMatchesOfficialContract checks every operation of the
// pinned OpenAPI document against the generated metadata: stability, the key
// access level of its ApiKey parameter and the shared access-level table.
func TestOperationMetadataMatchesOfficialContract(t *testing.T) {
	data, err := os.ReadFile("spec/openapi-" + torn.APIVersion + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			ID         string `json:"operationId"`
			Stability  string `json:"x-stability"`
			Parameters []struct {
				Ref string `json:"$ref"`
			}
		}
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	var shared struct {
		SpecVersion string `json:"spec_version"`
		Operations  map[string]struct{ Access string }
	}
	sharedData, err := os.ReadFile("spec/shared/access-levels.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(sharedData, &shared); err != nil {
		t.Fatal(err)
	}
	if len(shared.Operations) != 249 || shared.SpecVersion != torn.APIVersion {
		t.Fatalf("shared access levels: %d operations, spec %q", len(shared.Operations), shared.SpecVersion)
	}
	count := 0
	levels := map[string]int{}
	for _, methods := range doc.Paths {
		for _, op := range methods {
			if op.ID == "" {
				continue
			}
			count++
			access := ""
			for _, p := range op.Parameters {
				if name := strings.TrimPrefix(p.Ref, "#/components/parameters/ApiKey"); name != p.Ref {
					access = strings.ToLower(name)
				}
			}
			levels[access]++
			got, ok := torn.MetadataForOperation(op.ID)
			if !ok || got.Stability != op.Stability || string(got.AccessLevel) != access || shared.Operations[op.ID].Access != access {
				t.Errorf("%s metadata: %#v, %v; want %q / %q", op.ID, got, ok, op.Stability, access)
			}
		}
	}
	if count != 249 || len(torn.Operations) != 249 {
		t.Fatalf("metadata inventory: %d spec, %d SDK", count, len(torn.Operations))
	}
	if levels[""] != 0 || levels["public"] == 0 || levels["minimal"] == 0 || levels["limited"] == 0 || levels["full"] == 0 {
		t.Fatalf("access level inventory: %v", levels)
	}
	for id, want := range map[string]torn.OperationMetadata{
		"getTornRankedWarTemplates":         {AccessLevel: torn.AccessPublic, ResponseSchema: "TornRankedWarTemplatesResponse", Path: "/torn/rankedwartemplates"},
		"getMyTravelInventory":              {AccessLevel: torn.AccessLimited, ResponseSchema: "UserTravelInventoryResponse", Path: "/user/travelinventory"},
		"getMyGym":                          {AccessLevel: torn.AccessMinimal, ResponseSchema: "UserGymResponse", Path: "/user/gym"},
		"getMyItemModsInformation":          {AccessLevel: torn.AccessMinimal},
		"getMyPerks":                        {AccessLevel: torn.AccessMinimal},
		"getTornHalloween":                  {AccessLevel: torn.AccessPublic},
		"getTornCalendar":                   {AccessLevel: torn.AccessPublic, ResponseSchema: "TornCalendarResponse", Path: "/torn/calendar"},
		"getRacingRaces":                    {AccessLevel: torn.AccessPublic, Paginated: true, ResponseSchema: "RacingRacesResponse", Path: "/racing/races"},
		"getMyLogs":                         {AccessLevel: torn.AccessFull, Paginated: true, ResponseSchema: "UserLogsResponse", Path: "/user/log"},
		"getMyFactionReports":               {AccessLevel: torn.AccessLimited, Paginated: true, ResponseSchema: "ReportsResponse", Path: "/faction/reports"},
		"getTornHeadlines":                  {AccessLevel: torn.AccessPublic, ResponseSchema: "TornHeadlinesResponse", Path: "/torn/headlines"},
		"getMyFactionHeadlines":             {AccessLevel: torn.AccessMinimal, ResponseSchema: "FactionHeadlinesResponse", Path: "/faction/headlines"},
		"getMyFactionOrganizedCrimeHistory": {AccessLevel: torn.AccessLimited, ResponseSchema: "FactionOcHistoryResponse", Path: "/faction/{crimeId}/ochistory"},
		"getMarketPointsHistory":            {AccessLevel: torn.AccessPublic, Paginated: true, ResponseSchema: "MarketPointsHistoryResponse", Path: "/market/pointshistory"},
		"getMarketItemHistory":              {AccessLevel: torn.AccessPublic, Paginated: true, ResponseSchema: "MarketItemHistoryResponse", Path: "/market/{id}/itemhistory"},
		"getMyAuctionHouseListings":         {AccessLevel: torn.AccessLimited, Paginated: true, ResponseSchema: "UserAuctionHouseResponse", Path: "/user/auctionhouse"},
		"getMyBazaar":                       {AccessLevel: torn.AccessLimited, Paginated: true, ResponseSchema: "UserBazaarResponse", Path: "/user/bazaar"},
		"getMyDisplayCase":                  {AccessLevel: torn.AccessPublic, Paginated: true, ResponseSchema: "UserDisplayResponse", Path: "/user/display"},
		"getUserDisplayCase":                {AccessLevel: torn.AccessPublic, Paginated: true, ResponseSchema: "UserDisplayResponse", Path: "/user/{id}/display"},
		"getMyCriminalRecord":               {AccessLevel: torn.AccessPublic, ResponseSchema: "UserCriminalRecordResponse", Path: "/user/criminalrecord"},
		"getUserCriminalRecord":             {AccessLevel: torn.AccessPublic, ResponseSchema: "UserCriminalRecordResponse", Path: "/user/{id}/criminalrecord"},
		"getMyHonors":                       {AccessLevel: torn.AccessMinimal, ResponseSchema: "GetMyHonorsResponseBody", Path: "/user/honors"},
		"getMyMedals":                       {AccessLevel: torn.AccessPublic, ResponseSchema: "GetMyMedalsResponseBody", Path: "/user/medals"},
		"getMyRevives":                      {AccessLevel: torn.AccessMinimal, Paginated: true, ResponseSchema: "RevivesResponse", Path: "/user/revives"},
		"getMyFactionRevivesSimplified":     {AccessLevel: torn.AccessMinimal, Paginated: true, ResponseSchema: "RevivesFullResponse", Path: "/faction/revivesFull"},
	} {
		got, ok := torn.MetadataForOperation(id)
		// Stability is checked against the spec above; only the fields a case
		// names are compared.
		want.Stability = got.Stability
		if want.ResponseSchema == "" {
			want.ResponseSchema, want.Path, want.Paginated, want.CacheTTLSeconds = got.ResponseSchema, got.Path, got.Paginated, got.CacheTTLSeconds
		}
		if !ok || got != want {
			t.Errorf("%s metadata: %#v; want %#v", id, got, want)
		}
	}
	for _, sel := range [][2]string{{"user", "revives"}, {"user", "revivesfull"}, {"faction", "revives"}, {"faction", "revivesfull"}} {
		if level, ok := torn.SelectionAccessLevel(sel[0], sel[1]); !ok || level != torn.AccessMinimal {
			t.Errorf("%s/%s access %q", sel[0], sel[1], level)
		}
	}
	for id, seconds := range map[string]int{"getMyInventory": 900, "getMyFactionInventory": 300} {
		got, ok := torn.MetadataForOperation(id)
		if !ok || got.CacheTTLSeconds != seconds {
			t.Errorf("%s cache: %#v", id, got)
		}
	}
	if torn.UserInventoryCacheTTLSeconds != 900 || torn.FactionInventoryCacheTTLSeconds != 300 {
		t.Fatal("cache TTL constants")
	}
	if _, ok := torn.MetadataForOperation("unknown"); ok {
		t.Fatal("unknown operation metadata accepted")
	}
	// Upstream spellings are kept as published.
	if got, _ := torn.MetadataForOperation("getMyHalloween"); got.Stability != "Untable" {
		t.Fatalf("getMyHalloween stability %q", got.Stability)
	}
}

func TestVersions(t *testing.T) {
	if torn.APIVersion != "6.22.0" || torn.SpecVersion != torn.APIVersion || torn.SDKVersion != "1.0.0" {
		t.Fatalf("versions %q %q %q", torn.APIVersion, torn.SpecVersion, torn.SDKVersion)
	}
}
