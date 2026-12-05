// Command generate-routing derives selection routes from pinned official OpenAPI.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

type obj = map[string]any

var compatibilityTypes map[string]string

type endpoint struct {
	ID         string   `json:"id"`
	Path       string   `json:"path"`
	Parameters []string `json:"parameters"`
	Required   []string `json:"required"`
	Schema     string   `json:"schema"`
}
type capability struct {
	Resource   string     `json:"resource"`
	Name       string     `json:"name"`
	Generic    bool       `json:"generic"`
	Standalone bool       `json:"standalone"`
	Legacy     bool       `json:"legacy"`
	CSV        bool       `json:"csv"`
	Endpoints  []endpoint `json:"endpoints"`
	V2Fallback bool       `json:"v2_fallback,omitempty"`
}

func m(v any) obj {
	if x, ok := v.(map[string]any); ok {
		return x
	}
	return obj{}
}
func a(v any) []any {
	if x, ok := v.([]any); ok {
		return x
	}
	return nil
}
func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
func refs(v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		if r := str(x["$ref"]); r != "" {
			out[strings.TrimPrefix(r, "#/components/schemas/")] = true
		}
		for _, v := range x {
			refs(v, out)
		}
	case []any:
		for _, v := range x {
			refs(v, out)
		}
	}
}
func names(v any, out map[string]bool) {
	x := m(v)
	for _, e := range a(x["enum"]) {
		out[str(e)] = true
	}
	for _, k := range []string{"oneOf", "anyOf"} {
		for _, v := range a(x[k]) {
			names(v, out)
		}
	}
}
func exported(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}
func main() {
	root := "."
	check := false
	for _, arg := range os.Args[1:] {
		if arg == "-check" {
			check = true
		} else {
			root = arg
		}
	}
	version, specFile := currentSpec(root)
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(specFile)))
	must(err)
	var spec obj
	must(json.Unmarshal(data, &spec))
	var overrides struct {
		Aliases          map[string]string   `json:"generic_only_responses"`
		Legacy           map[string][]string `json:"legacy_selections"`
		Compatibility    map[string]string   `json:"compatibility_types"`
		SelectionAliases map[string]struct {
			Target string `json:"target"`
			Since  string `json:"since"`
			Note   string `json:"note"`
		} `json:"selection_aliases"`
	}
	data, err = os.ReadFile(filepath.Join(root, "spec", "routing-overrides.json"))
	must(err)
	must(json.Unmarshal(data, &overrides))
	compatibilityTypes = overrides.Compatibility
	var v1 struct {
		Resources map[string][]string `json:"resources"`
		Filters   []string            `json:"filters"`
		Evidence  string              `json:"evidence"`
	}
	data, err = os.ReadFile(filepath.Join(root, "spec", "v1-catalog.json"))
	must(err)
	must(json.Unmarshal(data, &v1))
	paths := m(spec["paths"])
	schemas := m(m(spec["components"])["schemas"])
	parameters := m(m(spec["components"])["parameters"])
	var catalog []capability
	generic := map[string]endpoint{}
	resources := []string{"company", "faction", "forum", "key", "market", "property", "racing", "torn", "user"}
	for _, r := range resources {
		op := m(m(paths["/"+r])["get"])
		ep := readEndpoint("/"+r, op, parameters)
		if ep.ID == "" {
			ep.ID = "get" + exported(r) + "Generic"
		}
		generic[r] = ep
		sel := map[string]bool{}
		names(schemas[exported(r)+"SelectionName"], sel)
		byName := map[string][]endpoint{}
		standalone := map[string]bool{}
		csv := map[string]bool{}
		genericRefs := map[string]bool{}
		refs(m(op["responses"])["200"], genericRefs)
		inEnum := map[string]bool{}
		for n := range sel {
			inEnum[n] = true
		}
		for _, n := range overrides.Legacy[r] {
			sel[n] = true
		}
		for path, v := range paths {
			if !strings.HasPrefix(path, "/"+r+"/") {
				continue
			}
			parts := strings.Split(path, "/")
			name := strings.ToLower(parts[len(parts)-1])
			if strings.HasPrefix(name, "{") {
				continue
			}
			o := m(m(v)["get"])
			if len(o) == 0 {
				continue
			}
			ep := readEndpoint(path, o, parameters)
			sel[name] = true
			byName[name] = append(byName[name], ep)
			if strings.Contains(strings.ToLower(str(o["description"])), "standalone") {
				standalone[name] = true
			}
			content := m(m(m(o["responses"])["200"])["content"])
			if _, ok := content["text/csv"]; ok {
				csv[name] = true
			}
		}
		for key, schema := range overrides.Aliases {
			if strings.HasPrefix(key, r+"/") {
				name := strings.TrimPrefix(key, r+"/")
				x := ep
				x.Schema = schema
				byName[name] = []endpoint{x}
			}
		}
		ordered := []string{}
		for name := range sel {
			ordered = append(ordered, name)
		}
		sort.Strings(ordered)
		for _, name := range ordered {
			eps := byName[name]
			sort.Slice(eps, func(i, j int) bool { return eps[i].Path < eps[j].Path })
			can := false
			for _, e := range eps {
				if genericRefs[e.Schema] && inEnum[name] {
					can = true
				}
			}
			legacy := len(eps) == 0
			// The v2 selection enum lists some v1-only names as served through
			// Torn's own v1 fallback; those are requested on v2 first.
			catalog = append(catalog, capability{r, name, can && !standalone[name], standalone[name], legacy, csv[name], eps, legacy && inEnum[name]})
		}
	}
	var out bytes.Buffer
	fmt.Fprintln(&out, "// Code generated by go run ./cmd/generate-routing; DO NOT EDIT.\npackage torn\nimport (\"context\";\"encoding/json\"; \"fmt\";\"github.com/swervelord/Torn-Go-SDK/models\";\"github.com/swervelord/Torn-Go-SDK/compat\")")
	catJSON, _ := json.Marshal(catalog)
	genJSON, _ := json.Marshal(generic)
	type legacyEntry struct {
		Resource   string `json:"resource"`
		Name       string `json:"name"`
		LegacyOnly bool   `json:"legacy_only"`
	}
	var legacyCatalog []legacyEntry
	for _, resource := range resources {
		selectionNames := append([]string(nil), v1.Resources[resource]...)
		sort.Strings(selectionNames)
		for _, name := range selectionNames {
			only := true
			for _, c := range catalog {
				if c.Resource == resource && c.Name == name && !c.Legacy {
					only = false
				}
			}
			legacyCatalog = append(legacyCatalog, legacyEntry{resource, name, only})
		}
	}
	legacyJSON, _ := json.Marshal(legacyCatalog)
	filterJSON, _ := json.Marshal(v1.Filters)
	fmt.Fprintf(&out, "var legacySelectionCatalog = func() []LegacySelectionCapability{var v []LegacySelectionCapability;if e:=json.Unmarshal([]byte(%q),&v);e!=nil{panic(e)};return v}()\n", legacyJSON)
	fmt.Fprintf(&out, "var legacyAllowedFilters = func() []string{var v []string;if e:=json.Unmarshal([]byte(%q),&v);e!=nil{panic(e)};return v}()\n", filterJSON)
	fmt.Fprintf(&out, "var selectionCatalog = func() []SelectionCapability {var v []SelectionCapability; if e:=json.Unmarshal([]byte(%q),&v);e!=nil{panic(e)};return v}()\n", catJSON)
	fmt.Fprintf(&out, "var genericCatalog = func() map[string]SelectionEndpoint {var v map[string]SelectionEndpoint;if e:=json.Unmarshal([]byte(%q),&v);e!=nil{panic(e)};return v}()\n", genJSON)
	// Renamed-selection aliases are capability helpers that request their
	// renamed selection; they count toward the capability-helper inventory.
	type alias struct{ resource, name, target, schema, note, since string }
	var aliases []alias
	for _, key := range sortedKeys(overrides.SelectionAliases) {
		d := overrides.SelectionAliases[key]
		resource, name, _ := strings.Cut(key, "/")
		var target *capability
		for i := range catalog {
			if catalog[i].Resource == resource && catalog[i].Name == d.Target {
				target = &catalog[i]
			}
			if catalog[i].Resource == resource && catalog[i].Name == name {
				must(fmt.Errorf("selection alias %s is a current selection", key))
			}
		}
		if target == nil || typedSchema(*target) == "" {
			must(fmt.Errorf("selection alias %s targets missing typed selection %s", key, d.Target))
		}
		aliases = append(aliases, alias{resource, name, d.Target, typedSchema(*target), d.Note, d.Since})
	}
	var aliasRows []map[string]string
	for _, d := range aliases {
		aliasRows = append(aliasRows, map[string]string{"resource": d.resource, "name": d.name, "target": d.target, "since": d.since})
	}
	aliasJSON, _ := json.Marshal(aliasRows)
	fmt.Fprintf(&out, "var selectionAliasCatalog = func() []SelectionAlias{var v []SelectionAlias;if e:=json.Unmarshal([]byte(%q),&v);e!=nil{panic(e)};return v}()\n", aliasJSON)
	for _, r := range resources {
		fmt.Fprintf(&out, "// %sResource marks %s selections; a Batch cannot mix resources.\ntype %sResource struct{}\n", exported(r), r, exported(r))
	}
	for _, r := range resources {
		fmt.Fprintf(&out, "// %sSelections holds the typed %s selection tokens for NewBatch, AddSelection, Fetch and FetchPair.\nvar %sSelections = struct {\n", exported(r), r, exported(r))
		for _, c := range catalog {
			if c.Resource != r || c.CSV {
				continue
			}
			schema := typedSchema(c)
			if schema != "" {
				fmt.Fprintf(&out, "%s Selection[%sResource,%s]\n", exported(c.Name), exported(r), schema)
			}
		}
		for _, d := range aliases {
			if d.resource == r {
				fmt.Fprintf(&out, "// %s is the old name of %s (Torn renamed the selection in API %s); it requests %s.\n%s Selection[%sResource,%s]\n", exported(d.name), exported(d.target), d.since, d.target, exported(d.name), exported(r), d.schema)
			}
		}
		fmt.Fprintln(&out, "}{")
		for _, c := range catalog {
			if c.Resource != r || c.CSV {
				continue
			}
			schema := typedSchema(c)
			if schema != "" {
				fmt.Fprintf(&out, "%s:Selection[%sResource,%s]{name:%q,resource:%q,schema:%q},\n", exported(c.Name), exported(r), schema, c.Name, r, strictSchema(schema))
			}
		}
		for _, d := range aliases {
			if d.resource == r {
				fmt.Fprintf(&out, "%s:Selection[%sResource,%s]{name:%q,resource:%q,schema:%q},\n", exported(d.name), exported(r), d.schema, d.target, r, strictSchema(d.schema))
			}
		}
		fmt.Fprintln(&out, "}")
	}
	typed, raw := 0, 0
	for _, c := range catalog {
		if c.CSV {
			ep := c.Endpoints[0]
			n := exported(c.Resource) + exported(c.Name)
			fmt.Fprintf(&out, "// %s returns the exact CSV text of %s/%s.\n", n, c.Resource, c.Name)
			fmt.Fprintf(&out, "func(c *Client) %s(ctx context.Context,params map[string]any,opts RequestOptions)(string,ExecutionReport,error){b,r,e:=c.DoOperation(ctx,Operation{ID:%q,Path:%q,Method:\"GET\",CSV:true},forwardParams(params),opts);var out string;if e==nil{e=json.Unmarshal(b,&out)};return out,r,e}\n", n, ep.ID, ep.Path)
			typed++
			continue
		}
		n := exported(c.Resource) + exported(c.Name)
		fmt.Fprintf(&out, "// Raw%s requests the %s/%s selection and returns its raw JSON.%s\n", n, c.Resource, c.Name, rawNote(c))
		fmt.Fprintf(&out, "func(c *Client) Raw%s(ctx context.Context,params map[string]any,opts RequestOptions)(ExecutionResult,error){return c.RawSelections(ctx,%q,[]string{%q},params,opts)}\n", n, c.Resource, c.Name)
		raw++
		schema := typedSchema(c)
		if schema != "" {
			fmt.Fprintf(&out, "// %s requests the %s/%s selection and decodes it into %s.\n", n, c.Resource, c.Name, schema)
			fmt.Fprintf(&out, "func(c *Client) %s(ctx context.Context,params map[string]any,opts RequestOptions)(%s,ExecutionReport,error){return Fetch(ctx,c,%sSelections.%s,params,opts)}\n", n, schema, exported(c.Resource), exported(c.Name))
			typed++
		}
	}
	for _, d := range aliases {
		n := exported(d.resource) + exported(d.name)
		t := exported(d.resource) + exported(d.target)
		fmt.Fprintf(&out, "// %s requests the %s/%s selection under its old name %s (renamed in Torn API %s); it is the same as %s.\n", n, d.resource, d.target, d.name, d.since, t)
		fmt.Fprintf(&out, "func(c *Client) %s(ctx context.Context,params map[string]any,opts RequestOptions)(%s,ExecutionReport,error){return c.%s(ctx,params,opts)}\n", n, d.schema, t)
		fmt.Fprintf(&out, "// Raw%s requests the %s/%s selection as raw JSON; it is the same as Raw%s.\n", n, d.resource, d.target, t)
		fmt.Fprintf(&out, "func(c *Client) Raw%s(ctx context.Context,params map[string]any,opts RequestOptions)(ExecutionResult,error){return c.Raw%s(ctx,params,opts)}\n", n, t)
	}
	// v1-only selections without a capability entry (and therefore without a
	// published schema) get raw helpers so every catalogued name is reachable.
	for _, l := range legacyCatalog {
		if !l.LegacyOnly {
			continue
		}
		covered := false
		for _, c := range catalog {
			if c.Resource == l.Resource && c.Name == l.Name {
				covered = true
			}
		}
		if covered {
			continue
		}
		n := exported(l.Resource) + exported(l.Name)
		fmt.Fprintf(&out, "// Raw%s requests the v1-only %s/%s selection and returns its raw JSON. It stays raw: Torn publishes no schema for v1 payloads (see docs/batching.md).\n", n, l.Resource, l.Name)
		fmt.Fprintf(&out, "func(c *Client) Raw%s(ctx context.Context,params map[string]any,opts RequestOptions)(ExecutionResult,error){return c.RawSelections(ctx,%q,[]string{%q},params,opts)}\n", n, l.Resource, l.Name)
		raw++
	}
	// Typed resource facades: client.User().Profile(ctx, UserOptions{...})
	// takes a typed options struct generated from the parameters every endpoint
	// of the resource documents; Extra is the escape hatch forwarded verbatim.
	// Each method calls the matching flat helper.
	for _, r := range resources {
		types := map[string]map[string]bool{}
		for path, v := range paths {
			if path != "/"+r && !strings.HasPrefix(path, "/"+r+"/") {
				continue
			}
			for _, o := range m(v) {
				for _, x := range a(m(o)["parameters"]) {
					p := m(x)
					if ref := str(p["$ref"]); ref != "" {
						p = m(parameters[strings.TrimPrefix(ref, "#/components/parameters/")])
					}
					pn := str(p["name"])
					if pn == "" || pn == "key" || pn == "selections" {
						continue
					}
					s := m(p["schema"])
					if ref := str(s["$ref"]); ref != "" {
						s = m(schemas[strings.TrimPrefix(ref, "#/components/schemas/")])
					}
					t := "any"
					switch str(s["type"]) {
					case "integer":
						t = "*int64"
					case "string":
						t = "*string"
					case "boolean":
						t = "*bool"
					case "array":
						t = "[]string"
					}
					if types[pn] == nil {
						types[pn] = map[string]bool{}
					}
					types[pn][t] = true
				}
			}
		}
		R := exported(r)
		fmt.Fprintf(&out, "// %sOptions are the documented parameters of the %s selection helpers, typed from the pinned specification. Unset fields are not sent; Extra is forwarded verbatim, so new upstream filters need no SDK release. Parameters whose type differs between endpoints (or is a union) are any.\ntype %sOptions struct{\n", R, r, R)
		for _, pn := range sortedKeys(types) {
			t := "any"
			if len(types[pn]) == 1 {
				for k := range types[pn] {
					t = k
				}
			}
			fmt.Fprintf(&out, "// %s is the %q parameter.\n%s %s\n", optionField(pn), pn, optionField(pn), t)
		}
		fmt.Fprintf(&out, "// Extra holds parameters forwarded verbatim.\nExtra map[string]any\n}\n")
		fmt.Fprintf(&out, "// Params returns the set parameters as the map the flat helpers take.\nfunc(o %sOptions)Params()map[string]any{p:=make(map[string]any,len(o.Extra)+4);for k,v:=range o.Extra{p[k]=v};", R)
		for _, pn := range sortedKeys(types) {
			f := "o." + optionField(pn)
			t := "any"
			if len(types[pn]) == 1 {
				for k := range types[pn] {
					t = k
				}
			}
			switch {
			case strings.HasPrefix(t, "*"):
				fmt.Fprintf(&out, "if %s!=nil{p[%q]=*%s};", f, pn, f)
			case strings.HasPrefix(t, "[]"):
				fmt.Fprintf(&out, "if len(%s)>0{p[%q]=%s};", f, pn, f)
			default:
				fmt.Fprintf(&out, "if %s!=nil{p[%q]=%s};", f, pn, f)
			}
		}
		fmt.Fprintln(&out, "return p}")
		fmt.Fprintf(&out, "// %sAPI groups the typed %s selection helpers (client.%s()).\ntype %sAPI struct{c *Client}\n// %s returns the typed %s selection helpers.\nfunc(c *Client)%s()%sAPI{return %sAPI{c}}\n", R, r, R, R, R, r, R, R, R)
		fmt.Fprintf(&out, "// Raw requests any %s selections (known or not) and returns the merged raw JSON.\nfunc(r %sAPI)Raw(ctx context.Context,selections []string,o %sOptions,opts ...RequestOptions)(ExecutionResult,error){options,err:=singleOptions(opts);if err!=nil{return ExecutionResult{},err};return r.c.RawSelections(ctx,%q,selections,o.Params(),options)}\n", r, R, R, r)
		for _, c := range catalog {
			if c.Resource != r {
				continue
			}
			n := exported(c.Resource) + exported(c.Name)
			var result string
			switch {
			case c.CSV:
				result = "string"
			case typedSchema(c) != "":
				result = typedSchema(c)
			default:
				continue
			}
			fmt.Fprintf(&out, "// %s requests the %s/%s selection (see Client.%s).\nfunc(r %sAPI)%s(ctx context.Context,o %sOptions,opts ...RequestOptions)(%s,ExecutionReport,error){options,err:=singleOptions(opts);if err!=nil{var zero %s;return zero,ExecutionReport{},err};return r.c.%s(ctx,o.Params(),options)}\n", exported(c.Name), r, c.Name, n, R, exported(c.Name), R, result, result, n)
		}
		for _, d := range aliases {
			if d.resource != r {
				continue
			}
			fmt.Fprintf(&out, "// %s requests the %s/%s selection under its old name; it is the same as %s.\nfunc(r %sAPI)%s(ctx context.Context,o %sOptions,opts ...RequestOptions)(%s,ExecutionReport,error){return r.%s(ctx,o,opts...)}\n", exported(d.name), r, d.target, exported(d.target), R, exported(d.name), R, d.schema, exported(d.target))
		}
	}
	fmt.Fprintln(&out, `// CompanyDetailed is an alias of CompanyProfile.
func(c *Client) CompanyDetailed(ctx context.Context,params map[string]any,opts RequestOptions)(compat.CompanyDetailedBundle,ExecutionReport,error){return c.CompanyProfile(ctx,params,opts)}
// TornStock requests torn/stocks for one stock id.
func(c *Client) TornStock(ctx context.Context,params map[string]any,opts RequestOptions)(compat.TornStockBundle,ExecutionReport,error){var out compat.TornStockBundle;if _,ok:=parameterValue(params,"id");!ok{return out,ExecutionReport{},fmt.Errorf("stock requires id")};return DecodeSelections(ctx,c,"torn",[]string{"stocks"},params,opts,func(b json.RawMessage)(compat.TornStockBundle,error){var v compat.TornStockBundle;e:=json.Unmarshal(b,&v);return v,e})}`)
	typed += 2
	formatted, err := format.Source(out.Bytes())
	must(err)
	writeOutput(filepath.Join(root, "selections_generated.go"), formatted, check)
	manifest := obj{"source": "https://www.torn.com/swagger/openapi.json", "version": version, "capabilities": catalog, "typed_helpers": typed, "raw_helpers": raw, "selection_aliases": aliasRows, "capability_helpers": len(catalog) + len(aliases), "v1_catalog": legacyCatalog, "v1_evidence": v1.Evidence, "derivation": "Selection enums plus exact endpoint path tails; generic support requires response schema membership in generic anyOf. oneOf response bodies use their first (default) branch. Standalone from endpoint description. CSV from content type. Legacy only for enum selections without exact v2 endpoint."}
	b, _ := json.MarshalIndent(manifest, "", "  ")
	writeOutput(filepath.Join(root, "spec", "routing-manifest.json"), append(b, '\n'), check)
	fmt.Printf("Generated %d selections (+%d renamed-selection aliases = %d capability helpers), %d typed helpers, %d raw helpers\n", len(catalog), len(aliases), len(catalog)+len(aliases), typed, raw)
}

