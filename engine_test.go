package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCappedHistoryReusedAcrossContests(t *testing.T) {
	requests := 0
	source := &atcoder{
		base: "https://atcoder.jp",
		client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			if r.URL.RequestURI() != "/users/CasedUser/history/json?contestType=algorithm" || r.Header.Get("Cookie") != "" {
				t.Fatalf("unexpected history request %s", r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[
				{"ContestScreenName":"abc430.contest.atcoder.jp","IsRated":true,"InnerPerformance":3322},
				{"ContestScreenName":"abc485.contest.atcoder.jp","IsRated":true,"InnerPerformance":2850}
			]`))}, nil
		})},
	}
	histories := historyLookup{source: source, users: make(map[string]map[string]int)}
	for id, want := range map[string]int{"abc430": 3322, "abc485": 2850} {
		perf, found, err := histories.performance(context.Background(), id, "CasedUser")
		if err != nil || !found || perf != want {
			t.Fatalf("%s: got %d, %v, %v", id, perf, found, err)
		}
	}
	if requests != 1 {
		t.Fatalf("expected one history request, got %d", requests)
	}
}

func TestOfficialEndpointAfterLateResult(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	release, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	rated := []int{-10000, 1999}
	catalog := []contest{
		{ID: "first", Name: "First", Type: "algorithm", Start: 10, Duration: 10, RateRange: rated},
		{ID: "second", Name: "Second", Type: "algorithm", Start: 20, Duration: 10, RateRange: rated},
		{ID: "ahc", Name: "AHC", Type: "heuristic", Start: 20, Duration: 10, RateRange: rated},
		{ID: "next", Name: "Next", Type: "algorithm", Start: 31, Duration: 10, RateRange: rated},
		{ID: "ahc-next", Name: "AHC Next", Type: "heuristic", Start: 31, Duration: 10, RateRange: rated},
		{ID: "overlap", Name: "Overlap", Type: "algorithm", Start: 21, Duration: 10, RateRange: rated},
	}
	catalogPath := filepath.Join(dir, "catalog.json")
	body, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalogPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	cache := func(c contest, result string, history func(string) (int, bool, error)) {
		t.Helper()
		if n, err := cacheResults(resultPath(dir, c.ID), strings.NewReader(result), c, history); err != nil || n != 0 {
			t.Fatalf("cache %s: %d fallbacks, %v", c.ID, n, err)
		}
	}
	cache(catalog[1], `[{"UserScreenName":"CasedUser","IsRated":true,"Performance":2400},{"UserScreenName":"ignored","IsRated":false}]`,
		func(user string) (int, bool, error) {
			if user != "CasedUser" {
				t.Fatalf("wrong history user %s", user)
			}
			return 3300, true, nil
		})
	cache(catalog[2], `[{"UserScreenName":"CasedUser","IsRated":true,"Performance":500}]`, nil)
	options := syncOptions{dir: dir, catalog: catalogPath, resultsDir: dir}
	partial, err := syncData(ctx, nil, options)
	if err == nil || partial == nil || partial.Pending != 4 {
		t.Fatalf("expected partial initial import: %#v, %v", partial, err)
	}
	cache(catalog[0], `[{"UserScreenName":"CasedUser","IsRated":true,"Performance":900,"InnerPerformance":1000}]`, nil)
	st, err := syncData(ctx, nil, options)
	if err == nil || st == nil || st.Pending != 3 {
		t.Fatalf("expected late import to be published: %#v, %v", st, err)
	}
	s := &server{dir: dir, datasetDir: t.TempDir(), historical: make(chan struct{}, 1)}
	if err := s.publish(ctx, st); err != nil {
		t.Fatal(err)
	}
	h := s.handlers()
	cases := []struct {
		path string
		want float64
	}{
		{path: "/aperfs/next", want: 2210.53},
		{path: "/aperfs/ahc-next", want: 500},
		{path: "/aperfs/overlap", want: 1000},
		{path: "/aperfs/second", want: 0}, // first ended exactly at the start
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Origin", "https://atcoder.jp")
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "*" ||
			rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("%s: HTTP %d, %v", tc.path, rec.Code, rec.Header())
		}
		compressed, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]float64
		if err := json.NewDecoder(compressed).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		compressed.Close()
		if payload == nil || payload["CasedUser"] != tc.want || (tc.want == 0 && len(payload) != 0) {
			t.Fatalf("%s: unexpected payload %v", tc.path, payload)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/contest-details.json", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unexpected second endpoint, got HTTP %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/aperfs/next.json", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("legacy endpoint must be disabled, got HTTP %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/contests", nil))
	var listed []contest
	if rec.Code != http.StatusOK || json.NewDecoder(rec.Body).Decode(&listed) != nil || len(listed) != len(catalog) {
		t.Fatalf("unexpected catalog response: HTTP %d, %v", rec.Code, listed)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/aperfs/next", nil))
	var plaintext map[string]float64
	if rec.Code != 200 || json.NewDecoder(rec.Body).Decode(&plaintext) != nil || plaintext["CasedUser"] != 2210.53 {
		t.Fatalf("unexpected identity response: HTTP %d, %v", rec.Code, plaintext)
	}
}
