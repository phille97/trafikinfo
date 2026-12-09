package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	index := []indexEntry{
		{Name: "TrainAnnouncement", Versions: []string{"1.8", "1.9"}, Namespace: "Rail.TrafficInfo"},
		{Name: "Camera", Versions: []string{"1.0"}, Namespace: ""},
		{Name: "Twin", Versions: []string{"1.0"}, Namespace: "A"},
		{Name: "Twin", Versions: []string{"1.0"}, Namespace: "B"},
	}

	t.Run("ok", func(t *testing.T) {
		refs, err := resolve(index, map[string][]string{
			"TrainAnnouncement": {"1.9"},
			"Camera":            {"1.0"},
		})
		if err != nil {
			t.Fatal(err)
		}
		want := []schemaRef{
			{Name: "Camera", Version: "1.0"},
			{Name: "TrainAnnouncement", Version: "1.9", Namespace: "Rail.TrafficInfo"},
		}
		if !slices.Equal(refs, want) {
			t.Fatalf("got %v, want %v", refs, want)
		}
		if got := refs[1].qualifiedName(); got != "Rail.TrafficInfo.TrainAnnouncement" {
			t.Fatalf("qualifiedName = %q", got)
		}
	})

	for name, tc := range map[string]struct {
		wanted map[string][]string
		errs   []string
	}{
		"unknown type": {
			wanted: map[string][]string{"Nope": {"1.0"}},
			errs:   []string{"Nope 1.0: object type not in schema index"},
		},
		"unknown version": {
			wanted: map[string][]string{"TrainAnnouncement": {"2.0"}},
			errs:   []string{"version not in schema index", "Rail.TrafficInfo.TrainAnnouncement [1.8 1.9]"},
		},
		"ambiguous": {
			wanted: map[string][]string{"Twin": {"1.0"}},
			errs:   []string{"ambiguous"},
		},
		"reports every problem": {
			wanted: map[string][]string{"Nope": {"1.0"}, "Twin": {"1.0"}, "Camera": {"1.0"}},
			errs:   []string{"Nope", "Twin"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := resolve(index, tc.wanted)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tc.errs {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestDownloadErrorClassification(t *testing.T) {
	serve := func(t *testing.T, h http.HandlerFunc) {
		t.Helper()
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		old := base
		base = srv.URL
		t.Cleanup(func() { base = old })
	}

	t.Run("unreachable API is a download error", func(t *testing.T) {
		serve(t, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "gone fishing", http.StatusNotFound)
		})
		err := download(context.Background(), t.TempDir())
		var dl *downloadError
		if !errors.As(err, &dl) {
			t.Fatalf("got %v (%T), want a *downloadError", err, err)
		}
	})

	t.Run("schema missing from index is not a download error", func(t *testing.T) {
		serve(t, func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `[{"objectTypeName":"Unrelated","versions":["1.0"],"namespace":""}]`)
		})
		err := download(context.Background(), t.TempDir())
		var dl *downloadError
		if err == nil || errors.As(err, &dl) {
			t.Fatalf("got %v, want a plain error", err)
		}
	})
}
