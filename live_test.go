package torn_test

import (
	"context"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	torn "github.com/swervelord/Torn-Go-SDK"
	"github.com/swervelord/Torn-Go-SDK/models"
)

type liveCounter struct{ sends atomic.Int32 }

func (c *liveCounter) RoundTrip(r *http.Request) (*http.Response, error) {
	c.sends.Add(1)
	return http.DefaultTransport.RoundTrip(r)
}

// liveTestKey reads TORN_API_KEY or the legacy TORN_LIVE_TEST_API_KEY.
func liveTestKey(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"TORN_API_KEY", "TORN_LIVE_TEST_API_KEY"} {
		if k := os.Getenv(name); k != "" {
			return k
		}
	}
	t.Skip("TORN_API_KEY (or TORN_LIVE_TEST_API_KEY) is not set")
	return ""
}

// This bounded opt-in test never records account data or the credential.
func TestLiveProfileJobOneRequest(t *testing.T) {
	key := liveTestKey(t)
	transport := &liveCounter{}
	c, e := torn.NewClient(torn.Config{APIKeys: []string{key}, HTTPClient: &http.Client{Transport: transport}, Attempts: 1})
	if e != nil {
		t.Fatal("live client configuration failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, e := torn.FetchPair(ctx, c, torn.UserSelections.Profile, torn.UserSelections.Job, nil, torn.RequestOptions{Attempts: 1, DisableFallback: true})
	if e != nil {
		t.Fatalf("live typed batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(result.Report.Calls) != 1 {
		t.Fatalf("batch used %d HTTP sends and %d successful calls", transport.sends.Load(), len(result.Report.Calls))
	}
	if result.First.Profile.ID <= 0 {
		t.Fatal("live typed profile ID was not populated")
	}
	t.Log("Typed profile and job decoded; exactly one actual HTTP request.")
}

// This bounded opt-in test needs at least a Limited key and logs no inventory data.
func TestLiveTravelInventoryAndJob(t *testing.T) {
	key := liveTestKey(t)
	transport := &liveCounter{}
	c, e := torn.NewClient(torn.Config{APIKeys: []string{key}, HTTPClient: &http.Client{Transport: transport}, Attempts: 1})
	if e != nil {
		t.Fatal("live client configuration failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	options := torn.RequestOptions{Attempts: 1, DisableFallback: true}
	result, e := torn.FetchPair(ctx, c, torn.UserSelections.Travelinventory, torn.UserSelections.Job, nil, options)
	if e != nil {
		t.Fatalf("live typed travel inventory batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(result.Report.Calls) != 1 {
		t.Fatalf("batch used %d HTTP sends and %d successful calls", transport.sends.Load(), len(result.Report.Calls))
	}
	if result.First.Travelinventory.Capacity.Base <= 0 {
		t.Fatal("live travel capacity was not populated")
	}
	exact, _, e := c.GetMyTravelInventory(ctx, torn.GetMyTravelInventoryParams{}, options)
	if e != nil {
		t.Fatalf("live exact travel inventory failed: %v", e)
	}
	if exact.Travelinventory.Capacity.Base != result.First.Travelinventory.Capacity.Base {
		t.Fatal("generic and exact travel capacity differ")
	}
	for _, slot := range exact.Travelinventory.Inventory {
		if _, e := slot.Item.AsVariant2(); e == nil {
			continue
		}
		if _, e := slot.Item.AsVariant1(); e != nil {
			t.Fatalf("live travel slot is neither null nor a typed item: %v", e)
		}
	}
	t.Logf("Typed travel inventory (%d slots) and job decoded via generic batch and exact endpoint.", len(exact.Travelinventory.Inventory))
}

// livePace is the gap before each live call: 0.7 s, or TORN_LIVE_PACE (a Go
// duration such as "3s") when several tools share the key's budget.
func livePace() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("TORN_LIVE_PACE")); err == nil && d > 0 {
		return d
	}
	return 700 * time.Millisecond
}

// liveAttempt paces live calls (livePace) and, because other tools share the
// key's 100 requests/minute budget, runs fn once more after 61 s when Torn
// answers code 5. fn builds its own client so the retry starts with a fresh
// key state and send counter.
func liveAttempt(t *testing.T, fn func() error) error {
	t.Helper()
	time.Sleep(livePace())
	err := fn()
	if code, ok := torn.Code(err); ok && code == torn.CodeTooManyRequests {
		t.Log("code 5; backing off 61 s")
		time.Sleep(61 * time.Second)
		err = fn()
	}
	return err
}

func newLiveClient(t *testing.T, key string) (*torn.Client, *liveCounter) {
	t.Helper()
	transport := &liveCounter{}
	c, e := torn.NewClient(torn.Config{APIKeys: []string{key}, HTTPClient: &http.Client{Transport: transport}, Attempts: 1})
	if e != nil {
		t.Fatal("live client configuration failed")
	}
	return c, transport
}

// Torn API 6.15.7: user/gym lists the unlocked gyms. Logs only counts.
func TestLiveGymUnlockedGyms(t *testing.T) {
	key := liveTestKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var result torn.Pair[models.UserGymResponse, models.UserJobResponse]
	var transport *liveCounter
	e := liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		result, err = torn.FetchPair(ctx, c, torn.UserSelections.Gym, torn.UserSelections.Job, nil, torn.RequestOptions{Attempts: 1, DisableFallback: true})
		return err
	})
	if e != nil {
		t.Fatalf("live typed gym batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(result.Report.Calls) != 1 {
		t.Fatalf("batch used %d HTTP sends and %d successful calls", transport.sends.Load(), len(result.Report.Calls))
	}
	gyms := result.First.Gym.UnlockedGyms
	if len(gyms) == 0 {
		t.Fatal("live unlocked_gyms is empty")
	}
	available := 0
	for _, g := range gyms {
		if g.ID <= 0 || g.Name == "" {
			t.Fatal("live unlocked gym without id or name")
		}
		if g.Available {
			available++
		}
	}
	t.Logf("Typed gym and job decoded in one request: %d unlocked gyms, %d available.", len(gyms), available)
}

// Torn API 6.15.7: torn/calendar activities carry earliest_start, latest_end
// and a required fixed_start_time. Also checks that comma-joined path ids
// (/torn/1,2/items) are accepted live.
func TestLiveTornCalendarAndMultiIDPath(t *testing.T) {
	key := liveTestKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	options := torn.RequestOptions{Attempts: 1, DisableFallback: true}
	var result torn.Pair[models.TornCalendarResponse, models.TimestampResponse]
	var transport *liveCounter
	e := liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		result, err = torn.FetchPair(ctx, c, torn.TornSelections.Calendar, torn.TornSelections.Timestamp, nil, options)
		return err
	})
	if e != nil {
		t.Fatalf("live typed calendar batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(result.Report.Calls) != 1 {
		t.Fatalf("batch used %d HTTP sends and %d successful calls", transport.sends.Load(), len(result.Report.Calls))
	}
	activities := append(append([]models.TornCalendarActivity(nil), result.First.Calendar.Competitions...), result.First.Calendar.Events...)
	if len(activities) == 0 {
		t.Fatal("live calendar is empty")
	}
	personal := 0
	for _, a := range activities {
		if a.EarliestStart <= 0 || a.LatestEnd <= 0 || a.Start <= 0 || a.End <= 0 {
			t.Fatal("live calendar activity without its time window")
		}
		if !a.FixedStartTime {
			personal++
		}
	}
	var items torn.GetTornItemsSpecificResponse
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		items, _, err = c.GetTornItemsSpecific(ctx, torn.GetTornItemsSpecificParams{Ids: []models.ItemId{1, 2}}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live /torn/1,2/items failed: %v", e)
	}
	// Only the result is asserted here: with a single shared key, a code 5 makes
	// the executor wait for the rate window and resend, which is a second
	// send of the same exact request, not a batching failure.
	if len(items.Items) != 2 {
		t.Fatalf("multi-id items: %d sends, %d items", transport.sends.Load(), len(items.Items))
	}
	t.Logf("Typed calendar decoded (%d activities, %d on personal time); /torn/1,2/items returned 2 items.", len(activities), personal)
}

// Torn API 6.15.7: racing/races accepts cat=available (races not yet started).
func TestLiveRacingRacesAvailable(t *testing.T) {
	key := liveTestKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	options := torn.RequestOptions{Attempts: 1, DisableFallback: true}
	available := models.RacingRacesCategoryEnumAvailable
	var exact torn.GetRacingRacesResponse
	var transport *liveCounter
	e := liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		exact, _, err = c.GetRacingRaces(ctx, torn.GetRacingRacesParams{Cat: &available}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live exact racing races failed: %v", e)
	}
	if transport.sends.Load() != 1 {
		t.Fatalf("exact races used %d HTTP sends", transport.sends.Load())
	}
	open := 0
	for _, race := range exact.Races {
		if _, err := race.Schedule.End.AsVariant2(); err == nil {
			open++
		} else if _, err := race.Schedule.End.AsVariant1(); err != nil {
			t.Fatalf("live race end is neither null nor a timestamp: %v", err)
		}
	}
	var result torn.Pair[models.RacingRacesResponse, models.TimestampResponse]
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		result, err = torn.FetchPair(ctx, c, torn.RacingSelections.Races, torn.RacingSelections.Timestamp, map[string]any{"cat": "available"}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live typed racing batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(result.Report.Calls) != 1 {
		t.Fatalf("batch used %d HTTP sends and %d successful calls", transport.sends.Load(), len(result.Report.Calls))
	}
	t.Logf("Available races decoded: %d exact (%d without an end time), %d via the generic batch.", len(exact.Races), open, len(result.First.Races))
}

// Torn API 6.21.0: torn/headlines batches with other torn selections and has
// an exact endpoint. Logs only counts.
func TestLiveTornHeadlines(t *testing.T) {
	key := liveTestKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	options := torn.RequestOptions{Attempts: 1, DisableFallback: true}
	var result torn.Pair[models.TornHeadlinesResponse, models.TimestampResponse]
	var transport *liveCounter
	e := liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		result, err = torn.FetchPair(ctx, c, torn.TornSelections.Headlines, torn.TornSelections.Timestamp, nil, options)
		return err
	})
	if e != nil {
		t.Fatalf("live typed headlines batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(result.Report.Calls) != 1 {
		t.Fatalf("batch used %d HTTP sends and %d successful calls", transport.sends.Load(), len(result.Report.Calls))
	}
	stripped := models.GetTornHeadlinesParamStriptagsTrue
	var exact torn.GetTornHeadlinesResponse
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		exact, _, err = c.GetTornHeadlines(ctx, torn.GetTornHeadlinesParams{Striptags: &stripped}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live exact headlines failed: %v", e)
	}
	for _, h := range exact.Headlines {
		if h.Headline == "" || h.Type == "" || h.StartAt <= 0 {
			t.Fatal("live headline without text, type or start")
		}
	}
	t.Logf("Headlines decoded: %d via the generic batch, %d exact (striptags=true).", len(result.First.Headlines), len(exact.Headlines))
}

// Torn API 6.21.0: market/pointshistory and market/{id}/itemhistory (daily
// price and circulation, nullable). Logs only counts.
func TestLiveMarketHistories(t *testing.T) {
	key := liveTestKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	options := torn.RequestOptions{Attempts: 1, DisableFallback: true}
	limit := int64(3)
	var points torn.GetMarketPointsHistoryResponse
	var transport *liveCounter
	e := liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		points, _, err = c.GetMarketPointsHistory(ctx, torn.GetMarketPointsHistoryParams{Limit: &limit}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live points history failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(points.Pointshistory) == 0 || len(points.Pointshistory) > 3 {
		t.Fatalf("points history: %d sends, %d entries", transport.sends.Load(), len(points.Pointshistory))
	}
	var result torn.Pair[models.MarketItemHistoryResponse, models.TimestampResponse]
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		result, err = torn.FetchPair(ctx, c, torn.MarketSelections.Itemhistory, torn.MarketSelections.Timestamp, map[string]any{"id": 206, "limit": 3}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live typed item history batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(result.Report.Calls) != 1 || len(result.First.Itemhistory) == 0 {
		t.Fatalf("item history batch: %d sends, %d calls, %d entries", transport.sends.Load(), len(result.Report.Calls), len(result.First.Itemhistory))
	}
	priced := 0
	for _, entry := range append(points.Pointshistory, result.First.Itemhistory...) {
		if entry.Timestamp <= 0 {
			t.Fatal("live history entry without timestamp")
		}
		if _, err := entry.Price.AsVariant1(); err == nil {
			priced++
		}
	}
	t.Logf("Points history (%d entries) and item 206 history (%d entries, one request) decoded; %d priced.", len(points.Pointshistory), len(result.First.Itemhistory), priced)
}

// Torn API 6.21.0: user bazaar, display, criminalrecord and auctionhouse are
// native v2 selections; one generic request carries all four (the key needs
// Limited access for bazaar and auctionhouse). Logs only counts.
func TestLiveUserNativeSelections(t *testing.T) {
	key := liveTestKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	options := torn.RequestOptions{Attempts: 1, DisableFallback: true}
	var transport *liveCounter
	var report torn.ExecutionReport
	var bazaar models.UserBazaarResponse
	var display models.UserDisplayResponse
	var record models.UserCriminalRecordResponse
	var auctions models.UserAuctionHouseResponse
	e := liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		batch, b := torn.NewBatch(torn.UserSelections.Bazaar)
		d := torn.AddSelection(batch, torn.UserSelections.Display)
		r := torn.AddSelection(batch, torn.UserSelections.Criminalrecord)
		a := torn.AddSelection(batch, torn.UserSelections.Auctionhouse)
		if report, err = batch.Execute(ctx, c, map[string]any{"limit": 3}, options); err != nil {
			return err
		}
		if bazaar, err = b.Value(); err != nil {
			return err
		}
		if display, err = d.Value(); err != nil {
			return err
		}
		if record, err = r.Value(); err != nil {
			return err
		}
		auctions, err = a.Value()
		return err
	})
	if e != nil {
		t.Fatalf("live typed user batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(report.Calls) != 1 {
		t.Fatalf("batch used %d HTTP sends and %d successful calls", transport.sends.Load(), len(report.Calls))
	}
	if record.Criminalrecord.Which() == 0 {
		t.Fatal("live criminal record matched neither version")
	}
	one, err := models.NewUserDiscordPathIdVariant1(models.UserId(1))
	if err != nil {
		t.Fatal(err)
	}
	var other torn.GetUserCriminalRecordResponse
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		other, _, err = c.GetUserCriminalRecord(ctx, torn.GetUserCriminalRecordParams{ID: one}, options)
		return err
	})
	if e != nil || other.Criminalrecord.Which() == 0 {
		t.Fatalf("live exact user/1/criminalrecord failed: %v", e)
	}
	t.Logf("One request decoded bazaar (%d items), display (%d items), criminal record (variant %d) and auction house (%d listings); user/1 record variant %d.",
		len(bazaar.Bazaar.Items), len(display.Display.Items), record.Criminalrecord.Which(), len(auctions.Auctionhouse), other.Criminalrecord.Which())
}

// Torn API 6.21.0: user/honors and user/medals take cat; a specific category
// returns the detailed shape. Also checks the ongoing auction house cache
// fields and the key/info sensitive_data flag. Logs only counts.
func TestLiveCategoriesAndKeyFlags(t *testing.T) {
	key := liveTestKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	options := torn.RequestOptions{Attempts: 1, DisableFallback: true}
	var transport *liveCounter
	latestHonors := models.UserHonorsCategoryLatest
	var honors torn.GetMyHonorsDetailedResponse
	e := liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		honors, _, err = c.GetMyHonorsDetailed(ctx, torn.GetMyHonorsParams{Cat: &latestHonors}, options)
		return err
	})
	if e != nil || len(honors.Honors) == 0 {
		t.Fatalf("live detailed honors failed: %v", e)
	}
	latestMedals := models.UserMedalsCategoryLatest
	var medals torn.GetMyMedalsDetailedResponse
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		medals, _, err = c.GetMyMedalsDetailed(ctx, torn.GetMyMedalsParams{Cat: &latestMedals}, options)
		return err
	})
	if e != nil || len(medals.Medals) == 0 {
		t.Fatalf("live detailed medals failed: %v", e)
	}
	ongoing, limit := models.MarketAuctionHouseCategoryOngoing, int64(2)
	var auctions torn.GetMarketAuctionHouseResponse
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		auctions, _, err = c.GetMarketAuctionHouse(ctx, torn.GetMarketAuctionHouseParams{Cat: &ongoing, Limit: &limit}, options)
		return err
	})
	if e != nil || !auctions.AuctionhouseTimestamp.Present || !auctions.AuctionhouseDelay.Present {
		t.Fatalf("live ongoing auction house: %v", e)
	}
	var info torn.GetKeyInfoResponse
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		info, _, err = c.GetKeyInfo(ctx, torn.GetKeyInfoParams{}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live key info failed: %v", e)
	}
	if transport.sends.Load() != 1 {
		t.Fatalf("key info used %d HTTP sends", transport.sends.Load())
	}
	t.Logf("Detailed honors (%d) and medals (%d) decoded; ongoing auction house delay %d s; key sensitive_data=%v.", len(honors.Honors), len(medals.Medals), auctions.AuctionhouseDelay.Value, info.Info.Access.SensitiveData)
}

