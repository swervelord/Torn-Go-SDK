# Configuration and request execution

`torn.NewClient(torn.Config{...})` needs at least one API key; every other
field has a default. `torn.ConfigFromEnv()` builds the same `Config` from
environment variables and an optional `.env` file in the working directory
(the process environment wins; blank values count as unset). Never commit
keys or `.env` files.

## Environment variables

| Variable | Config field | Notes |
| --- | --- | --- |
| `TORN_API_KEYS` / `TORN_API_KEY` | `APIKeys` | comma-separated list, or a single key |
| `TORN_API_BASE_URL_V2` (alias `TORN_BASE_URL`) | `BaseURL` | default `https://api.torn.com/v2` |
| `TORN_API_BASE_URL_V1` | `LegacyBaseURL` | default `https://api.torn.com` |
| `TORN_USER_AGENT` | `UserAgent` | default `Torn-Go-SDK/<SDKVersion>` |
| `TORN_HTTP_TIMEOUT_SECS` (alias `TORN_TIMEOUT`, a Go duration) | `Timeout` | per HTTP attempt |
| `TORN_MAX_ATTEMPTS` (alias `TORN_ATTEMPTS`) | `Attempts` | total sends per request |
| `TORN_NETWORK_RETRY_BACKOFF_MS` | `RetryDelay` | first backoff delay |
| `TORN_MAX_IN_FLIGHT` (alias `TORN_CONCURRENCY`) | `MaxConcurrency` | |
| `TORN_RATE_LIMIT_PER_KEY_PER_MIN` | `KeyPerMinute` | |
| `TORN_RATE_LIMIT_PER_IP_PER_MIN` | `IPPerMinute` | |
| `TORN_CACHE_TTL_SECS` | `Cache`, `CacheTTL` | enables the in-memory cache with this TTL |
| `TORN_VALIDATION` | `StrictDecoding` | `tolerant` (default) or `strict` |

When a descriptive name and its alias are both set, the descriptive name
wins. Malformed, non-positive or overflowing values fail with an error naming
the variable. Key whitespace is trimmed and duplicate keys share one budget.

## Defaults

| Setting | Default |
| --- | --- |
| `Timeout` (per HTTP attempt) | 30 s |
| `Attempts` (total sends) | 4 |
| `RetryDelay` (backoff base) | 500 ms |
| `MaxRetryDelay` | 30 s |
| `RetryAfterCap` | 120 s |
| `Jitter` | `JitterFull` |
| `MaxConcurrency` | 8 |
| `KeyPerMinute` (rolling 60 s, per key group) | 100 |
| `IPPerMinute` (rolling 60 s, all keys) | 5,000 |
| `MaxResponseBytes` | 64 MiB |
| `CacheTTL` (only with `Cache`) | 29 s, or the endpoint's documented cache time |

A context deadline limits the whole call, including waits and retries.
`RequestOptions` can override attempts and timeout per call. Zero values
select the defaults; negative values are rejected.

## Keys and rate limits

Each send reserves a concurrency slot, a key and a slot in the per-IP budget.
Keys rotate round-robin over healthy keys. Budgets are sliding 60-second
logs, so at most `KeyPerMinute` sends fall in any rolling minute. Torn limits
per user, so keys of one user should share a budget: list them in
`KeyGroups`, or set `DetectKeyOwners` (owners are looked up with `key/info`
before the first request; `RefreshKeyInfo` forces a lookup). When no key, or
the IP budget, has room, the client sleeps until the earliest slot frees.

Torn error codes are handled by a policy table generated from
`spec/shared/error-codes.json` (`ErrorCode.Action()`):

| Action | Codes | Behavior |
| --- | --- | --- |
| `rotate_key` | 2, 10, 13, 18 (disabled for the client's lifetime), 14 (disabled until the next UTC midnight), 16 (not disabled) | resend immediately on the next healthy key without using an attempt; `NoUsableKeysError` when none is left |
| `wait_rate_window` | 5 | mark the key group rate limited until its oldest send leaves the window; switch to a key with budget, else sleep |
| `retry_backoff` | 12, 17, 24, 31 | exponential backoff `RetryDelay*2^(n-1)`, capped, with full jitter |
| `reroute_version` | 22, 23 | selection calls are planned again once on the other API version |
| `fail` | all other and unknown codes | return `*APIError` |

HTTP 429/500/502/503/504 and network or body-read failures also back off; a
`Retry-After` header (seconds or HTTP date) replaces the backoff, capped at
`RetryAfterCap`. Classification never looks at message text. Cancelling the
context interrupts every wait. Code 8 (IP blocked) fails without retrying.

There is no proxy support: Torn does not allow routing API traffic through
proxies, and the default HTTP client ignores proxy environment variables.

`Config.CheckAccess` skips keys whose known access level (from `KeyAccess`
or `RefreshKeyInfo`) is below the operation's level, and fails before sending
with `*AccessError` when no key qualifies.

Client state is in memory and shared by every goroutine using the client.
Hooks and the observer run synchronously, so they must be safe for
concurrent use and return quickly; a panicking hook is recovered.

## Security

Requests send the key only in the `Authorization: ApiKey <key>` header, on v1
and v2. A key passed as a parameter (a `key` entry in a parameter map or
`RequestOptions.Query`) is moved to the header for that request. API messages, decode error excerpts and hook
events redact configured keys (`***` plus at most four characters);
transport errors keep their cause but drop request URLs. `Config`, `Client`
and `KeyState` formatting and JSON never include keys. Redirects are returned
as HTTP errors so keys never reach a redirect target. Bodies larger than
`MaxResponseBytes` fail instead of being truncated.

## Reports, splitting and fallback

Every call returns an `ExecutionReport` listing the requests that
contributed to the result (operation, path, selections, API version,
fallback and cache status). A failed multi-request call returns its partial
data and report alongside the error.

A combined selection request that Torn rejects with code 4 or 22, or HTTP
400/404/501, is split into single-selection requests on the same key. A
single selection rejected with code 22 is planned again on v1, and a v1 call
rejected with code 23 on v2, once. `RequestOptions{AllowLegacyFallback: true}`
also retries catalogued selections on v1 after code 4 or HTTP 400/404/501.
`DisableFallback` turns splitting and rerouting off.

## Decoding, caching and hooks

Typed responses decode tolerantly (see [models.md](models.md)); with
`Config.StrictDecoding` or `RequestOptions.Strict` the body is validated
strictly first. Failures are `*DecodeError` values with the operation, JSON
path, expected rule, a value excerpt and the raw body.

`Config.Cache` (for example `NewMemoryCache`) stores successful raw responses
for the operation's documented upstream cache time or `CacheTTL`. Errors are
never cached, and entries are scoped to the owner of the key that fetched
them.

`Config.Hooks` receives redacted `RequestEvent` values on request, response,
retry and final error.

`DoOperation` and `Get` return raw JSON for any path; parameters may be a
struct with `path`, `query` or `json` tags, or a string-keyed map. Slice
values are sent comma-separated. Unknown parameters are forwarded unchanged.
Merging the results of several requests keeps integers exact.

Inject `HTTPClient` and `Scheduler` for deterministic tests, or use the
`torntest` package.
