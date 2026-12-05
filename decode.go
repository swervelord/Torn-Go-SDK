package torn

import (
	"encoding/json"

	"github.com/swervelord/Torn-Go-SDK/internal/contract"
	"github.com/swervelord/Torn-Go-SDK/models"
)

// decodeModel decodes raw into out with the tolerant, exact-integer rules of
// the generated models.
func decodeModel(raw []byte, out any) error { return contract.DecodeInto(raw, out) }

// decodeResponse decodes a typed response. With strict decoding (Config or
// RequestOptions) the body is first validated strictly against schema.
// Failures are *DecodeError values carrying the operation and the raw body.
func (c *Client) decodeResponse(operation, schema string, raw json.RawMessage, out any, opts RequestOptions) error {
	if schema == "" {
		// Call[T] and Paginate[T] know only the operation; its documented
		// response schema makes strict mode apply on those paths too.
		if m, ok := operationMetadata[operation]; ok {
			schema = m.ResponseSchema
		}
	}
	if schema != "" && (opts.Strict || c != nil && c.cfg.StrictDecoding) {
		if err := models.ValidateStrict(schema, raw); err != nil {
			return c.newDecodeError(operation, raw, err, true)
		}
	}
	if err := decodeModel(raw, out); err != nil {
		return c.newDecodeError(operation, raw, err, false)
	}
	return nil
}

// DecodeOperation decodes raw JSON into the generated response model of an
// operation ID and returns a pointer to it, e.g. *GetMyAttacksResponse.
func DecodeOperation(operationID string, raw []byte) (any, error) {
	decode, ok := operationDecoders[operationID]
	if !ok {
		return nil, validationf("unknown operation %q", operationID)
	}
	v, err := decode(raw)
	if err != nil {
		return nil, (*Client)(nil).newDecodeError(operationID, raw, err, false)
	}
	return v, nil
}

// DecodeOperation decodes raw JSON into the generated response model of an
// operation ID like the package-level DecodeOperation, applying the client's
// decode mode (strict with Config.StrictDecoding or TORN_VALIDATION=strict).
func (c *Client) DecodeOperation(operationID string, raw []byte, opts ...RequestOptions) (any, error) {
	options, err := singleOptions(opts)
	if err != nil {
		return nil, err
	}
	m, ok := operationMetadata[operationID]
	if !ok {
		return nil, validationf("unknown operation %q", operationID)
	}
	if m.ResponseSchema != "" && (options.Strict || c.cfg.StrictDecoding) {
		if err := models.ValidateStrict(m.ResponseSchema, raw); err != nil {
			return nil, c.newDecodeError(operationID, raw, err, true)
		}
	}
	v, err := operationDecoders[operationID](raw)
	if err != nil {
		return nil, c.newDecodeError(operationID, raw, err, false)
	}
	return v, nil
}

// DecodeAs decodes raw JSON into T, validating it strictly against the
// named models schema first when the client or opts request strict decoding.
func DecodeAs[T any](c *Client, schema string, raw json.RawMessage, opts ...RequestOptions) (T, error) {
	var out T
	options, err := singleOptions(opts)
	if err != nil {
		return out, err
	}
	err = c.decodeResponse(schema, schema, raw, &out, options)
	return out, err
}

func singleOptions(opts []RequestOptions) (RequestOptions, error) {
	switch len(opts) {
	case 0:
		return RequestOptions{}, nil
	case 1:
		return opts[0], nil
	}
	return RequestOptions{}, validationf("at most one RequestOptions is allowed")
}
