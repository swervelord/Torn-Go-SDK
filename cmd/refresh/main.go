// Command refresh fetches the official specification (or reads a local copy)
// for explicit review and, with -pin, records it as the current pinned
// contract.
//
//	go run ./cmd/refresh                                  # download a candidate for review
//	go run ./cmd/refresh -from openapi.json -pin -date 2026-11-29
//
// Without -pin it writes a reviewable candidate and never replaces pinned
// contracts. With -pin it writes spec/openapi-<version>.json and puts a
// provenance entry (version, file, SHA-256, retrieval date, operation and
// schema counts) first in spec/provenance.json; the generators read the
// current contract from that first entry. Regenerate afterwards with
// go run ./cmd/generate, ./cmd/generate-routing and ./cmd/audit.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const sourceURL = "https://www.torn.com/swagger/openapi.json"

func main() {
	out := flag.String("out", "spec/openapi-candidate.json", "destination for a reviewable candidate snapshot (without -pin)")
	from := flag.String("from", sourceURL, "local file path or URL of the OpenAPI document")
	pin := flag.Bool("pin", false, "write spec/openapi-<version>.json and record it first in spec/provenance.json")
	date := flag.String("date", "", "retrieval date for provenance (YYYY-MM-DD; default today, UTC)")
	flag.Parse()
	if err := refresh(*from, *out, *pin, *date); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func read(from string) ([]byte, error) {
	if !strings.HasPrefix(from, "http://") && !strings.HasPrefix(from, "https://") {
		return os.ReadFile(from)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", from, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "Torn-Go-SDK-spec-refresh/1.0")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("spec HTTP status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

// inventory counts operations and component schemas like cmd/check.
func inventory(b []byte) (version string, operations, schemas int, err error) {
	var doc struct {
		Info       struct{ Version string }
		Paths      map[string]map[string]json.RawMessage
		Components struct{ Schemas map[string]json.RawMessage }
	}
	if err = json.Unmarshal(b, &doc); err != nil {
		return "", 0, 0, err
	}
	if doc.Info.Version == "" {
		return "", 0, 0, errors.New("missing specification version")
	}
	for _, methods := range doc.Paths {
		for method := range methods {
			switch method {
			case "get", "post", "put", "patch", "delete", "options", "head":
				operations++
			}
		}
	}
	return doc.Info.Version, operations, len(doc.Components.Schemas), nil
}

func refresh(from, out string, pin bool, date string) error {
	b, err := read(from)
	if err != nil {
		return err
	}
	version, ops, schemas, err := inventory(b)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	if !pin {
		f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return err
		}
		if _, err = f.Write(b); err != nil {
			f.Close()
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
		fmt.Printf("Candidate API %s saved to %s; SHA256 %x (%d operations, %d schemas)\nReview contract changes, then pin it with -from %s -pin.\n", version, out, sum, ops, schemas, out)
		return nil
	}
	if date == "" {
		date = time.Now().UTC().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return fmt.Errorf("invalid -date %q", date)
	}
	file := "spec/openapi-" + version + ".json"
	if existing, err := os.ReadFile(file); err == nil && !bytes.Equal(existing, b) {
		return fmt.Errorf("%s exists with different bytes; refusing to overwrite a pinned snapshot", file)
	}
	if err = os.WriteFile(file, b, 0644); err != nil {
		return err
	}
	raw, err := os.ReadFile("spec/provenance.json")
	if err != nil {
		return err
	}
	var doc struct {
		SourceURL string            `json:"source_url"`
		Snapshots []json.RawMessage `json:"snapshots"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	entry, _ := json.Marshal(struct {
		Version       string `json:"version"`
		File          string `json:"file"`
		SHA256        string `json:"sha256"`
		RetrievedDate string `json:"retrieved_date"`
		Operations    int    `json:"operations"`
		Schemas       int    `json:"schemas"`
	}{version, file, hex.EncodeToString(sum[:]), date, ops, schemas})
	kept := []json.RawMessage{entry}
	for _, s := range doc.Snapshots {
		var v struct{ Version string }
		if json.Unmarshal(s, &v) == nil && v.Version == version {
			continue
		}
		kept = append(kept, s)
	}
	doc.Snapshots = kept
	if doc.SourceURL == "" {
		doc.SourceURL = sourceURL
	}
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile("spec/provenance.json", append(encoded, '\n'), 0644); err != nil {
		return err
	}
	fmt.Printf("Pinned API %s as %s; SHA256 %x (%d operations, %d schemas).\nRegenerate: go run ./cmd/generate && go run ./cmd/generate-routing && go run ./cmd/audit\n", version, file, sum, ops, schemas)
	return nil
}
