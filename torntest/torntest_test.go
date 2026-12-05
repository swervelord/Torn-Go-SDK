package torntest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClockAndTransport(t *testing.T) {
	clock := NewClock(time.Unix(0, 0))
	if err := clock.Sleep(context.Background(), time.Second); err != nil || clock.Now() != time.Unix(1, 0) || len(clock.Sleeps()) != 1 {
		t.Fatal("clock")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if clock.Sleep(ctx, time.Second) == nil {
		t.Fatal("cancelled sleep")
	}
	mock := NewTransport(JSON(200, map[string]any{"a": 1}), TornError(2, "bad"), NetworkError())
	mock.Clock = clock
	client := &http.Client{Transport: mock}
	req, _ := http.NewRequest("GET", "https://api.torn.com/v2/user?selections=basic", nil)
	req.Header.Set("Authorization", "ApiKey SECRETKEY0000001")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != `{"a":1}` {
		t.Fatal(string(body))
	}
	resp, _ = client.Do(req)
	var env map[string]map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&env)
	if env["error"]["code"] != float64(2) {
		t.Fatal(env)
	}
	if _, err := client.Do(req); err == nil {
		t.Fatal("network error")
	}
	if _, err := client.Do(req); err == nil {
		t.Fatal("unscripted request accepted")
	}
	r := mock.Requests()[0]
	if r.Auth() != "SECRETKEY0000001" || r.At != time.Unix(1, 0) {
		t.Fatal(r.Auth())
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		if strings.Contains(fmt.Sprintf(verb, r), "SECRETKEY") {
			t.Fatal("request formatting leaked the key")
		}
	}
	if mock.Remaining() != 0 || len(mock.Requests()) != 4 {
		t.Fatal("bookkeeping")
	}
}

func TestLoadFixture(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/f.json"
	if err := writeFile(path, `{"x":1}`); err != nil {
		t.Fatal(err)
	}
	if b := MustFixture(t, path); string(b) != `{"x":1}` {
		t.Fatal(string(b))
	}
	_ = writeFile(path, `{`)
	if _, err := LoadFixture(path); err == nil {
		t.Fatal("invalid fixture accepted")
	}
}

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o600) }

// TestKitFeatures covers fixture responses, custom headers,
// request and query assertions, virtual clock Set, text and JSON fixtures,
// and key-free JSON encoding of request records.
func TestKitFeatures(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/page.json"
	if err := writeFile(path, `{"items":[1,2]}`); err != nil {
		t.Fatal(err)
	}
	clock := NewClock(time.Unix(0, 0))
	clock.Set(time.Unix(100, 0))
	if clock.Now() != time.Unix(100, 0) || len(clock.Sleeps()) != 0 {
		t.Fatal("Set")
	}
	mock := NewTransport(Fixture(200, path), JSON(429, `{}`).WithHeader("Retry-After", "7"), Fixture(200, dir+"/missing.json"))
	client := &http.Client{Transport: mock}
	req, _ := http.NewRequest("GET", "https://api.torn.com/v2/user/attacks?limit=5&from=1&key=SECRETKEY0000001", nil)
	req.Header.Set("Authorization", "ApiKey SECRETKEY0000001")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(resp.Body); string(body) != `{"items":[1,2]}` {
		t.Fatal(string(body))
	}
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "7" {
		t.Fatalf("custom header: %v %v", resp, err)
	}
	if _, err := client.Do(req); err == nil || !strings.Contains(err.Error(), "missing.json") {
		t.Fatalf("missing fixture: %v", err)
	}
	mock.AssertRequest(t, 0, "/v2/user/attacks")
	mock.AssertQuery(t, 1, map[string]string{"limit": "5", "from": "1"})
	if mock.Remaining() != 0 {
		t.Fatal("remaining")
	}
	encoded, err := json.Marshal(mock.Requests())
	if err != nil || strings.Contains(string(encoded), "SECRETKEY") || !strings.Contains(string(encoded), "ApiKey ***0001") {
		t.Fatalf("request JSON leaked the key: %s %v", encoded, err)
	}
	text, err := LoadTextFixture(path)
	if err != nil || text != `{"items":[1,2]}` {
		t.Fatal(text, err)
	}
	v, err := LoadJSONFixture[struct{ Items []int }](path)
	if err != nil || len(v.Items) != 2 {
		t.Fatal(v, err)
	}
}
