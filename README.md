# Torn-Go-SDK

A typed Go client for the [Torn API](https://www.torn.com/api.html): every
v2 endpoint as a typed method, selection batching, pagination, key rotation
and rate limiting built in. No third-party dependencies.

Supports **Torn API v2 6.28.0**, plus v1 for selections that only exist
there. API reference: [pkg.go.dev](https://pkg.go.dev/github.com/swervelord/Torn-Go-SDK).

## Install

```sh
go get github.com/swervelord/Torn-Go-SDK@v1.2.0
```

Requires Go 1.23 or later.

## Quickstart

Create an API key in Torn (Settings, API Keys) and export it, or put
`TORN_API_KEY=...` in a `.env` file next to your program:

```sh
export TORN_API_KEY=your-key
```

```go
package main

import (
	"context"
	"fmt"
	"log"

	torn "github.com/swervelord/Torn-Go-SDK"
)

func main() {
	cfg, err := torn.ConfigFromEnv() // TORN_API_KEY, TORN_API_KEYS or ./.env
	if err != nil {
		log.Fatal(err)
	}
	client, err := torn.NewClient(cfg)
	if err != nil {
		log.Fatal(err)
	}

	me, _, err := client.GetMyProfile(context.Background(), torn.GetMyProfileParams{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s [%d], level %d: %s\n",
		me.Profile.Name, me.Profile.ID, me.Profile.Level, me.Profile.Status.Description)
}
```

A `*torn.Client` is safe for concurrent use. Create one and share it across
your bot commands or web handlers so they share one rate limiter.

## Authentication & keys

- Keys are sent only in the `Authorization: ApiKey <key>` header, never in a
  URL, and never appear in errors, hook events or `%v` output (a key shows as
  `***` plus its last four characters).
- `Config.APIKeys` accepts several keys. Requests rotate over healthy keys; a
  key Torn rejects is taken out of rotation and the request moves to the next
  key at once. `client.KeyStates()` reports each key's status.
- `ConfigFromEnv` reads `TORN_API_KEYS` (comma-separated) or `TORN_API_KEY`,
  plus optional settings such as `TORN_CACHE_TTL_SECS`. Every variable and
  default is listed in [docs/configuration.md](docs/configuration.md).

## Typed calls

Every operation in Torn's OpenAPI spec is a method named after its operation
ID. Parameters are structs (optional fields are pointers) and responses are
types from the `models` package. Methods without an ID act on the key owner.

```go
// Another player's profile (a user ID or a Discord ID).
id, _ := models.NewUserDiscordPathIdVariant1(models.UserId(4))
user, _, err := client.GetUserProfile(ctx, torn.GetUserProfileParams{ID: id})
if err != nil {
	return err
}
fmt.Println(user.Profile.Name)

// Members of a faction.
members, _, err := client.GetFactionMembers(ctx, torn.GetFactionMembersParams{ID: models.FactionId(9100)})
if err != nil {
	return err
}
for _, m := range members.Members {
	fmt.Println(m.Name, m.Level, m.Status.Description)
}

// Item market listings for one item.
market, _, err := client.GetMarketItemMarketItem(ctx, torn.GetMarketItemMarketItemParams{ID: models.ItemId(206)})
if err != nil {
	return err
}
item := market.Itemmarket.Item
fmt.Println(item.Name, item.AveragePrice, len(market.Itemmarket.Listings))
```

Each resource also has a selection-style facade (`client.User()`,
`client.Faction()`, `client.Market()`, ...) whose methods take an options
struct, for example `client.User().Bars(ctx, torn.UserOptions{})`.

Fields Torn may leave out use `models.Optional[T]` (`Present`, `Null`,
`Value`). Fields that can hold different shapes are unions: `Which()` tells
you which variant matched and `AsVariant1()`, `AsVariant2()`, ... return it.
See [docs/models.md](docs/models.md).

## Batching

Torn can answer several selections of one resource in a single request.
Selection tokens keep each result typed, and mixing resources (a faction
selection in a user batch) does not compile:

```go
batch, profile := torn.NewBatch(torn.UserSelections.Profile)
bars := torn.AddSelection(batch, torn.UserSelections.Bars)
money := torn.AddSelection(batch, torn.UserSelections.Money)
if _, err := batch.Execute(ctx, client, nil, torn.RequestOptions{}); err != nil {
	return err
}
p, _ := profile.Value()
b, _ := bars.Value()
m, _ := money.Value()
fmt.Println(p.Profile.Name, b.Bars.Energy.Current, m.Money.Wallet)
```

That is one request, `/v2/user?selections=profile,bars,money`. Pass
`map[string]any{"id": 4}` instead of `nil` to look at another player.
Selections that cannot share a request are split automatically, and when one
selection fails the others still return their data (`Slot.Value` returns
that selection's own error). Routing details: [docs/batching.md](docs/batching.md).

## Pagination

Every paginated endpoint has a `...Pager` and an `...Items` iterator that
follow Torn's `_metadata.links`:

```go
// Your most recent attacks, at most 500.
for attack, err := range client.GetMyAttacksItems(ctx, torn.GetMyAttacksParams{}, torn.PageOptions{MaxItems: 500}) {
	if err != nil {
		return err
	}
	fmt.Println(attack.ID, attack.Defender.Name, attack.Result)
}

// Faction news, page by page.
news := client.GetMyFactionNewsPager(torn.GetMyFactionNewsParams{Cat: models.FactionNewsCategoryMain}, torn.PageOptions{MaxPages: 3})
for {
	page, ok, err := news.Next(ctx)
	if err != nil {
		return err
	}
	if !ok {
		break
	}
	fmt.Println("page", page.Number, len(page.Value.News), "news items")
}
```

Attacks and revives can page by ID instead of timestamp (`sortby=id`; `From`
and `To` are then IDs), and forum search pages through Torn's cursor links:

```go
byID := models.GetMyAttacksParamSortbyID
for attack, err := range client.GetMyAttacksItems(ctx, torn.GetMyAttacksParams{Sortby: &byID}, torn.PageOptions{MaxPages: 2}) {
	if err != nil {
		return err
	}
	fmt.Println(attack.ID, attack.Result)
}

// Public key; 20 posts per page and at most 20 searches per player per minute.
query, titles := `+xanax -sell "buy now"`, models.SearchForumPostsParamFiltersTitles
for post, err := range client.SearchForumPostsItems(ctx, torn.SearchForumPostsParams{Name: &query, Filters: &titles}, torn.PageOptions{MaxPages: 2}) {
	if err != nil {
		return err
	}
	fmt.Println(post.ThreadTitle, post.Author.Username)
}
```

`GetMyLogsItems` works the same way and walks back through older logs
without gaps or repeats. `PageOptions{Backward: true}` follows `prev` links
instead of `next`. Every page goes through the rate limiter and retries.

## Errors

Torn errors arrive as `*torn.APIError` with a numeric `Code`. Branch on the
code with `torn.Code(err)` or the helpers, never on message text:

```go
_, _, err := client.GetMyProfile(ctx, torn.GetMyProfileParams{})
code, isTorn := torn.Code(err)
switch {
case err == nil:
case code == torn.CodeIncorrectKey: // 2
	log.Println("the key is wrong")
case code == torn.CodeAccessLevelTooLow: // 16
	log.Println("this call needs a key with a higher access level")
case code == torn.CodeKeyTemporaryDisabled, code == torn.CodeApiKeyPaused: // 13, 18
	log.Println("key owner inactive for 7+ days, or the key is paused")
case torn.IsRateLimit(err): // 5
	log.Println("rate limited")
case isTorn:
	log.Printf("Torn error %s", code)
default:
	log.Println(err) // network, HTTP, decode, validation or cancellation
}
```

| Code | Meaning | What the SDK does |
| --- | --- | --- |
| 2, 10, 13, 18 | incorrect key, owner in federal jail, owner inactive, key paused | stops using the key, retries on the next one |
| 14 | daily read limit reached | stops using the key until 00:00 UTC |
| 16 | access level too low | retries on the next key, keeps this one |
| 5 | too many requests | waits for the key's window or switches key |
| 8 | IP blocked | fails without retrying |
| 12, 17, 24, 31 | temporary Torn errors | retries with backoff |

Torn currently sends errors with HTTP 200. `Config.HTTPStatusCodes` sends
`X-Http-Status-Codes: true` on v2 requests so errors carry their real status;
Torn plans this as the v2 default on June 1, 2027. Either way a JSON error body
becomes `*torn.APIError` with `Code` and the HTTP `StatusCode`; a non-JSON
error response is `*torn.HTTPError`.

When no usable key is left the call fails with `*torn.NoUsableKeysError`,
which wraps the last Torn error. The other error types are
`*torn.HTTPError`, `*torn.TransportError`, `*torn.DecodeError` (JSON path and
offending value), `*torn.ValidationError` and `*torn.AccessError` (rejected
before sending) and `*torn.CancelledError` (still matches `context.Canceled`
and `context.DeadlineExceeded`). `torn.IsRetryable`, `IsKeyError`,
`IsAccessError` and `IsTransient` classify any of them.

## Rate limits & retries

Torn allows 100 requests per user (shared by all of that user's keys) and
5,000 per IP, each over a rolling 60 seconds: every request ages out on its
own, with no fixed-minute reset. The client enforces both before sending:

- Each key has a rolling 60-second budget of 100 requests
  (`Config.KeyPerMinute`). When it is spent, the client switches to a key
  with budget left or waits, instead of sending a request Torn would reject.
- Keys that belong to the same Torn user should share a budget: list them in
  `Config.KeyGroups`, or set `Config.DetectKeyOwners` to look owners up with
  `key/info`.
- Temporary failures (the codes above, HTTP 429 and 5xx, network errors) are
  retried with exponential backoff and jitter, up to 4 sends in total.
  `Retry-After` is honored, and cancelling the context stops waiting at once.

`Attempts`, `RetryDelay`, `Timeout` and `MaxConcurrency` on `Config` tune this.

These budgets are local to one `Client`: other processes or services using the
same user's keys or the same IP are invisible to it, and a key whose owner is
unknown is budgeted on its own. Torn logs requests it answers from its own
cache (`IsCached` in `key/log`), but those do not use key quota; responses
from the SDK's optional cache make no request at all.

## Access levels

Torn keys are `public`, `minimal`, `limited` or `full`. The SDK knows the
level every operation and selection needs:

```go
level, _ := torn.OperationAccessLevel("getMyLogs")                   // full
level, _ = torn.SelectionAccessLevel("user", "bars")                 // minimal
level, _ = torn.RequiredAccess("user", []string{"profile", "money"}) // strictest of the set
```

With `Config.CheckAccess` and known key levels (`Config.KeyAccess` or
`DetectKeyOwners`), a request no key can serve fails before sending with
`*torn.AccessError` rather than spending a request on error 16.

## Forward compatibility

Torn adds fields and enum values without notice; decoding is tolerant so
that does not break your program:

- Unknown enum values decode and round-trip; `IsKnown()` reports `false`.
- Undocumented fields are kept in `AdditionalProperties`.
- Unknown selections and query parameters are passed to Torn unchanged.
- Integers stay exact (`int64`, never through `float64`).

Set `Config.StrictDecoding` (or `TORN_VALIDATION=strict`) in your tests or CI
to turn any difference from the spec into a `*torn.DecodeError`.

## Caching

Off by default. Set `Config.Cache` to `torn.NewMemoryCache(1000, nil)` (or
set `TORN_CACHE_TTL_SECS`). Entries live as long as Torn caches the endpoint
(29 s by default, 15 minutes for inventory) or `Config.CacheTTL`, and are
scoped to the key owner, so one user's data is never served to another.
Errors are never cached; `RequestOptions{NoCache: true}` skips the cache.

## Hooks

`Config.Hooks` has `OnRequest`, `OnResponse`, `OnRetry` and `OnError`
callbacks for logging and metrics. Each receives a `torn.RequestEvent` with
the operation, the URL (without the key), attempt, status, Torn error code
and duration.

## Testing

Package `torntest` tests your code without a key or network: a scripted
transport that returns JSON, Torn errors or network failures and records
requests, plus a virtual clock so retries and rate-limit waits finish
instantly. `tornmock.New` wires both into a client:

```go
func TestTimestamp(t *testing.T) {
	client, mock, _, err := tornmock.New([]string{"test-key"},
		[]torntest.Response{torntest.JSON(200, `{"timestamp":1700000000}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.GetTornTimestamp(context.Background(), torn.GetTornTimestampParams{}); err != nil {
		t.Fatal(err)
	}
	mock.AssertSent(t, 1)
}
```

More runnable examples are in [example_test.go](example_test.go) and on
pkg.go.dev.

## Raw access

For anything the typed API does not cover yet:

```go
raw, _, err := client.Get(ctx, "/torn/items?cat=Melee", nil, torn.RequestOptions{})
merged, err := client.RawSelections(ctx, "user", []string{"profile", "newselection"}, nil, torn.RequestOptions{})
```

`torn.Decode[T]` decodes raw JSON into any model. v1-only selections without
a published schema have `Raw...` helpers (listed in [docs/batching.md](docs/batching.md)).

## Helpers

Package `tornutil` builds Torn links (`ProfileURL`, `AttackURL`,
`FactionURL`, `ItemMarketURL`, `BazaarURL`, ...) and converts Torn timestamps
and Torn City Time (`FromTimestamp`, `TCTClock`, `FormatTCT`,
`NextTCTMidnight`, ...).

## Versioning

The module follows semantic versioning. `torn.SDKVersion` is the SDK version
and `torn.APIVersion` the Torn API spec it was generated from. A new Torn spec
that only adds endpoints, fields or enum values ships as a minor release;
changes that break the Go API wait for a new major version. See the
[changelog](CHANGELOG.md).

The `compat` package (types for v1-only selections and multi-selection
payloads) is described in [docs/compat.md](docs/compat.md).

## Regenerating from a new Torn API spec

The generated code comes from the pinned OpenAPI document in `spec/`. To move
to a new Torn release:

```sh
go run ./cmd/refresh                  # download a candidate spec to review
go run ./cmd/refresh -from spec/openapi-candidate.json -pin -date YYYY-MM-DD
go run ./cmd/generate
go run ./cmd/generate-compat
go run ./cmd/generate-routing
go run ./cmd/audit
go run ./cmd/check                    # gofmt, spec hashes, generated files up to date
go test ./...
```

More detail is in [docs/maintaining.md](docs/maintaining.md).

MIT licensed. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
