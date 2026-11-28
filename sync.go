package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type syncOptions struct {
	dir         string
	catalog     string
	resultsDir  string
	resultsOnly bool
	full        bool
	delay       time.Duration
}

func lockData(dir string) (func(), error) {
	if err := os.MkdirAll(filepath.Join(dir, "results"), 0755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "sync.lock")
	lock, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("%s exists: another updater may be using this data directory", path)
	}
	if err != nil {
		return nil, err
	}
	_, _ = fmt.Fprintln(lock, os.Getpid())
	_ = lock.Close()
	return func() { _ = os.Remove(path) }, nil
}

func syncData(ctx context.Context, source *atcoder, options syncOptions) (*state, error) {
	old, err := loadState(options.dir)
	if err != nil {
		return nil, err
	}
	var published []contest
	if options.catalog != "" {
		published, err = readCatalog(options.catalog)
	} else {
		published, err = source.updateCatalog(ctx, old.Contests, options.full || len(old.Contests) == 0)
	}
	if err != nil {
		return nil, fmt.Errorf("read contest catalog: %w", err)
	}
	contests, changed := mergeCatalog(old.Contests, published)
	old.Contests = contests
	finished := make([]contest, 0, len(contests))
	cutoff := time.Now().Add(-options.delay).Unix()
	for _, c := range contests {
		if c.rated() && c.end() <= cutoff {
			finished = append(finished, c)
		}
	}
	slices.SortFunc(finished, func(a, b contest) int {
		switch {
		case a.end() < b.end():
			return -1
		case a.end() > b.end():
			return 1
		default:
			return strings.Compare(a.ID, b.ID)
		}
	})

	var algorithm, heuristic []appliedResult
	var fetchError error
	pending, fetched, fallbacks := 0, 0, 0
	histories := historyLookup{source: source, users: make(map[string]map[string]int)}
	for _, c := range finished {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := resultPath(options.dir, c.ID)
		if _, err := os.Stat(path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			if fetchError != nil && options.resultsDir == "" {
				pending++
				continue
			}
			input, err := fetchResult(ctx, source, options.resultsDir, c.ID)
			if err == nil {
				var n int
				var history func(string) (int, bool, error)
				if !options.resultsOnly && options.resultsDir == "" {
					history = func(user string) (int, bool, error) { return histories.performance(ctx, c.ID, user) }
				}
				n, err = cacheResults(path, input, c, history)
				_ = input.Close()
				if err == nil {
					fetched++
					fallbacks += n
				}
			}
			if err != nil {
				pending++
				if fetchError == nil && (options.resultsDir != "" || !errors.Is(err, errResultsPending)) {
					fetchError = fmt.Errorf("%s: %w", c.ID, err)
				}
				continue
			}
			log.Printf("cached %s", c.ID)
		}
		r := appliedResult{ID: c.ID, End: c.end()}
		if c.Type == "heuristic" {
			heuristic = append(heuristic, r)
		} else {
			algorithm = append(algorithm, r)
		}
	}

	if changed || !slices.Equal(old.Algorithm.Applied, algorithm) ||
		!slices.Equal(old.Heuristic.Applied, heuristic) || old.Pending != pending {
		if err := refreshTrack(ctx, options.dir, &old.Algorithm, algorithm); err != nil {
			return nil, err
		}
		if err := refreshTrack(ctx, options.dir, &old.Heuristic, heuristic); err != nil {
			return nil, err
		}
		old.Pending = pending
		if err := saveState(options.dir, old); err != nil {
			return nil, err
		}
	} else {
		old = nil
	}
	log.Printf("sync: %d contests, %d completed results, %d newly cached, %d pending, %d new rows using capped Performance",
		len(contests), len(algorithm)+len(heuristic), fetched, pending, fallbacks)
	return old, fetchError
}