// strictSchema returns the models registry name strict validation uses for a
// typed selection, or "" for compat bundles (validated by their own decoders).
func strictSchema(schema string) string {
	if strings.HasPrefix(schema, "models.") {
		return strings.TrimPrefix(schema, "models.")
	}
	return ""
}

// rawNote documents why a v1-only selection has no typed helper.
func rawNote(c capability) string {
	if c.Legacy && typedSchema(c) == "" {
		return " It is v1-only and stays raw: Torn publishes no schema for it (see docs/batching.md)."
	}
	return ""
}
func writeOutput(path string, data []byte, check bool) {
	if check {
		existing, e := os.ReadFile(path)
		must(e)
		if !bytes.Equal(existing, data) {
			must(fmt.Errorf("generated output stale: %s", path))
		}
		return
	}
	must(os.WriteFile(path, data, 0644))
}
func typedSchema(c capability) string {
	if name := compatibilityTypes[c.Resource+"/"+c.Name]; name != "" {
		return "compat." + name
	}
	schema := ""
	for _, e := range c.Endpoints {
		if e.Schema == "" {
			continue
		}
		if schema != "" && schema != e.Schema {
			return ""
		}
		schema = e.Schema
	}
	if schema == "" {
		return ""
	}
	return "models." + schema
}
func readEndpoint(path string, op obj, parameters obj) endpoint {
	ep := endpoint{ID: str(op["operationId"]), Path: path}
	for _, v := range a(op["parameters"]) {
		p := m(v)
		if ref := str(p["$ref"]); ref != "" {
			p = m(parameters[strings.TrimPrefix(ref, "#/components/parameters/")])
		}
		name := str(p["name"])
		if str(p["in"]) == "path" {
			ep.Required = append(ep.Required, name)
		} else if str(p["in"]) == "query" {
			ep.Parameters = append(ep.Parameters, name)
		}
	}
	r := m(m(m(m(op["responses"])["200"])["content"])["application/json"])
	schema := m(r["schema"])
	if branches := a(schema["oneOf"]); len(branches) > 0 {
		// A oneOf body chosen by a query parameter (user/honors and user/medals
		// by cat): the selection without that parameter returns the first,
		// documented default branch.
		schema = m(branches[0])
	}
	ep.Schema = strings.TrimPrefix(str(schema["$ref"]), "#/components/schemas/")
	sort.Strings(ep.Parameters)
	sort.Strings(ep.Required)
	return ep
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}

// currentSpec returns the version and file of the pinned current contract:
// the first snapshot of spec/provenance.json (written by go run ./cmd/refresh -pin).
func currentSpec(root string) (version, file string) {
	var p struct {
		Snapshots []struct{ Version, File string }
	}
	raw, err := os.ReadFile(filepath.Join(root, "spec", "provenance.json"))
	must(err)
	must(json.Unmarshal(raw, &p))
	if len(p.Snapshots) == 0 {
		must(fmt.Errorf("spec/provenance.json has no snapshots"))
	}
	return p.Snapshots[0].Version, p.Snapshots[0].File
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// optionField names an options struct field after its parameter.
func optionField(param string) string {
	switch param {
	case "id":
		return "ID"
	case "ids":
		return "IDs"
	}
	return exported(param)
}
