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
	dir            string
	catalog        string
	resultsDir     string
	resultsOnly    bool
	full           bool
	delay          time.Duration
	refreshFrom    string
	refreshThrough string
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

	histories := historyLookup{source: source, users: make(map[string]map[string]int)}
	var stagedDir string
	if options.refreshFrom != "" {
		stagedDir, err = prepareRefresh(ctx, options, &histories, old, finished)
		if err != nil {
			return nil, err
		}
	}

	var algorithm, heuristic []appliedResult
	var fetchError error
	pending, fetched, fallbacks := 0, 0, 0
	for _, c := range finished {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := appliedResult{ID: c.ID, End: c.end(), Revision: old.Revised[c.ID]}
		path := r.path(options.dir)
		if _, err := os.Stat(path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			if stagedDir != "" || fetchError != nil && options.resultsDir == "" {
				pending++
				continue
			}
			n, err := fetchAndCacheResult(ctx, options, &histories, c, path)
			if err != nil {
				pending++
				if fetchError == nil && (options.resultsDir != "" || !errors.Is(err, errResultsPending)) {
					fetchError = fmt.Errorf("%s: %w", c.ID, err)
				}
				continue
			}
			fetched++
			fallbacks += n
			log.Printf("cached %s", c.ID)
		}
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
	if stagedDir != "" {
		if err := os.RemoveAll(stagedDir); err != nil {
			return old, fmt.Errorf("remove completed refresh staging area: %w", err)
		}
	}
	log.Printf("sync: %d contests, %d completed results, %d newly cached, %d pending, %d new rows using capped Performance",
		len(contests), len(algorithm)+len(heuristic), fetched, pending, fallbacks)
	return old, fetchError
}

func fetchAndCacheResult(ctx context.Context, options syncOptions, histories *historyLookup, c contest, path string) (int, error) {
	input, err := fetchResult(ctx, histories.source, options.resultsDir, c.ID)
	if err != nil {
		return 0, err
	}
	defer input.Close()
	var history func(string) (int, bool, error)
	if !options.resultsOnly && options.resultsDir == "" {
		history = func(user string) (int, bool, error) { return histories.performance(ctx, c.ID, user) }
	}
	return cacheResults(path, input, c, history)
}
