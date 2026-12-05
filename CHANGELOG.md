# Changelog

All notable changes to this module are documented here. The project follows
[semantic versioning](https://semver.org/).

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
