package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// keyOrder maps a JSON pointer ("/components/schemas/X/properties") to the
// object's member names in document order. Go maps lose that order, and the
// pagers' list field is "the first list in property order", the rule every
// Torn SDK uses.
type keyOrder map[string][]string

func loadKeyOrder(file string) keyOrder {
	raw, err := os.ReadFile(file)
	if err != nil {
		panic(err)
	}
	out := keyOrder{}
	d := json.NewDecoder(bytes.NewReader(raw))
	var walk func(ptr string)
	walk = func(ptr string) {
		t, err := d.Token()
		if err != nil {
			panic(err)
		}
		switch t {
		case json.Delim('{'):
			var keys []string
			for d.More() {
				k, _ := d.Token()
				key := k.(string)
				keys = append(keys, key)
				walk(ptr + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1"))
			}
			_, _ = d.Token()
			out[ptr] = keys
		case json.Delim('['):
			for i := 0; d.More(); i++ {
				walk(fmt.Sprintf("%s/%d", ptr, i))
			}
			_, _ = d.Token()
		}
	}
	walk("")
	return out
}

// listField finds the spec-known list of a paginated response: the
// first property, in document order, that is an array (or a oneOf of arrays),
// else the first such property one level down ("bazaar.items"). It returns
// the dotted path, the owner names used for generated type names, and the
// property schemas. Union (anyOf/oneOf) responses have no list field.
type listHit struct {
	path            []string // property names, 1 or 2
	owners          []string // generated type name owning each property
	required        []bool
	schemas         []S
	itemType        string // Go item type; json.RawMessage for unions of arrays
	unionOfArrays   bool
	outerIsRefModel bool
}

func (g *generator) orderedProps(order keyOrder, schema S, ptr string, owner string) (names []string, props []S, owners []string, req map[string]bool) {
	req = map[string]bool{}
	var visit func(s S, ptr, owner string)
	visit = func(s S, ptr, owner string) {
		if ref := str(s["$ref"]); ref != "" {
			n := strings.TrimPrefix(ref, "#/components/schemas/")
			visit(g.schemas[n], "/components/schemas/"+n, name(n))
			return
		}
		for k := range requiredSet(s) {
			req[k] = true
		}
		if a, ok := s["allOf"].([]any); ok {
			for i, b := range a {
				visit(obj(b), fmt.Sprintf("%s/allOf/%d", ptr, i), owner)
			}
		}
		p := obj(s["properties"])
		for _, k := range order[ptr+"/properties"] {
			if v, ok := p[k]; ok {
				names = append(names, k)
				props = append(props, obj(v))
				owners = append(owners, owner)
			}
		}
	}
	visit(schema, ptr, owner)
	return
}

func (g *generator) arrayChoice(s S) (array bool, union bool) {
	if ref := str(s["$ref"]); ref != "" {
		return false, false
	}
	if s["type"] == "array" {
		return true, false
	}
	if a, ok := s["oneOf"].([]any); ok && len(a) > 0 {
		for _, x := range a {
			if obj(x)["type"] != "array" {
				return false, false
			}
		}
		return true, true
	}
	return false, false
}

func (g *generator) listField(order keyOrder, schemaName string) *listHit {
	root := g.schemas[schemaName]
	if root["anyOf"] != nil || root["oneOf"] != nil {
		return nil
	}
	names, props, owners, req := g.orderedProps(order, root, "/components/schemas/"+schemaName, name(schemaName))
	for i, k := range names {
		if k == "_metadata" {
			continue
		}
		if ok, union := g.arrayChoice(props[i]); ok {
			return &listHit{path: []string{k}, owners: []string{owners[i]}, required: []bool{req[k]}, schemas: []S{props[i]}, unionOfArrays: union}
		}
		ptr := ""
		if ref := str(props[i]["$ref"]); ref != "" {
			ptr = "/components/schemas/" + strings.TrimPrefix(ref, "#/components/schemas/")
		} else {
			// Inline nested objects keep the pointer of their owner schema.
			ptr = "/components/schemas/" + schemaName + "/properties/" + k
			if _, inline := order[ptr+"/properties"]; !inline {
				continue
			}
		}
		innerOwner := owners[i] + name(k)
		if ref := str(props[i]["$ref"]); ref != "" {
			innerOwner = name(strings.TrimPrefix(ref, "#/components/schemas/"))
		}
		inNames, inProps, inOwners, inReq := g.orderedProps(order, props[i], ptr, innerOwner)
		for j, ik := range inNames {
			if ok, union := g.arrayChoice(inProps[j]); ok {
				return &listHit{path: []string{k, ik}, owners: []string{owners[i], inOwners[j]}, required: []bool{req[k], inReq[ik]}, schemas: []S{props[i], inProps[j]}, unionOfArrays: union}
			}
		}
	}
	return nil
}

// itemsCode returns the Go type of the list items, an extractor body
// returning them from a page value named page, and declarations of a
// generated item type (unions of arrays only).
func (g *generator) itemsCode(hit *listHit, schemaName, opName string) (itemType, extract, decl string) {
	last := len(hit.path) - 1
	listType := g.typ(hit.schemas[last], hit.owners[last]+name(hit.path[last]))
	if hit.unionOfArrays {
		// Each oneOf branch is a list of a different model chosen by a query
		// parameter (e.g. faction warfare by cat): the typed item carries the
		// variant of its page and decodes with AsVariantN.
		itemType = opName + "Item"
		branches := arr(hit.schemas[last]["oneOf"])
		var d strings.Builder
		fmt.Fprintf(&d, "// %s is one item of a %s page. The page list is one of %d variants of different models (selected by the request), so the item records its page's 1-based Variant (0 for a shape the pinned spec does not know); decode it with AsVariantN.\n", itemType, lower(opName), len(branches))
		fmt.Fprintf(&d, "type %s struct{Variant int;raw json.RawMessage}\n", itemType)
		fmt.Fprintf(&d, "// RawJSON returns a copy of the item's exact JSON.\nfunc(v %s)RawJSON()json.RawMessage{return append(json.RawMessage(nil),v.raw...)}\n", itemType)
		fmt.Fprintf(&d, "// IsKnown reports whether the page matched a variant of the pinned spec.\nfunc(v %s)IsKnown()bool{return v.Variant>0}\n", itemType)
		for i, branch := range branches {
			elem := strings.TrimPrefix(g.typ(obj(branch), hit.owners[last]+name(hit.path[last])+fmt.Sprintf("Variant%d", i+1)), "[]")
			fmt.Fprintf(&d, "// AsVariant%d decodes the item as %s (pages of variant %d).\nfunc(v %s)AsVariant%d()(%s,error){var out %s;if v.Variant!=%d{return out,contract.NotVariant(%q,%d,v.raw)};err:=contract.DecodeInto(v.raw,&out);return out,err}\n", i+1, elem, i+1, itemType, i+1, elem, elem, i+1, itemType, i+1)
		}
		decl = d.String()
	} else {
		itemType = strings.TrimPrefix(listType, "[]")
	}
	var b strings.Builder
	expr := "page"
	for i, k := range hit.path {
		expr += "." + name(k)
		if !hit.required[i] {
			fmt.Fprintf(&b, "if !%s.Present||%s.Null{return nil};", expr, expr)
			expr += ".Value"
		}
	}
	if hit.unionOfArrays {
		fmt.Fprintf(&b, "var raw []json.RawMessage;_=json.Unmarshal(%s.RawJSON(),&raw);items:=make([]%s,len(raw));for i,r:=range raw{items[i]=%s{Variant:%s.Which(),raw:r}};return items", expr, itemType, itemType, expr)
	} else {
		fmt.Fprintf(&b, "return %s", expr)
	}
	return itemType, b.String(), decl
}

// hasLinks reports whether a response schema (or any union branch) carries
// _metadata.links.
func (g *generator) hasLinks(s S, seen map[string]bool) bool {
	if ref := str(s["$ref"]); ref != "" {
		n := strings.TrimPrefix(ref, "#/components/schemas/")
		if seen[n] {
			return false
		}
		seen[n] = true
		return g.hasLinks(g.schemas[n], seen)
	}
	for _, k := range []string{"anyOf", "oneOf"} {
		if a, ok := s[k].([]any); ok {
			for _, x := range a {
				if g.hasLinks(obj(x), seen) {
					return true
				}
			}
			return false
		}
	}
	flat := g.flatten(s, map[string]bool{})
	md := obj(obj(flat["properties"])["_metadata"])
	if md == nil || len(md) == 0 {
		return false
	}
	m := g.flatten(md, map[string]bool{})
	_, ok := obj(m["properties"])["links"]
	return ok
}

// arr returns v as a JSON array (nil when it is not one).
func arr(v any) []any { a, _ := v.([]any); return a }

// mergedGeneric turns the anyOf/oneOf body of a generic multi-selection
// operation (getUserGeneric, ...) into one object with an optional property
// per selection field: a multi-selection response holds
// several branches at once, so it is decoded as one envelope with a typed
// field per selection instead of one union branch. A property whose schema
// differs between branches becomes a oneOf of the distinct schemas (open).
// Non-generic bodies are returned unchanged.
func (g *generator) mergedGeneric(id string, body S) S {
	if !strings.HasSuffix(id, "Generic") {
		return body
	}
	branches := arr(body["anyOf"])
	if branches == nil {
		branches = arr(body["oneOf"])
	}
	if len(branches) < 2 {
		return body
	}
	props := map[string][]any{}
	seen := map[string]map[string]bool{}
	var order []string
	var collect func(s S, depth int)
	collect = func(s S, depth int) {
		if depth > 20 {
			return
		}
		if ref := str(s["$ref"]); ref != "" {
			collect(g.schemas[strings.TrimPrefix(ref, "#/components/schemas/")], depth+1)
			return
		}
		for _, part := range arr(s["allOf"]) {
			collect(obj(part), depth+1)
		}
		for _, k := range keys(obj(s["properties"])) {
			p := obj(s["properties"])[k]
			raw, _ := json.Marshal(p)
			if seen[k] == nil {
				seen[k] = map[string]bool{}
				order = append(order, k)
			}
			if !seen[k][string(raw)] {
				seen[k][string(raw)] = true
				props[k] = append(props[k], p)
			}
		}
	}
	for _, b := range branches {
		collect(obj(b), 0)
	}
	merged := S{}
	for _, k := range order {
		if len(props[k]) == 1 {
			merged[k] = props[k][0]
		} else {
			merged[k] = S{"oneOf": props[k]}
		}
	}
	return S{"type": "object", "properties": merged}
}
