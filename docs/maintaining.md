# Maintaining the SDK

Everything under `models/`, `compat/` and the `*_generated.go`
files is generated offline from the files in `spec/`. Generation and the
normal test suite need no network access and no API key.

## What is in spec/

| File | Purpose |
| --- | --- |
| `openapi-6.22.0.json` | the pinned Torn OpenAPI document the SDK is generated from |
| `provenance.json` | version, SHA-256, retrieval date and counts of each pinned spec; the first entry is the current one |
| `shared/access-levels.json` | minimum key access level of every operation |
| `shared/error-codes.json` | Torn error codes, their retry policy and the retry defaults |
| `shared/spec-overrides.json` | corrections for places where live responses differ from the spec |
| `shared/conformance/*.json` | request/response scenarios run by `conformance_test.go` |
| `routing-overrides.json`, `v1-catalog.json` | hand-maintained selection routing rules and the v1 catalog |
| `compatibility-models.json` | definitions of the `compat` types |
| `routing-manifest.json`, `model-coverage.json`, `coverage.json`, `typing-report.json`, `compatibility-typing-report.json` | generated inventories, checked for drift by `cmd/check` |

The files in `spec/shared/` are shared by the Torn SDKs for other languages
and should be updated from the same source rather than edited by hand.
`access-levels.json` must name the same `spec_version` as the pinned spec,
or `cmd/generate` stops.

## Moving to a new Torn API spec

1. `go run ./cmd/refresh` downloads Torn's current spec to
   `spec/openapi-candidate.json` for review.
2. `go run ./cmd/refresh -from spec/openapi-candidate.json -pin -date YYYY-MM-DD`
   writes `spec/openapi-<version>.json` and puts its provenance entry first.
   Delete the superseded snapshot, its provenance entry and the candidate
   file.
3. Update `spec/shared/` for the new version.
4. Regenerate:

   ```sh
   go run ./cmd/generate          # models, operations, error codes
   go run ./cmd/generate-compat   # compat package
   go run ./cmd/generate-routing  # selections, helpers, routing manifest
   go run ./cmd/audit             # coverage and typing reports
   ```

5. Run the checks CI runs and fix what changed (tests that pin counts, such
   as `TestInventoryCounts` and `TestOperationMetadataMatchesOfficialContract`,
   need the new numbers; `TestReadmeVersions` checks the README):

   ```sh
   go run ./cmd/check     # gofmt, spec hashes, generated files up to date
   go vet ./...
   go test ./...
   go test -race ./...    # needs cgo
   go run ./examples/mockbatch
   ```

6. Bump `SDKVersion` in `metadata.go` and the install line in the README, and
   add a changelog entry.

## Tests

`go test ./...` is fully offline: it runs the shared conformance scenarios
through a mock transport and virtual clock, decodes schema-derived samples
for every component, calls every generated method against a mock server, and
decodes the recorded samples in `testdata/samples/`.

Live tests run only when `TORN_API_KEY` (or `TORN_LIVE_TEST_API_KEY`) is set.
`TestLiveSweep` calls every operation the key can reach and reports JSON
paths that fail to decode. Set `TORN_LIVE_PACE` (for example `3s`) to space
calls out when the key's budget is shared:

```sh
go test -run '^TestLive' -count=1 -v -timeout 20m
```
