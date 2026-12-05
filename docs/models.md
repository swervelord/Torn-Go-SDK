# Models

The `models` package has a Go type for each of the 775 component schemas of
the Torn API 6.22.0 specification, plus named types for nested objects,
parameter unions, inline enums and operation response bodies. Payloads the
spec does not describe are typed by the `compat` package (see
[compat.md](compat.md)).

## Working with values

Responses are concrete structs with typed fields, arrays, maps and named
enums. JSON snake case becomes Go PascalCase; standalone `id`, `url`, `api`
and `csv` become `ID`, `URL`, `API` and `CSV`. An inline type whose natural
name is taken by a component gets the suffix `Field`.

Optional fields use `Optional[T]`: check `Present` before reading `Value`,
and `Null` to tell an explicit null apart. Build values with `Some(value)`
and `Null[T]()`. Missing optional properties are omitted when encoding.
Required properties are plain fields and must be present when decoding.
Required nullable properties are unions, so "missing" and "null" stay
different.

Unions expose `AsVariant1()`, `AsVariant2()`, ... in specification order,
plus `Which()` (the 1-based number of the matching variant, 0 when empty),
`WhichName()` (the variant's type name, `"null"` for JSON null) and
`Matches(i)`. For example `UserJobResponse.Job.AsVariant1()` returns a
`UserJob`, variant 2 a `UserCompany` and variant 3 is null. `AsVariantN`
succeeds only when `Matches(N)`; `New<Type>VariantN(value)` builds a union
and fails when the value would decode as a different variant. `RawJSON()`
returns a copy of the raw value for custom decoding.

Use `json.Unmarshal` into a known type for normal use. `Validate(name, data)`
checks a schema with the same tolerant rules as decoding and
`ValidateStrict(name, data)` with strict rules. `DecodeSchema(name, data)`
returns a pointer to the right type when the schema name is chosen at run
time, and `Schema(name)` returns the schema itself, including documented
defaults. Defaults are information only: decoding never fills in omitted
properties.

## Decoding rules

Decoding is **tolerant by default**. It rejects duplicate object keys,
trailing data, missing required properties (matched case-sensitively), wrong
JSON types, null for non-nullable values and values that match no union
variant. It accepts unknown enum values (`IsKnown()` is false and the
original string round-trips; `<Enum>Values()` lists the known values),
undocumented properties (kept in `AdditionalProperties` as raw JSON), values
outside declared bounds or patterns, and the corrections in
`spec/shared/spec-overrides.json` for places where Torn's live responses
differ from its spec. For example, `TornItemStatsResponse` decodes Torn's
`itemstats` member as well as the documented `itemdetails`.

Strict mode (`ValidateStrict`, `Config.StrictDecoding`,
`RequestOptions.Strict`) also reports unknown enum values, undocumented
properties and constraint violations. Decode failures are `*DecodeError`
values with a JSON path (`$.items[3].type`), the expected rule and a short
excerpt of the offending value.

Integers are `int64`, including fields the spec marks `int32`, so large
Torn IDs and counters are exact; values outside the int64 range are
rejected. Integral spellings such as `1.0` and `1e3` decode exactly into
integer fields. Decimal `number` fields use `json.Number`, and nothing passes
through `float64`. Format labels such as `uri` or `date-time` are not
validated.

Some Torn `oneOf` declarations overlap (for example a string enum next to a
plain string), so strict exactly-one matching would reject documented
values. The SDK accepts any matching branch for both `oneOf` and `anyOf`;
each `AsVariantN` accessor still validates its own branch.

Two spec fields have no schema and stay raw JSON maps: `UserLog.data` and
`UserLog.params` (listed in `spec/typing-report.json`).

## Responses that depend on parameters

`user/honors` and `user/medals` answer with different shapes depending on
`cat`. `GetMyHonors` / `GetMyMedals` decode the default shape, and
`GetMyHonorsDetailed` / `GetMyMedalsDetailed` take a specific category and
decode the detailed one. The faction warfare list depends on `cat` as well,
so `GetWarfareItems` yields raw JSON items.

## Members Torn no longer documents

When Torn drops a member from its spec but still sends it, the value is kept
in `AdditionalProperties` as raw JSON. Old enum spellings (for example the
territory war category `finsihed`) decode as unknown values.
