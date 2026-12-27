package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRefreshReplacesCompleteRangeAndResumes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	release, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	start := time.Date(2020, 11, 1, 0, 0, 0, 0, japan).Unix()
	ids := []string{"before", "abc430", "abc431", "after", "ahc"}
	catalog := make([]contest, 0, len(ids))
	for i, id := range ids {
		catalog = append(catalog, contest{
			ID: id, Name: id, Type: "algorithm", Start: start + int64(i)*3600,
			Duration: 600, RateRange: []int{-10000, 1999},
		})
	}
	catalog[4].Type = "heuristic"
	catalog[4].Start = catalog[1].Start
	catalogPath := filepath.Join(dir, "catalog.json")
	for _, c := range catalog {
		body := []byte("kept\t1000\n")
		if c.ID == "abc430" {
			body = append(body, []byte("removed\t1500\n")...)
		}
		if err := os.WriteFile(resultPath(dir, c.ID), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	future := catalog[0]
	future.ID, future.Start = "next", time.Date(2099, 1, 1, 0, 0, 0, 0, japan).Unix()
	catalog = append(catalog, future)
	body, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalogPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	options := syncOptions{dir: dir, catalog: catalogPath}
	original, err := syncData(ctx, nil, options)
	if err != nil {
		t.Fatal(err)
	}
	service := &server{dir: dir, datasetDir: t.TempDir(), historical: make(chan struct{}, 1)}
	if err := service.publish(ctx, original); err != nil {
		t.Fatal(err)
	}
	oldRevision := service.dataset.Load().Tracks["algorithm"].Revisions
	var requests []string
	failing := true
	source := &atcoder{base: "https://atcoder.invalid", client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.Path)
		code, raw := http.StatusOK, "[{\"UserScreenName\":\"kept\",\"IsRated\":true,\"InnerPerformance\":2000}]"
		if r.URL.Path == "/contests/abc431/results/json" && failing {
			code, raw = http.StatusInternalServerError, ""
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})}}
	options.refreshFrom, options.refreshThrough = "ABC430", "abc431"
	if refreshed, err := syncData(ctx, source, options); err == nil || refreshed != nil {
		t.Fatalf("failed range must not be published, got %v, %v", refreshed, err)
	}
	assertDictionary := func(id string, want map[string]float64) {
		t.Helper()
		response := httptest.NewRecorder()
		service.handlers().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/aperfs/"+id, nil))
		var got map[string]float64
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || response.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: HTTP %d, got %v, want %v", id, response.Code, got, want)
		}
	}
	assertDictionary("after", map[string]float64{"kept": 1000, "removed": 1500})
	assertDictionary("next", map[string]float64{"kept": 1000, "removed": 1500})
	failed, err := loadState(dir)
	if err != nil || !reflect.DeepEqual(failed, original) {
		t.Fatalf("failed refresh changed durable state: %v", err)
	}
	failing = false
	refreshed, err := syncData(ctx, source, options)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/contests/abc430/results/json", "/contests/abc431/results/json", "/contests/abc431/results/json"}; !slices.Equal(requests, want) {
		t.Fatalf("requests %v, want %v", requests, want)
	}
	if !reflect.DeepEqual(original.Heuristic, refreshed.Heuristic) {
		t.Fatal("Algorithm refresh changed Heuristic state")
	}
	if err := service.publish(ctx, refreshed); err != nil {
		t.Fatal(err)
	}
	assertDictionary("abc430", map[string]float64{"kept": 1000})
	assertDictionary("after", map[string]float64{"kept": 1701.11})
	latest := (average{}).add(1000).add(2000).add(2000).add(1000)
	assertDictionary("next", map[string]float64{"kept": latest.value()})

	saved := service.dataset.Load().Tracks["algorithm"].Revisions
	if saved[0] != oldRevision[0] || saved[1] == oldRevision[1] || saved[3] == oldRevision[3] {
		t.Fatal("refresh did not update history revisions from the first changed result onwards")
	}
	if got := refreshed.Algorithm.Users["kept"]; got != latest {
		t.Fatalf("latest weighted average %v, want %v", got, latest)
	}
	out := filepath.Join(t.TempDir(), "site")
	if err := exportPages(ctx, dir, out, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "manifest"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest pagesManifest
	if err := json.Unmarshal(data, &manifest); err != nil || !slices.Equal(saved, manifest.Tracks["algorithm"].Revisions) {
		t.Fatalf("static export did not use refreshed scores: %v", err)
	}

	options.refreshFrom, options.refreshThrough = "", ""
	if later, err := syncData(ctx, source, options); err != nil || later != nil || len(requests) != 3 {
		t.Fatalf("incremental sync did not retain active replacements: %v, %v, %v", later, err, requests)
	}
}

func TestRefreshDateBoundariesUseJST(t *testing.T) {
	for _, tc := range []struct {
		value   string
		through bool
		want    string
	}{
		{"2026-12-08", false, "2026-12-07T15:00:00Z"},
		{"2026-12-11", true, "2026-12-11T15:00:00Z"},
	} {
		bound, err := refreshBoundary(tc.value, nil, tc.through)
		if got := time.Unix(bound, 0).UTC().Format(time.RFC3339); err != nil || got != tc.want {
			t.Errorf("%s through=%t: got %s (%v), want %s", tc.value, tc.through, got, err, tc.want)
		}
	}
	if _, err := refreshBoundary("2026-02-30", nil, false); err == nil {
		t.Error("invalid dates should be rejected")
	}
	if _, err := refreshBoundary("abc-unknown", nil, false); err == nil {
		t.Error("unknown contests should be rejected")
	}
}
