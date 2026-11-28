package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This fixture is also consumed by the JavaScript tests, comparing the browser
// reconstruction with the real Go HTTP handler rather than duplicating formulas.
func TestPagesExportFixture(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "results"), 0755); err != nil {
		t.Fatal(err)
	}
	st := &state{Version: stateVersion, Contests: map[string]contest{}}
	for i := 0; i < 132; i++ {
		id := fmt.Sprintf("event-%03d", i)
		end := int64(1000 + i*10)
		if i == 1 {
			end = 1000
		} // Equal end times retain their applied ordering.
		c := contest{ID: id, Name: id, Type: "algorithm", Start: end - 5, Duration: 5, RateRange: []int{-10000, 1999}}
		st.Contests[id] = c
		rows := fmt.Sprintf("user\t%d\nzero\t0\nnegative\t-%d\n__proto__\t100\n", i*10, i)
		if i >= 128 {
			rows += "lateEntrant\t2300\n"
		}
		if err := os.WriteFile(resultPath(dir, id), []byte(rows), 0600); err != nil {
			t.Fatal(err)
		}
		st.Algorithm.Applied = append(st.Algorithm.Applied, appliedResult{ID: id, End: end})
	}
	st.Heuristic.Applied = []appliedResult{{ID: "heuristic-result", End: 2000}}
	if err := os.WriteFile(resultPath(dir, "heuristic-result"), []byte("user\t700\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for id, c := range map[string]contest{
		"live":    {ID: "live", Name: "Live", Type: "algorithm", Start: 3000, Duration: 100, RateRange: []int{-10000, 1999}},
		"old":     {ID: "old", Name: "Old", Type: "algorithm", Start: 2250, Duration: 100, RateRange: []int{-10000, 1999}},
		"overlap": {ID: "overlap", Name: "Overlap", Type: "algorithm", Start: 2290, Duration: 100, RateRange: []int{-10000, 1999}},
		"before":  {ID: "before", Name: "Before", Type: "algorithm", Start: 1000, Duration: 100, RateRange: []int{-10000, 1999}},
		"ahc":     {ID: "ahc", Name: "AHC", Type: "heuristic", Start: 3000, Duration: 100, RateRange: []int{-10000, 10000}},
		"unrated": {ID: "unrated", Name: "Unrated", Type: "algorithm", Start: 3000, Duration: 100, RateRange: []int{1, 0}},
	} {
		st.Contests[id] = c
	}
	// refreshTrack only rebuilds when Applied changes.
	algorithm := st.Algorithm.Applied
	heuristic := st.Heuristic.Applied
	st.Algorithm.Applied = nil
	st.Heuristic.Applied = nil
	if err := refreshTrack(context.Background(), dir, &st.Algorithm, algorithm); err != nil {
		t.Fatal(err)
	}
	if err := refreshTrack(context.Background(), dir, &st.Heuristic, heuristic); err != nil {
		t.Fatal(err)
	}
	if err := saveState(dir, st); err != nil {
		t.Fatal(err)
	}
	out := os.Getenv("PAGES_FIXTURE_DIR")
	if out == "" {
		out = filepath.Join(t.TempDir(), "site")
	}
	if err := exportPages(context.Background(), dir, out); err != nil {
		t.Fatal(err)
	}
	if err := exportPages(context.Background(), dir, out); err == nil {
		t.Fatal("must reject a nonempty output directory")
	}
	var manifest pagesManifest
	body, err := os.ReadFile(filepath.Join(out, "manifest"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Tracks["algorithm"].Blocks) != 3 || len(manifest.Tracks["algorithm"].Checkpoints) != 2 {
		t.Fatal("wrong block/checkpoint boundaries")
	}
	if err := filepath.WalkDir(out, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".json") {
			t.Errorf("legacy JSON file exported: %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{dir: dir, historical: make(chan struct{}, 1)}
	if err := s.publish(st); err != nil {
		t.Fatal(err)
	}
	expected := map[string]map[string]float64{}
	for _, id := range []string{"live", "old", "overlap", "before", "ahc", "unrated"} {
		rec := httptest.NewRecorder()
		s.handlers().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/aperfs/"+id, nil))
		var data map[string]float64
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &data) != nil {
			t.Fatalf("handler %s: %d", id, rec.Code)
		}
		expected[id] = data
	}
	if os.Getenv("PAGES_FIXTURE_DIR") != "" {
		body, err := json.Marshal(expected)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "expected-test-data"), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPagesExportRequiresInitializedData(t *testing.T) {
	if err := exportPages(context.Background(), t.TempDir(), filepath.Join(t.TempDir(), "site")); err == nil {
		t.Fatal("empty data must not be published")
	}
}
