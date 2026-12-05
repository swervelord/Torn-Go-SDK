package torn

import (
	"context"
	"encoding/json"
	"iter"
	"net/url"
	"strings"

	"github.com/swervelord/Torn-Go-SDK/models"
)

// PageOptions controls a Pager.
type PageOptions struct {
	// MaxPages stops after this many pages; 0 means no limit.
	MaxPages int
	// MaxItems stops item iteration (Items, RawItems) after this many items
	// (the total-item limit); 0 means no limit.
	MaxItems int
	// Backward makes All, Items and RawItems follow _metadata.links.prev
	// after the first page instead of next.
	Backward bool
	// Request applies to every page request.
	Request RequestOptions
}

// Page is one fetched page.
type Page[T any] struct {
	// Value is the decoded page.
	Value T
	// Raw is the exact response body.
	Raw json.RawMessage
	// Number counts pages fetched by the pager, starting at 1.
	Number int
	// Next and Prev are the validated _metadata.links ("" when absent). They
	// never contain a key.
	Next, Prev string
	Report     ExecutionReport
}

// Pager follows _metadata.links page by page. Every request goes
// through the client's executor (rate limits, retries, key failover, hooks)
// and authenticates with the Authorization header; keys in link URLs are
// dropped and links must point at the configured API host. A Pager is not
// safe for concurrent use.
type Pager[T any] struct {
	c       *Client
	op      Operation
	params  any
	schema  string
	opts    PageOptions
	started bool
	next    string
	prev    string
	pages   int
	// err is a parameter validation failure reported by the first fetch.
	err error
}

// validatePagerParams checks a generated pager's parameters like the exact
// operation does before sending.
func validatePagerParams(id string, params any, schema models.CompiledSchema) error {
	encoded, err := json.Marshal(params)
	if err == nil {
		err = schema.ValidateParams(encoded)
	}
	if err != nil {
		return paramsError(id, err)
	}
	return nil
}

// ListField returns the dotted path of the spec-known item list of a
// paginated operation (for example "attacks" or "bazaar.items"). ok
// is false for operations that are not paginated; generic operations have
// paginated union branches but no single list ("").
func ListField(operationID string) (string, bool) {
	f, ok := operationListFields[operationID]
	return f, ok
}

func newOperationPager[T any](c *Client, op Operation, params any, schema string, opts []PageOptions) *Pager[T] {
	p := &Pager[T]{c: c, op: op, params: params, schema: schema}
	if len(opts) > 0 {
		p.opts = opts[0]
	}
	return p
}

// Paginate returns a Pager for any operation whose responses carry
// _metadata.links; T is the page model (json.RawMessage for raw pages).
func Paginate[T any](c *Client, op Operation, params any, opts PageOptions) *Pager[T] {
	return &Pager[T]{c: c, op: op, params: params, opts: opts}
}

// Pages returns a raw Pager for a v2 path such as "/user/attacks".
func (c *Client) Pages(path string, params map[string]any, opts PageOptions) *Pager[json.RawMessage] {
	return Paginate[json.RawMessage](c, Operation{ID: "raw " + path, Path: path, Method: "GET"}, params, opts)
}

// Pages returns the number of pages fetched so far.
func (p *Pager[T]) Pages() int { return p.pages }

// Next fetches the next page. ok is false once the last page was returned
// (no next link) or MaxPages is reached.
func (p *Pager[T]) Next(ctx context.Context) (page Page[T], ok bool, err error) {
	if !p.started {
		return p.fetch(ctx, "")
	}
	if p.next == "" {
		return page, false, nil
	}
	return p.fetch(ctx, p.next)
}

// Prev fetches the page before the most recently fetched one by following
// its prev link. ok is false when there is no prev link.
func (p *Pager[T]) Prev(ctx context.Context) (page Page[T], ok bool, err error) {
	if !p.started || p.prev == "" {
		return page, false, nil
	}
	return p.fetch(ctx, p.prev)
}

// All iterates pages forward (or, with PageOptions.Backward, from the first
// page along prev links) until the last page, MaxPages, an error, or the loop
// breaks. The error, if any, is yielded once as the final element.
func (p *Pager[T]) All(ctx context.Context) iter.Seq2[Page[T], error] {
	if p.opts.Backward {
		return p.Backward(ctx)
	}
	return func(yield func(Page[T], error) bool) {
		for {
			page, ok, err := p.Next(ctx)
			if err != nil {
				yield(page, err)
				return
			}
			if !ok || !yield(page, nil) {
				return
			}
		}
	}
}

// Backward fetches the first page, then follows prev links until there is
// none, MaxPages, an error, or the loop breaks.
func (p *Pager[T]) Backward(ctx context.Context) iter.Seq2[Page[T], error] {
	return func(yield func(Page[T], error) bool) {
		page, ok, err := Page[T]{}, false, error(nil)
		if !p.started {
			page, ok, err = p.fetch(ctx, "")
		} else {
			page, ok, err = p.Prev(ctx)
		}
		for {
			if err != nil {
				yield(page, err)
				return
			}
			if !ok || !yield(page, nil) {
				return
			}
			page, ok, err = p.Prev(ctx)
		}
	}
}

