package tornutil

import (
	"testing"
	"time"
)

func TestLinks(t *testing.T) {
	for got, want := range map[string]string{
		ProfileURL(4):        "https://www.torn.com/profiles.php?XID=4",
		AttackURL(4):         "https://www.torn.com/loader.php?sid=attack&user2ID=4",
		FactionURL(9):        "https://www.torn.com/factions.php?step=profile&ID=9",
		CompanyURL(5):        "https://www.torn.com/joblist.php#/p=corpinfo&ID=5",
		BazaarURL(4):         "https://www.torn.com/bazaar.php?userId=4",
		ItemMarketURL(206):   "https://www.torn.com/page.php?sid=ItemMarket#/market/view=search&itemID=206",
		TradeURL(7):          "https://www.torn.com/trade.php#step=view&ID=7",
		ForumThreadURL(2, 3): "https://www.torn.com/forums.php#/p=threads&f=2&t=3",
		PropertyURL(8):       "https://www.torn.com/properties.php#/p=propertyinfo&ID=8",
		SearchURL("a b"):     "https://www.torn.com/page.php?sid=UserList&searchname=a+b",
		UserSearchURL("x&y"): "https://www.torn.com/page.php?sid=UserList&searchname=x%26y",
		SendMessageURL(4):    "https://www.torn.com/messages.php?p=compose&XID=4",
	} {
		if got != want {
			t.Errorf("%s != %s", got, want)
		}
	}
}

func TestTimestamps(t *testing.T) {
	ts := int64(1_700_000_000)
	if got := FromTimestamp(ts); got.Location() != time.UTC || ToTimestamp(got) != ts {
		t.Fatal(got)
	}
	// 0 is the Unix epoch and negative timestamps are allowed.
	if got := FromTimestamp(0); !got.Equal(time.Unix(0, 0)) || got.IsZero() || got.Location() != time.UTC || ToTimestamp(got) != 0 || ToTimestamp(time.Time{}) != 0 {
		t.Fatal("zero")
	}
	if got := FromTimestamp(-86400); got.Format(time.DateOnly) != "1969-12-31" || ToTimestamp(got) != -86400 {
		t.Fatal(got)
	}
	local := time.Date(2026, 10, 31, 1, 2, 3, 0, time.FixedZone("x", 3600))
	if FormatTCT(local) != "00:02:03 - 31/10/26" || TCT(local).Location() != time.UTC {
		t.Fatal(FormatTCT(local))
	}
	if Until(ts+60, time.Unix(ts, 0)) != time.Minute {
		t.Fatal("until")
	}
}

func TestTCTHelpers(t *testing.T) {
	at := time.Date(2026, 11, 30, 23, 59, 58, 500_000_000, time.FixedZone("x", -5*3600)) // 04:59:58.5 TCT on 1 Dec
	if TCTClock(at) != "04:59:58" || TCTDateTime(at) != "04:59:58 - 01/12/26" {
		t.Fatal(TCTClock(at), TCTDateTime(at))
	}
	if got := TCTStartOfDay(at); !got.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(got)
	}
	if got := NextTCTMidnight(at); !got.Equal(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(got)
	}
	midnight := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	if !NextTCTMidnight(midnight).Equal(midnight.AddDate(0, 0, 1)) || MsUntilTCTMidnight(midnight.Add(-1500*time.Millisecond)) != 1500 {
		t.Fatal("midnight boundary")
	}
	if NowTCT().Location() != time.UTC {
		t.Fatal("NowTCT")
	}
}
