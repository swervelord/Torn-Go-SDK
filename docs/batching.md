# Batching and selection routing

Torn's v2 API answers several *selections* of one resource in a single
request (`/v2/user?selections=profile,bars`). The SDK knows 212 selections
across nine resources (user, faction, company, market, torn, racing, forum,
property, key) and plans the fewest requests that can serve a set of them.

## Typed batches

Each selection has a token (`torn.UserSelections.Profile`,
`torn.FactionSelections.Members`, ...) that carries its resource and response
type. `NewBatch` / `AddSelection` collect tokens of one resource, and
`Batch.Execute` returns one typed slot per selection. `FetchPair` is a
shortcut for two:

```go
pair, err := torn.FetchPair(ctx, client,
	torn.UserSelections.Profile,
	torn.UserSelections.Job,
	map[string]any{"id": int64(123)},
	torn.RequestOptions{},
)
if err != nil {
	return err
}
fmt.Println(pair.First.Profile.Name) // models.UserProfileResponse
_ = pair.Second                      // models.UserJobResponse
```

This is one request to `/v2/user?selections=profile,job&id=123`. Mixing
`UserSelections.Profile` with a faction token does not compile. When the
selection list is only known at run time, use `RawSelections` (merged raw
JSON) or `DecodeSelections[T]` (decode into your own type).

Every selection also has a flat helper (`client.UserBars(ctx, params, opts)`)
and a method on the resource facade (`client.User().Bars(ctx, torn.UserOptions{...})`).
The facade options struct lists the parameters the resource's endpoints
document; `Extra` forwards anything else unchanged.

## How a selection list is planned

`PlanSelections(resource, selections, params)` returns the plan without
sending anything; `Client.Execute` runs a plan you built yourself.

- Selections are trimmed, lower-cased and de-duplicated, keeping your order.
- Selections that Torn serves through the generic `/v2/<resource>` endpoint
  share one request.
- Standalone selections (`user/log`, search endpoints) and selections that
  only exist as their own path (for example `/faction/{crimeId}/ochistory`)
  get their own request; an `id` you pass is mapped to the path parameter,
  and aliases such as `crimeId`, `tradeId` and `typeId` are accepted.
- v1-only selections share one v1 request, except a few that Torn's v2
  endpoint serves itself (torn `competition`, `organisedcrimes`); those go to
  v2 and are retried on v1 if Torn answers code 22.
- Selection names the SDK does not know are sent as v2 generic selections, so
  a new Torn selection works before the SDK is updated.
- CSV snapshots are not batched; use `UserSnapshot`, `FactionSnapshot` and
  `CompanySnapshot`, which return text.

A batch has one target and one set of filters: different categories, date
ranges or IDs need separate batches. Documented query parameters go only to
the requests whose endpoint documents them; parameters no endpoint of the
resource documents (new Torn filters, `comment`) are forwarded to every
request. `user/trade` and `user/crimes` cannot share a batch with selections
like `profile`, because their `id` means a trade or crime, not a user.
Missing required IDs fail before sending.

When Torn rejects a combined request with code 4 or 22 (or HTTP
400/404/501), the SDK splits it once into single-selection requests in your
order on the same key. Selections that succeed are merged; each failure is
reported per selection (`ExecutionResult.Failures`, `Slot.Value`,
`Pair.FirstErr` / `SecondErr`). The call fails only when nothing succeeds.

## v1 selections

`V1Catalog()`, `LegacySelections()` and `SupportsV1Selection(resource, name)`
describe the 184 resource/selection pairs the SDK can route to API v1, and
`PlanV1Selections` requests them on v1 explicitly. Recovering from code 4 or
HTTP 400/404/501 on v1 requires `RequestOptions{AllowLegacyFallback: true}`.

Nineteen v1-only selections have no published response schema and stay raw
JSON, available through `Raw<Resource><Name>` helpers and `RawSelections`:

- faction: `armorynews`, `attacknews`, `crimenews`, `currency`, `donations`,
  `fundsnews`, `mainnews`, `membershipnews`, `territorynews`
- torn: `chainreport`, `dirtybombs`, `rackets`, `raidreport`, `raids`,
  `rankedwarreport`, `rankedwars`, `territorynames`, `territorywarreport`,
  `territorywars`

Decode them into your own type with `DecodeSelections[T]` when needed. Other
v1-only selections (faction armory categories, torn `pawnshop`,
`competition`, `organisedcrimes`) are typed by the `compat` package.

## Renamed selections

Torn renamed `faction/dirtbombs` to `dirtybombs` and `user/itemmod` to
`itemmods` in API 6.21.0. The old names still have tokens and helpers
(`FactionSelections.Dirtbombs`, `FactionDirtbombs`, `UserItemmod`, ...) that
request the new selections, and `torn.SelectionAliases()` lists them.

## Data files

`spec/routing-overrides.json` holds the hand-maintained routing rules
(compatibility bundle types, documented v1-only selections, aliases) and
`spec/v1-catalog.json` the v1 catalog with its filter allowlist.
`spec/routing-manifest.json` is generated by `go run ./cmd/generate-routing`
and maps every selection to its operations, paths, allowed parameters and
response schema.
