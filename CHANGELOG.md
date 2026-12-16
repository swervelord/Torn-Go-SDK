# Changelog

All notable changes to this module are documented here. The project follows
[semantic versioning](https://semver.org/).

## 1.2.0 — 2026-12-15

- Supports Torn API v2 6.28.0 (256 operations, 806 schemas).
- New selections, with selection helpers and exact methods (and pagers for the paged ones): `user/playerlists`, `user/referrals`, `user/bloodtype`, `company/incomechart` (director only) and `torn/itembonuses` (all bonuses, or by ID).
- `torn/{stockId}/stocks` takes `cat` (`hour`, `day`, `week`, `month`, `year`, `full`) for the chart period.
- `faction/news` takes the `nanostamp` cursor and returns it in `_metadata`. Send it without `to` to page past 100 entries in one second.
- Organized crimes: slot users gain `name` and payouts gain `amount` (null when the rewards included items). Both are optional in tolerant decoding so payloads stored earlier still decode; strict mode reports them as missing.
- Fixed: `key/log` failed to decode when Torn sent a numeric parameter value (`limit`, `from`, `id`, `log`), because the spec documents only strings. The value is now a string or an integer, so typed code that reads it must handle both.
- `user/search` accepts the `isOkay` and `notIsOkay` filters.
- Deprecated by Torn: `user/list`, replaced by `user/playerlists` and removed on June 1, 2027. The same date now applies to crime `filters=<field>` and attack/revive `filters=idFilter`.
- Compatibility note: faction news now has its own response type, `FactionNewsResponse` (previously `NewsResponse`). Company news is unchanged.

## 1.1.0 — 2026-12-12

- Supports Torn API v2 6.24.1 (250 operations, 786 schemas).
- `ForumSearch`, `Forum().Search`, `SearchForumPosts` and its pager/items
  iterator for `GET /v2/forum/search` (public key). The selection is
  standalone, so batches send it as its own request. Up to 20 posts per page;
  Torn allows 20 searches per player per minute (code 5).
- `Sortby` on faction crimes (`created_at`, `executed_at`, `ready_at`,
  `expired_at`) and on user and faction `attacks`, `attacksfull`, `revives`
  and `revivesFull` (`timestamp` or `id`). Crime `filters=<field>` and
  attack/revive `filters=idFilter` still work but are deprecated; the current
  spec removes them on July 1, 2027 (Torn's December 8 post said June 1).
- `Config.HTTPStatusCodes` opts in to `X-Http-Status-Codes: true` on v2 (off
  by default). A Torn error envelope on a non-2xx response is now an
  `*APIError` (previously `*HTTPError`), and `APIError.StatusCode` carries the
  HTTP status. Without the opt-in Torn keeps answering 200, so behavior is
  unchanged until Torn switches the default.
- Key-log rows gain `IsCached` and `Parameters`; organized-crime reward items
  gain `Uids`. They are optional in tolerant decoding so payloads stored
  earlier still decode; strict validation reports them as missing.
- `torn/stats` communication accepts the January 1, 2027 shape without
  `mails_friends`, `mails_coworkers` and `mails_spouses` in tolerant mode.
- Compatibility notes: adding `APIError.StatusCode` breaks only unkeyed
  `APIError{...}` literals, and the three `torn/stats` `Mails*` fields above
  change from `int64` to `models.Optional[int64]`.

## 1.0.0 — 2026-12-05

First stable release, generated from the Torn API v2 OpenAPI specification
6.22.0.

- Typed methods for all 249 Torn API v2 operations, with typed parameter
  structs and response models for all 775 schemas (`models` package).
- Selection batching: typed selection tokens for every user, faction,
  company, market, torn, racing, forum, property and key selection, combined
  into as few requests as Torn allows, with v1 routing for v1-only selections.
- Pagination: a `Pager` and an `Items` iterator for each of the 71 paginated
  operations, following `_metadata.links` forwards or backwards.
- Request executor: key pool with automatic failover on key errors, sliding
  100-requests-per-minute budget per key (shared by keys of one user) and
  5,000 per minute per IP, retries with exponential backoff and jitter,
  `Retry-After` support and context cancellation.
- Errors: typed error values for every failure kind, generated constants for
  all Torn error codes and helpers such as `IsRetryable` and `IsKeyError`.
- Access levels for every operation and selection, with optional checks
  before sending.
- Tolerant decoding (unknown enum values and fields never break a response,
  exact 64-bit integers) and opt-in strict validation.
- Optional owner-scoped response cache, request hooks, redaction of keys in
  all output, and `ConfigFromEnv` for environment and `.env` configuration.
- `torntest` and `torntest/tornmock` for testing without a key or network,
  and `tornutil` for Torn links and Torn City Time.
- `compat` package with types for v1-only selections and multi-selection
  payloads the OpenAPI spec does not describe.