func (p *Pager[T]) fetch(ctx context.Context, link string) (page Page[T], ok bool, err error) {
	if p.c == nil {
		return page, false, validationf("pager has no client")
	}
	if p.err != nil {
		return page, false, p.err
	}
	if p.opts.MaxPages > 0 && p.pages >= p.opts.MaxPages {
		return page, false, nil
	}
	op, params := p.op, p.params
	if link != "" {
		path, query, err := p.c.linkTarget(link)
		if err != nil {
			return page, false, err
		}
		op.Path, params = path, query
	}
	meta := requestMeta{}
	if m, ok := operationMetadata[p.op.ID]; ok {
		meta.access = m.AccessLevel
	}
	raw, report, err := p.c.doOperation(ctx, op, params, p.opts.Request, "v2", nil, false, meta)
	if err != nil {
		return page, false, err
	}
	var links struct {
		Metadata struct {
			Links struct {
				Next, Prev *string
			} `json:"links"`
		} `json:"_metadata"`
	}
	_ = json.Unmarshal(raw, &links)
	next, prev := "", ""
	if l := links.Metadata.Links.Next; l != nil && *l != "" {
		if _, _, err := p.c.linkTarget(*l); err != nil {
			return page, false, err
		}
		next = stripKey(*l)
	}
	if l := links.Metadata.Links.Prev; l != nil && *l != "" {
		if _, _, err := p.c.linkTarget(*l); err != nil {
			return page, false, err
		}
		prev = stripKey(*l)
	}
	if err = p.c.decodeResponse(p.op.ID, p.schema, raw, &page.Value, p.opts.Request); err != nil {
		return page, false, err
	}
	p.started = true
	p.pages++
	p.next, p.prev = next, prev
	page.Raw, page.Number, page.Next, page.Prev, page.Report = raw, p.pages, next, prev, report
	return page, true, nil
}

// linkTarget validates a pagination link against the configured v2 base URL
// and returns the path relative to it and the query without any key.
func (c *Client) linkTarget(link string) (string, map[string]any, error) {
	u, err := url.Parse(link)
	base, berr := url.Parse(c.cfg.BaseURL)
	if err != nil || berr != nil || !u.IsAbs() || u.User != nil || !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {
		return "", nil, validationf("pagination link does not point at the configured API host")
	}
	prefix := strings.TrimRight(base.Path, "/")
	if !strings.HasPrefix(u.Path, prefix+"/") {
		return "", nil, validationf("pagination link is outside the API base path")
	}
	query := map[string]any{}
	for k, v := range u.Query() {
		if k != "key" {
			query[k] = strings.Join(v, ",")
		}
	}
	return strings.TrimPrefix(u.Path, prefix), query, nil
}

// stripKey removes a key query parameter from a link before exposing it.
func stripKey(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	q := u.Query()
	if !q.Has("key") {
		return link
	}
	q.Del("key")
	u.RawQuery = q.Encode()
	return u.String()
}

// Items iterates the items of every page, using extract to select each page's
// list. It honors PageOptions.MaxItems; an error ends the iteration
// after being yielded once.
func Items[T, I any](ctx context.Context, p *Pager[T], extract func(T) []I) iter.Seq2[I, error] {
	return func(yield func(I, error) bool) {
		n := 0
		for page, err := range p.All(ctx) {
			if err != nil {
				var zero I
				yield(zero, err)
				return
			}
			for _, item := range extract(page.Value) {
				if p.opts.MaxItems > 0 && n >= p.opts.MaxItems {
					return
				}
				n++
				if !yield(item, nil) {
					return
				}
			}
		}
	}
}

// RawItems iterates the elements of each raw page's item list. The list is
// the spec-known list field of the page's operation (ListField, e.g.
// "attacks" or "bazaar.items"), found from the pager's operation ID or path;
// for a path the SDK does not know, the page's only top-level array is used,
// and a page with several arrays yields no items rather than guessing.
func RawItems(ctx context.Context, p *Pager[json.RawMessage]) iter.Seq2[json.RawMessage, error] {
	field, known := ListField(p.op.ID)
	if !known {
		if op, ok := OperationForPath(p.op.Path); ok {
			field, known = ListField(op.ID)
		}
	}
	return Items(ctx, p, func(page json.RawMessage) []json.RawMessage {
		if known && field != "" {
			cur := page
			for _, part := range strings.Split(field, ".") {
				var fields map[string]json.RawMessage
				if json.Unmarshal(cur, &fields) != nil {
					return nil
				}
				cur = fields[part]
			}
			var items []json.RawMessage
			_ = json.Unmarshal(cur, &items)
			return items
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(page, &fields) != nil {
			return nil
		}
		var found []json.RawMessage
		lists := 0
		for k, v := range fields {
			var items []json.RawMessage
			if k != "_metadata" && json.Unmarshal(v, &items) == nil {
				lists++
				found = items
			}
		}
		if lists != 1 {
			return nil
		}
		return found
	})
}
