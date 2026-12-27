package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
)

const stateVersion = 1

type average struct {
	Sum    float64
	Weight float64
}

func (a average) add(performance int) average {
	return average{Sum: 0.9*a.Sum + float64(performance), Weight: 0.9*a.Weight + 1}
}

func (a average) value() float64 {
	return math.RoundToEven(a.Sum/a.Weight*100) / 100
}

type appliedResult struct {
	ID       string
	End      int64
	Revision string
}

type track struct {
	Applied []appliedResult
	Users   map[string]average
}

type state struct {
	Version   int
	Contests  map[string]contest
	Algorithm track
	Heuristic track
	Pending   int
	Revised   map[string]string
}

func (s *state) track(kind string) *track {
	if kind == "heuristic" {
		return &s.Heuristic
	}
	return &s.Algorithm
}

func statePath(dir string) string { return filepath.Join(dir, "state.gob") }

func loadState(dir string) (*state, error) {
	f, err := os.Open(statePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return &state{Version: stateVersion}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var result state
	if err := gob.NewDecoder(f).Decode(&result); err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	if result.Version != stateVersion {
		return nil, fmt.Errorf("unsupported state version %d", result.Version)
	}
	return &result, nil
}

func writeAtomic(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".partial-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writeErr := write(f)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func saveState(dir string, s *state) error {
	return writeAtomic(statePath(dir), func(w io.Writer) error {
		return gob.NewEncoder(w).Encode(s)
	})
}

func refreshTrack(ctx context.Context, dir string, t *track, applied []appliedResult) error {
	if slices.Equal(t.Applied, applied) {
		return nil
	}
	start := len(t.Applied)
	if start > len(applied) || !slices.Equal(t.Applied, applied[:start]) {
		// Late, rescheduled and revised results can change the applied prefix.
		t.Users, start = nil, 0
	}
	if t.Users == nil {
		t.Users = make(map[string]average)
	}
	for _, r := range applied[start:] {
		if err := scanResult(ctx, dir, r, t.Users); err != nil {
			return fmt.Errorf("apply %s: %w", r.ID, err)
		}
	}
	t.Applied = applied
	return nil
}

type trackView struct {
	applied []appliedResult
	body    []byte
}

func compressAPerfs(users map[string]average) ([]byte, error) {
	var output bytes.Buffer
	compressed, err := gzip.NewWriterLevel(&output, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	writer := bufio.NewWriter(compressed)
	writer.WriteByte('{')
	first := true
	var number [32]byte
	for user, a := range users {
		if !first {
			writer.WriteByte(',')
		}
		first = false
		// Cached usernames contain only ASCII alphanumerics, underscores and hyphens.
		writer.WriteByte('"')
		writer.WriteString(user)
		writer.WriteString("\":")
		writer.Write(strconv.AppendFloat(number[:0], a.value(), 'f', -1, 64))
	}
	writer.WriteByte('}')
	if err := errors.Join(writer.Flush(), compressed.Close()); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

type view struct {
	contests  map[string]contest
	algorithm trackView
	heuristic trackView
	empty     []byte
}

func newView(s *state, old *view) (*view, error) {
	var empty []byte
	if old == nil {
		var err error
		empty, err = compressAPerfs(nil)
		if err != nil {
			return nil, err
		}
		old = &view{}
	} else {
		empty = old.empty
	}
	algorithm, err := newTrackView(s.Algorithm, old.algorithm, empty)
	if err != nil {
		return nil, err
	}
	heuristic, err := newTrackView(s.Heuristic, old.heuristic, empty)
	if err != nil {
		return nil, err
	}
	return &view{
		contests: s.Contests, empty: empty, algorithm: algorithm, heuristic: heuristic,
	}, nil
}

func newTrackView(t track, old trackView, empty []byte) (trackView, error) {
	if len(t.Applied) == 0 {
		return trackView{body: empty}, nil
	}
	if slices.Equal(t.Applied, old.applied) {
		return old, nil
	}
	body, err := compressAPerfs(t.Users)
	return trackView{applied: t.Applied, body: body}, err
}

func (v *view) selectTrack(c contest) trackView {
	if c.Type == "heuristic" {
		return v.heuristic
	}
	return v.algorithm
}

func (t trackView) prefix(c contest) []appliedResult {
	return t.applied[:sort.Search(len(t.applied), func(i int) bool {
		return t.applied[i].End >= c.Start
	})]
}

func historicalAPerfs(ctx context.Context, dir string, prior []appliedResult) ([]byte, error) {
	averages := make(map[string]average)
	for _, result := range prior {
		if err := scanResult(ctx, dir, result, averages); err != nil {
			return nil, err
		}
	}
	return compressAPerfs(averages)
}

func mergeCatalog(old map[string]contest, published []contest) (map[string]contest, bool) {
	merged := make(map[string]contest, len(old)+len(published))
	maps.Copy(merged, old)
	for _, c := range published {
		merged[c.ID] = c
	}
	changed := !maps.EqualFunc(merged, old, func(a, b contest) bool {
		return a.ID == b.ID && a.Name == b.Name && a.Type == b.Type &&
			a.Start == b.Start && a.Duration == b.Duration && slices.Equal(a.RateRange, b.RateRange)
	})
	return merged, changed
}