// Torn API 6.21.0: faction/headlines and faction/{crimeId}/ochistory need a
// key with faction API access; code 7 (no faction) skips. Logs only counts.
func TestLiveFactionHeadlinesAndOcHistory(t *testing.T) {
	key := liveTestKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	options := torn.RequestOptions{Attempts: 1, DisableFallback: true}
	var result torn.Pair[models.FactionHeadlinesResponse, models.TimestampResponse]
	var transport *liveCounter
	e := liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		result, err = torn.FetchPair(ctx, c, torn.FactionSelections.Headlines, torn.FactionSelections.Timestamp, nil, options)
		return err
	})
	if code, ok := torn.Code(e); ok && code == torn.CodeIncorrectIdEntityRelation {
		t.Skip("code 7: the key owner has no faction")
	}
	if e != nil {
		t.Fatalf("live typed faction headlines batch failed: %v", e)
	}
	if transport.sends.Load() != 1 || len(result.Report.Calls) != 1 {
		t.Fatalf("batch used %d HTTP sends and %d successful calls", transport.sends.Load(), len(result.Report.Calls))
	}
	var crimes torn.GetMyFactionOrganizedCrimesResponse
	limit := int64(1)
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		crimes, _, err = c.GetMyFactionOrganizedCrimes(ctx, torn.GetMyFactionOrganizedCrimesParams{Limit: &limit}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live faction crimes failed: %v", e)
	}
	if len(crimes.Crimes) == 0 {
		t.Skip("the faction has no organized crimes")
	}
	var history torn.GetMyFactionOrganizedCrimeHistoryResponse
	e = liveAttempt(t, func() (err error) {
		var c *torn.Client
		c, transport = newLiveClient(t, key)
		history, _, err = c.GetMyFactionOrganizedCrimeHistory(ctx, torn.GetMyFactionOrganizedCrimeHistoryParams{CrimeId: crimes.Crimes[0].ID}, options)
		return err
	})
	if e != nil {
		t.Fatalf("live organized crime history failed: %v", e)
	}
	t.Logf("Faction headlines (%d) and organized crime history (%d entries) decoded.", len(result.First.Headlines), len(history.Ochistory.History))
}
