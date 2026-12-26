package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var datasetBlobName = regexp.MustCompile(`^[a-f0-9]{64}\.gz$`)

type historicalResponse struct {
	view  *view
	kind  string
	count int
	body  []byte
}

type server struct {
	dir        string
	datasetDir string
	baseURL    string
	dataset    atomic.Pointer[pagesManifest]
	current    atomic.Pointer[view]
	historical chan struct{}
	recent     atomic.Pointer[historicalResponse]
}

func (s *server) handlers() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /aperfs/{file}", s.aperfs)
	mux.HandleFunc("GET /contests", s.contests)
	mux.HandleFunc("GET /manifest", s.manifest)
	mux.HandleFunc("GET /data/{file}", s.blob)
	mux.HandleFunc("GET /"+userscriptName, s.installScript)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, datasetIndex)
		}
	})
	return mux
}

func (s *server) installScript(w http.ResponseWriter, r *http.Request) {
	base := s.baseURL
	if base == "" {
		origin := url.URL{Scheme: "http", Host: r.Host}
		if r.TLS != nil {
			origin.Scheme = "https"
		}
		base = origin.String()
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodHead {
		_, _ = w.Write(renderUserscript(base, userscriptName))
	}
}

func (s *server) manifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method != http.MethodHead {
		if err := json.NewEncoder(w).Encode(s.dataset.Load()); err != nil {
			log.Printf("dataset manifest: %v", err)
		}
	}
}

func (s *server) blob(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	name := r.PathValue("file")
	if !datasetBlobName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	file, err := os.Open(filepath.Join(s.datasetDir, "data", name))
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "dataset file unavailable", http.StatusInternalServerError)
		log.Printf("open dataset file: %v", err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("ETag", strconv.Quote(name))
	http.ServeContent(w, r, name, time.Time{}, file)
}

func (s *server) aperfs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	id := r.PathValue("file")
	v := s.current.Load()
	c, found := v.contests[id]
	if !found {
		http.NotFound(w, r)
		return
	}

	body := v.empty
	if c.rated() {
		track := v.selectTrack(c)
		prior := track.prefix(c)
		switch {
		case len(prior) == len(track.applied):
			body = track.body
		case len(prior) > 0:
			var err error
			body, err = s.historicalBody(r, v, c.Type, prior)
			if errors.Is(err, errLookupBusy) {
				w.Header().Set("Retry-After", "2")
				http.Error(w, "historical lookup busy", http.StatusServiceUnavailable)
				return
			}
			if err != nil {
				log.Printf("lookup %s: %v", c.ID, err)
				http.Error(w, "APerf lookup failed", http.StatusInternalServerError)
				return
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Header().Set("Vary", "Accept-Encoding")
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
		return
	}
	if r.Method != http.MethodHead {
		reader, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			http.Error(w, "APerf lookup failed", http.StatusInternalServerError)
			return
		}
		defer reader.Close()
		_, _ = io.Copy(w, reader)
	}
}

func (s *server) contests(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	if r.Method == http.MethodHead {
		return
	}
	v := s.current.Load()
	rows := make([]contest, 0, len(v.contests))
	for _, c := range v.contests {
		rows = append(rows, c)
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].Start < rows[j].Start || rows[i].Start == rows[j].Start && rows[i].ID < rows[j].ID
	})
	if err := json.NewEncoder(w).Encode(rows); err != nil {
		log.Printf("contest catalog: %v", err)
	}
}

func acceptsGzip(header string) bool {
	for _, coding := range strings.Split(header, ",") {
		encoding, quality, _ := strings.Cut(coding, ";")
		if !strings.EqualFold(strings.TrimSpace(encoding), "gzip") {
			continue
		}
		key, value, hasQuality := strings.Cut(strings.TrimSpace(quality), "=")
		if !hasQuality || key != "q" {
			return true
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		return err == nil && q > 0
	}
	return false
}

var errLookupBusy = errors.New("historical lookup busy")

func (s *server) historicalBody(r *http.Request, v *view, kind string, prior []appliedResult) ([]byte, error) {
	if cached := s.recent.Load(); cached != nil && cached.view == v && cached.kind == kind && cached.count == len(prior) {
		return cached.body, nil
	}
	select {
	case s.historical <- struct{}{}:
		defer func() { <-s.historical }()
	default:
		return nil, errLookupBusy
	}
	body, err := historicalAPerfs(r.Context(), s.dir, prior)
	if err != nil {
		return nil, err
	}
	s.recent.Store(&historicalResponse{view: v, kind: kind, count: len(prior), body: body})
	return body, nil
}

func (s *server) publish(ctx context.Context, st *state) error {
	old := s.current.Load()
	v, err := newView(st, old)
	if err != nil {
		return err
	}
	previous := s.dataset.Load()
	reuse := make(map[string]pagesTrack)
	if old != nil {
		if slices.Equal(old.algorithm.applied, st.Algorithm.Applied) {
			reuse["algorithm"] = previous.Tracks["algorithm"]
		}
		if slices.Equal(old.heuristic.applied, st.Heuristic.Applied) {
			reuse["heuristic"] = previous.Tracks["heuristic"]
		}
	}
	dataset, err := buildDataset(ctx, s.dir, s.datasetDir, st, reuse)
	if err != nil {
		return err
	}
	s.dataset.Store(dataset)
	s.current.Store(v)
	s.recent.Store(nil)
	s.pruneDataset(dataset, previous)
	return nil
}

func (s *server) markDatasetChecked() {
	manifest := *s.dataset.Load()
	manifest.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	s.dataset.Store(&manifest)
}

func (s *server) pruneDataset(current, previous *pagesManifest) {
	keep := make(map[string]bool)
	for _, manifest := range []*pagesManifest{current, previous} {
		if manifest == nil {
			continue
		}
		for _, track := range manifest.Tracks {
			for _, block := range track.Blocks {
				keep[block.Path] = true
			}
			for _, checkpoint := range track.Checkpoints {
				keep[checkpoint.Path] = true
			}
		}
	}
	dir := filepath.Join(s.datasetDir, "data")
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Printf("list dataset files: %v", err)
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() && !keep["data/"+entry.Name()] {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("remove old dataset file: %v", err)
			}
		}
	}
}
