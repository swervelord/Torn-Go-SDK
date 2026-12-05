package tornmock

import (
	"context"
	"testing"
	"time"

	torn "github.com/swervelord/Torn-Go-SDK"
	"github.com/swervelord/Torn-Go-SDK/torntest"
)

func TestNew(t *testing.T) {
	client, mock, clock, err := New([]string{"test-key-0001"}, []torntest.Response{torntest.TornError(17, "backend"), torntest.JSON(200, `{"timestamp":1}`)}, func(c *torn.Config) { c.RetryDelay = time.Second })
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := client.GetTornTimestamp(context.Background(), torn.GetTornTimestampParams{})
	if err != nil || got.Timestamp != 1 {
		t.Fatal(got, err)
	}
	mock.AssertSent(t, 2)
	mock.AssertRequest(t, 1, "/v2/torn/timestamp")
	if s := clock.Sleeps(); len(s) != 1 || s[0] != time.Second {
		t.Fatalf("deterministic backoff: %v", s)
	}
}
