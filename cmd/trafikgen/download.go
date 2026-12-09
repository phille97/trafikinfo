package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// base is a variable so tests can point it at a local server.
var base = "https://data.trafikverket.se"

const (
	indexPath  = "/apb/prod/schema"
	schemaPath = "/apb/prod/schema/%s/%s/data?annotations=true"
	userAgent  = "trafikgen (+https://github.com/phille97/trafikinfo)"

	maxAttempts = 4
)

// trvSchemas are the object types, and the versions of them, that we generate
// code for. Names are the plain object type names as listed in Trafikverket's
// schema index: the namespace is looked up in that index at download time, so
// it doesn't need to be kept in sync by hand.
var trvSchemas = map[string][]string{
	// Choo choo motherfucker
	"RailCrossing":        {"1.5"},
	"ReasonCode":          {"1.0"},
	"TrainAnnouncement":   {"1.9"},
	"RailwayEvent":        {"1.0"},
	"TrainPosition":       {"1.1"},
	"TrainStation":        {"1.4"},
	"TrainStationMessage": {"1.0"},
	// Road surface
	"MeasurementData100": {"1.0"},
	"MeasurementData20":  {"1.0"},
	"PavementData":       {"1.0"},
	"RoadData":           {"1.0"},
	"RoadGeometry":       {"1.0"},
	// Vroom vroom
	"Camera":              {"1.0"},
	"Icon":                {"1.1"},
	"Parking":             {"1.4"},
	"RoadCondition":       {"1.2"},
	"Situation":           {"1.6"},
	"TrafficFlow":         {"1.4"},
	"TrafficSafetyCamera": {"1.0"},
	"TravelTimeRoute":     {"1.5"},
	"WeatherMeasurepoint": {"2.1"},
	"WeatherObservation":  {"2.1"},
	// Toot toot
	"FerryAnnouncement": {"1.2"},
	"FerryRoute":        {"1.2"},
	// and what about the rest?
	"OperativeEvent": {"1.0"},
}

// indexEntry is one object type in Trafikverket's schema index.
type indexEntry struct {
	Name      string   `json:"objectTypeName"`
	Versions  []string `json:"versions"`
	Namespace string   `json:"namespace"`
}

type schemaRef struct {
	Name, Version, Namespace string
}

func (s schemaRef) qualifiedName() string {
	if s.Namespace == "" {
		return s.Name
	}
	return s.Namespace + "." + s.Name
}

func (s schemaRef) String() string {
	return s.qualifiedName() + " @ " + s.Version
}

// downloadError marks a failure to fetch from Trafikverket, such as a
// network error or the API being down: one that may well go away if tried
// again later. Errors from schemas missing in the index are not marked,
// since retrying won't fix those.
type downloadError struct{ err error }

func (e *downloadError) Error() string { return e.err.Error() }
func (e *downloadError) Unwrap() error { return e.err }

func download(ctx context.Context, dir string) error {
	client := &http.Client{Timeout: 30 * time.Second}
	defer client.CloseIdleConnections()

	var index []indexEntry
	if err := fetch(ctx, client, base+indexPath, func(r io.Reader) error {
		return json.NewDecoder(r).Decode(&index)
	}); err != nil {
		return &downloadError{fmt.Errorf("fetching schema index: %w", err)}
	}

	refs, err := resolve(index, trvSchemas)
	if err != nil {
		return err
	}

	// Try every schema even when one fails, so a single run reports all
	// the problems instead of only the first one.
	var errs []error
	for _, ref := range refs {
		u := base + fmt.Sprintf(schemaPath, url.PathEscape(ref.qualifiedName()), ref.Version)
		dst := filepath.Join(dir, fmt.Sprintf("%s_%s.zip", ref.qualifiedName(), ref.Version))
		log.Printf("downloading %s from %s", ref, u)
		if err := fetch(ctx, client, u, func(r io.Reader) error {
			return writeFile(dst, r)
		}); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ref, err))
		}
	}
	if len(errs) > 0 {
		return &downloadError{errors.Join(errs...)}
	}
	return nil
}

