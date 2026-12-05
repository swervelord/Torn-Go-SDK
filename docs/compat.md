# The compat package

Most code only needs `models`. The `compat` package has 547 hand-specified
types for payloads the OpenAPI spec does not describe: v1-only selections
(faction armory categories, torn `pawnshop`, `competition`,
`organisedcrimes`, ...), multi-selection bundles, and nested values that need
custom decoding. Selection helpers use them where no single current model
fits, for example `compat.CompanyProfileBundle` for `company/profile` and
`compat.FactionWeaponsBundle` for the v1 `faction/weapons` selection.

The types are generated from `spec/compatibility-models.json`, a
language-neutral description of each type (fields, wire names, aliases,
defaults, flattened extras and custom decoding rules).
`spec/compatibility-typing-report.json` maps every type to its Go API and
lists the places that stay raw JSON. To regenerate:

```sh
go run ./cmd/generate-compat
go run ./cmd/generate-compat -check
go test ./compat
```

## Decoding rules

- Field names follow Go conventions; JSON tags keep the wire names. Matching
  uses the exact wire name, not `encoding/json`'s case-insensitive fallback.
- Unsigned and signed integers keep their declared range and reject
  fractions, negative unsigned values and overflow. Integral spellings such
  as `1.0` and `1e3` decode exactly, without going through `float64`.
- Optional fields are pointers: omitted and explicit null both become nil.
  (The `models` package distinguishes the two with `Optional[T]`.) Default
  slices and maps become empty, non-nil values; explicit null is rejected
  for non-nullable fields, and defaults apply only to absent fields.
- An alias is accepted only when the canonical field is absent; two distinct
  aliases, or an alias plus the canonical name, fail.
- Flattened extras keep unknown fields as `json.RawMessage` with their exact
  digits and write them back when encoding.
- Unions expose typed pointer members and `AsVariant` accessors. Variants are
  tried in documented order, except where a field selects the shape
  (employment type, competition name, trade item type, organized crime error
  fields, warfare signatures). Unknown variants keep their fields in an
  explicit unknown variant.
- `DynamicValue` holds unspecified values as `int64` where possible,
  otherwise `json.Number`, with typed members `Null`, `Bool`, `Int64`,
  `Number`, `String`, `Array` and `Object`.
- Custom decoders accept company news as a keyed object or a list, storage
  capacity as a string or a number, and employee positions as strings or
  objects with a `name`. `CompanyProfileBundle.Profile()`,
  `UserReportDetails.Get` and `UserPersonalStatsBucket.Get` give typed access.

`compat/golden_test.go` covers these rules with hand-written fixtures.
