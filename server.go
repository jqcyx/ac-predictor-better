package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
)

//go:embed userscripts/ac-predictor-better.user.js
var userscript []byte

type historicalResponse struct {
	view  *view
	kind  string
	count int
	body  []byte
}

type server struct {
	dir        string
	current    atomic.Pointer[view]
	historical chan struct{}
	recent     atomic.Pointer[historicalResponse]
}

func (s *server) handlers() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /aperfs/{file}", s.aperfs)
	mux.HandleFunc("GET /contests", s.contests)
	mux.HandleFunc("GET /ac-predictor-better.user.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodHead {
			_, _ = w.Write(userscript)
		}
	})
	return mux
}

func (s *server) aperfs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	file := r.PathValue("file")
	id := strings.TrimSuffix(file, ".json")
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

func (s *server) publish(st *state) error {
	v, err := newView(st, s.current.Load())
	if err != nil {
		return err
	}
	s.current.Store(v)
	s.recent.Store(nil)
	return nil
}
