// Package tornmock is the mock-client factory of the consumer test kit:
// it wires a scripted torntest.Transport and a virtual
// torntest.Clock into a torn.Client with deterministic (jitter-free) retries.
//
//	client, mock, clock, err := tornmock.New([]string{"test-key"}, torntest.JSON(200, `{"timestamp":1}`))
package tornmock

import (
	"net/http"
	"time"

	torn "github.com/swervelord/Torn-Go-SDK"
	"github.com/swervelord/Torn-Go-SDK/torntest"
)

// Start is the virtual clock's start time.
var Start = time.Unix(1_700_000_000, 0).UTC()

// New returns a client for keys whose requests are answered by responses in
// order. configure, when given, adjusts the configuration before the client
// is built (HTTPClient, Scheduler and Jitter are preset).
func New(keys []string, responses []torntest.Response, configure ...func(*torn.Config)) (*torn.Client, *torntest.Transport, *torntest.Clock, error) {
	clock := torntest.NewClock(Start)
	mock := torntest.NewTransport(responses...)
	mock.Clock = clock
	cfg := torn.Config{APIKeys: keys, HTTPClient: &http.Client{Transport: mock}, Scheduler: clock, Jitter: torn.JitterNone}
	for _, f := range configure {
		f(&cfg)
	}
	client, err := torn.NewClient(cfg)
	return client, mock, clock, err
}
