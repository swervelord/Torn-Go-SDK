package torn

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
)

// Batch combines any number of typed selections of one resource and one shared
// target/filter set. AddSelection statically rejects another resource's tokens.
type Batch[R any] struct {
	mu         sync.RWMutex
	send       chan struct{}
	resource   string
	names      []string
	generation uint64
	executed   bool
	result     ExecutionResult
	err        error
	client     *Client
	opts       RequestOptions
}

// Slot gives a selection's concrete response after its batch executes.
type Slot[T any] struct {
	read func() (json.RawMessage, error)
	// decode applies the executing client's decode mode.
	decode func(json.RawMessage, *T) error
}

// NewBatch starts a resource-safe batch and returns the first typed result slot.
func NewBatch[R, T any](first Selection[R, T]) (*Batch[R], *Slot[T]) {
	b := &Batch[R]{resource: first.resource, send: make(chan struct{}, 1)}
	return b, AddSelection(b, first)
}

// AddSelection adds a token and invalidates any previous execution result.
func AddSelection[R, T any](batch *Batch[R], selection Selection[R, T]) *Slot[T] {
	if batch == nil {
		return &Slot[T]{}
	}
	batch.mu.Lock()
	batch.names = append(batch.names, selection.name)
	batch.generation++
	batch.executed = false
	batch.result = ExecutionResult{}
	batch.mu.Unlock()
	return &Slot[T]{read: func() (json.RawMessage, error) {
		batch.mu.RLock()
		defer batch.mu.RUnlock()
		if !batch.executed {
			return nil, errors.New("batch has not executed after its latest selection change")
		}
		if batch.err != nil {
			return nil, batch.err
		}
		// A selection that failed reports its own error; the
		// others decode from the merged data.
		if err := batch.result.Failure(selection.name); err != nil {
			return nil, err
		}
		return append(json.RawMessage(nil), batch.result.Data...), nil
	}, decode: func(raw json.RawMessage, out *T) error {
		batch.mu.RLock()
		c, opts := batch.client, batch.opts
		batch.mu.RUnlock()
		return c.decodeResponse(selection.resource+"/"+selection.name, selection.schema, raw, out, opts)
	}}
}

// Execute plans and sends the batch. Calls on the same batch are serialized;
// adding selections during execution requires executing the modified batch again.
//
// A selection that fails while others succeed (an API error after a
// split on code 4) does not fail Execute: its Slot.Value returns its own error, and
// Failures lists it. Execute fails only when nothing succeeded.
func (b *Batch[R]) Execute(ctx context.Context, c *Client, params map[string]any, opts RequestOptions) (ExecutionReport, error) {
	if b == nil || c == nil {
		return ExecutionReport{}, errors.New("nil batch or client")
	}
	if ctx == nil {
		return ExecutionReport{}, errors.New("nil context")
	}
	if b.send == nil {
		return ExecutionReport{}, errors.New("batch must be constructed with NewBatch")
	}
	select {
	case b.send <- struct{}{}:
	case <-ctx.Done():
		return ExecutionReport{}, wrapContext(ctx.Err())
	}
	defer func() { <-b.send }()
	b.mu.RLock()
	names := append([]string(nil), b.names...)
	resource := b.resource
	generation := b.generation
	b.mu.RUnlock()
	result, err := c.RawSelections(ctx, resource, names, params, opts)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.generation != generation {
		return result.Report, errors.New("batch selections changed during execution; execute the updated batch again")
	}
	b.executed = true
	b.err = err
	b.result = result
	b.result.Data = append(json.RawMessage(nil), result.Data...)
	b.client, b.opts = c, opts
	return result.Report, err
}

// Failures returns the selections that failed in the last execution.
func (b *Batch[R]) Failures() []SelectionFailure {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]SelectionFailure(nil), b.result.Failures...)
}

// Result returns a copy of the last execution's merged result, including
// Failures, for Field and DecodeField access.
func (b *Batch[R]) Result() ExecutionResult {
	b.mu.RLock()
	defer b.mu.RUnlock()
	r := b.result
	r.Data = append(json.RawMessage(nil), b.result.Data...)
	r.Failures = append([]SelectionFailure(nil), b.result.Failures...)
	return r
}

// Value decodes this selection's concrete type without an unsafe assertion.
// It decodes strictly when the executing client or call requested strict
// decoding.
func (s *Slot[T]) Value() (T, error) {
	var zero T
	if s == nil || s.read == nil {
		return zero, errors.New("invalid batch result slot")
	}
	raw, err := s.read()
	if err != nil {
		return zero, err
	}
	var out T
	if err := s.decode(raw, &out); err != nil {
		return zero, err
	}
	return out, nil
}
