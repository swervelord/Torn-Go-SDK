// Package models has a Go type for every schema of the pinned Torn API
// specification (see torn.APIVersion), generated from its OpenAPI document.
//
// Decoding is tolerant: unknown enum values decode (IsKnown reports false),
// undocumented members are kept in AdditionalProperties, and integers stay
// exact. Optional fields use Optional, and fields that can hold different
// shapes are unions with Which and AsVariantN accessors. Validate and
// ValidateStrict check raw JSON against a named schema.
package models
