package torn

// The generated inventory is checked against known counts, the README names
// the pinned API version and SDK version, and the typing report lists exactly
// the generated model fields that stay untyped JSON.

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// inventory computes the headline counts from the generated code.
func inventory(t *testing.T) map[string]int {
	t.Helper()
	var coverage struct {
		ComponentSchemaCount int `json:"componentSchemaCount"`
	}
	raw, err := os.ReadFile("spec/model-coverage.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &coverage); err != nil {
		t.Fatal(err)
	}
	paginated, csv := 0, 0
	for _, op := range Operations {
		if operationMetadata[op.ID].Paginated {
			paginated++
		}
		if op.CSV {
			csv++
		}
	}
	files, _ := filepath.Glob(filepath.Join("spec", "shared", "conformance", "*.json"))
	scenarios := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct{ Scenarios []json.RawMessage }
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		scenarios += len(doc.Scenarios)
	}
	return map[string]int{
		"exact operations":                len(Operations),
		"component schemas":               coverage.ComponentSchemaCount,
		"capability-selection helpers":    CapabilityHelperCount(),
		"routing selections":              len(selectionCatalog),
		"selection aliases":               len(selectionAliasCatalog),
		"paginated operations":            paginated,
		"CSV operations":                  csv,
		"shared conformance scenarios":    scenarios,
		"untyped spec fields":             len(typingReportPaths(t)),
		"operations with upstream caches": countCached(),
	}
}

func countCached() int {
	n := 0
	for _, m := range operationMetadata {
		if m.CacheTTLSeconds > 0 {
			n++
		}
	}
	return n
}

func TestInventoryCounts(t *testing.T) {
	inv := inventory(t)
	want := map[string]int{"exact operations": 249, "component schemas": 775, "capability-selection helpers": 214, "routing selections": 212, "selection aliases": 2, "paginated operations": 71, "CSV operations": 3, "shared conformance scenarios": 33, "untyped spec fields": 2, "operations with upstream caches": 15}
	for k, v := range want {
		if inv[k] != v {
			t.Errorf("inventory %s = %d, want %d", k, inv[k], v)
		}
	}
}

// TestReadmeVersions keeps the README install line and compatibility note in
// step with SDKVersion and the pinned API version.
func TestReadmeVersions(t *testing.T) {
	raw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"go get github.com/swervelord/Torn-Go-SDK@v" + SDKVersion, "Torn API v2 " + SpecVersion} {
		if !strings.Contains(text, want) {
			t.Errorf("README.md does not contain %q", want)
		}
	}
	if m := regexp.MustCompile(`@v(\d+\.\d+\.\d+)`).FindAllStringSubmatch(text, -1); len(m) == 0 {
		t.Error("README.md has no versioned install line")
	} else {
		for _, v := range m {
			if v[1] != SDKVersion {
				t.Errorf("README.md mentions v%s; SDKVersion is %s", v[1], SDKVersion)
			}
		}
	}
}

// typingReportPaths returns the report's fields as "Schema.property".
func typingReportPaths(t *testing.T) []string {
	t.Helper()
	var report struct {
		Fields []struct{ Path string } `json:"official_unspecified_fields"`
	}
	raw, err := os.ReadFile("spec/typing-report.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range report.Fields {
		p := strings.TrimPrefix(f.Path, "#/components/schemas/")
		out = append(out, strings.Replace(p, "/properties/", ".", 1))
	}
	sort.Strings(out)
	return out
}

func TestTypingReportListsEveryUntypedField(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "models/types_generated.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && id.Name == "json" && x.Sel.Name == "RawMessage" {
				return true
			}
		case *ast.MapType:
			if sel, ok := x.Value.(*ast.SelectorExpr); ok && sel.Sel.Name == "RawMessage" {
				return true
			}
		case *ast.IndexExpr:
			if sel, ok := x.Index.(*ast.SelectorExpr); ok && sel.Sel.Name == "RawMessage" {
				return true
			}
		}
		return false
	}
	var got []string
	for _, decl := range file.Decls {
		g, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range g.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			for _, f := range st.Fields.List {
				if len(f.Names) == 0 || f.Tag == nil || !f.Names[0].IsExported() || f.Names[0].Name == "AdditionalProperties" || !raw(f.Type) {
					continue
				}
				tag, _ := strconv.Unquote(f.Tag.Value)
				name := strings.Split(strings.TrimPrefix(strings.Split(tag, " ")[0], `json:"`), `"`)[0]
				got = append(got, ts.Name.Name+"."+name)
			}
		}
	}
	sort.Strings(got)
	want := typingReportPaths(t)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("untyped generated fields %v; typing report %v", got, want)
	}
}