// resolve looks every wanted schema up in the index, to find its namespace
// and to verify the version still exists. Results are sorted so runs are
// reproducible.
func resolve(index []indexEntry, wanted map[string][]string) ([]schemaRef, error) {
	byName := map[string][]indexEntry{}
	for _, e := range index {
		byName[e.Name] = append(byName[e.Name], e)
	}

	var refs []schemaRef
	var errs []error
	for name, versions := range wanted {
		for _, version := range versions {
			var matches []indexEntry
			for _, e := range byName[name] {
				if slices.Contains(e.Versions, version) {
					matches = append(matches, e)
				}
			}
			switch len(matches) {
			case 0:
				var available []string
				for _, e := range byName[name] {
					available = append(available, fmt.Sprintf("%s %v", schemaRef{Name: e.Name, Namespace: e.Namespace}.qualifiedName(), e.Versions))
				}
				if len(available) == 0 {
					errs = append(errs, fmt.Errorf("%s %s: object type not in schema index", name, version))
				} else {
					errs = append(errs, fmt.Errorf("%s %s: version not in schema index, available: %s", name, version, strings.Join(available, "; ")))
				}
			case 1:
				refs = append(refs, schemaRef{Name: name, Version: version, Namespace: matches[0].Namespace})
			default:
				errs = append(errs, fmt.Errorf("%s %s: ambiguous, found in %d namespaces", name, version, len(matches)))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	slices.SortFunc(refs, func(a, b schemaRef) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Version, b.Version)
	})
	return refs, nil
}

// fetch GETs u and hands the body to handle, retrying transient failures:
// network errors, 429 and 5xx. Other statuses fail at once with the body
// included in the error.
func fetch(ctx context.Context, client *http.Client, u string, handle func(io.Reader) error) error {
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			wait := time.Duration(1<<(attempt-2)) * time.Second
			log.Printf("retrying in %s: %v", wait, lastErr)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}

		retry, err := fetchOnce(ctx, client, u, handle)
		if err == nil {
			return nil
		}
		if !retry {
			return err
		}
		lastErr = err
	}
	return fmt.Errorf("giving up after %d attempts: %w", maxAttempts, lastErr)
}

func fetchOnce(ctx context.Context, client *http.Client, u string, handle func(io.Reader) error) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return ctx.Err() == nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return retry, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := handle(resp.Body); err != nil {
		// A body cut short is worth another try; anything else isn't.
		return errors.Is(err, io.ErrUnexpectedEOF), err
	}
	return false, nil
}

func writeFile(dst string, r io.Reader) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func extract(_ context.Context, src, dst string) error {
	var archives []string
	if err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && filepath.Ext(path) == ".zip" {
			archives = append(archives, path)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()

	for _, a := range archives {
		log.Printf("extracting %s", filepath.Base(a))
		if err := extractArchive(a, root); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(a), err)
		}
	}
	return nil
}

// extractArchive unpacks a into root. os.Root refuses paths that would
// escape the destination directory.
func extractArchive(a string, root *os.Root) error {
	archive, err := zip.OpenReader(a)
	if err != nil {
		return err
	}
	defer archive.Close()

	for _, file := range archive.File {
		if file.FileInfo().IsDir() {
			if err := root.MkdirAll(file.Name, 0o755); err != nil {
				return err
			}
			continue
		}
		if dir := filepath.Dir(file.Name); dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := extractFile(file, root); err != nil {
			return fmt.Errorf("%s: %w", file.Name, err)
		}
	}
	return nil
}

func extractFile(file *zip.File, root *os.Root) error {
	r, err := file.Open()
	if err != nil {
		return err
	}
	defer r.Close()

	w, err := root.OpenFile(file.Name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}
