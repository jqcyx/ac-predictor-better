package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func refreshBoundary(value string, contests map[string]contest, through bool) (int64, error) {
	if day, err := time.ParseInLocation(time.DateOnly, value, japan); err == nil {
		if through {
			day = day.AddDate(0, 0, 1)
		}
		return day.Unix(), nil
	}
	c, ok := contests[value]
	if !ok {
		c, ok = contests[strings.ToLower(value)]
	}
	if !ok || c.Type != "algorithm" {
		return 0, fmt.Errorf("%q is not a JST date or a known Algorithm contest ID", value)
	}
	if through {
		return c.Start + 1, nil
	}
	return c.Start, nil
}

// Stage the full range before allowing state.gob to reference any replacement.
func prepareRefresh(ctx context.Context, options syncOptions, histories *historyLookup, st *state, finished []contest) (string, error) {
	from, err := refreshBoundary(options.refreshFrom, st.Contests, false)
	if err != nil {
		return "", fmt.Errorf("-refresh-from: %w", err)
	}
	through := int64(1<<63 - 1)
	if options.refreshThrough != "" {
		through, err = refreshBoundary(options.refreshThrough, st.Contests, true)
		if err != nil {
			return "", fmt.Errorf("-refresh-through: %w", err)
		}
		if through <= from {
			return "", errors.New("refresh end precedes the start")
		}
	}
	var selected []contest
	for _, c := range finished {
		if c.Type == "algorithm" && c.Start >= from && c.Start < through {
			selected = append(selected, c)
		}
	}
	if len(selected) == 0 {
		return "", errors.New("no finished rated Algorithm contests in the refresh range")
	}

	base := ""
	if histories.source != nil {
		base = histories.source.base
	}
	scope := fmt.Sprintf("%d %d %t %q %q", from, through, options.resultsOnly, base, options.resultsDir)
	key := sha256.Sum256([]byte(scope))
	stage := filepath.Join(options.dir, "results", fmt.Sprintf(".refresh-%x", key[:12]))
	if err := os.MkdirAll(stage, 0755); err != nil {
		return "", err
	}
	log.Printf("refresh: %d finished rated Algorithm contests", len(selected))
	for i, c := range selected {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		path := filepath.Join(stage, c.ID+".tsv")
		if _, err := os.Stat(path); err == nil {
			log.Printf("refresh: %d/%d %s already staged", i+1, len(selected), c.ID)
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		fallbacks, err := fetchAndCacheResult(ctx, options, histories, c, path)
		if err != nil {
			return "", fmt.Errorf("refresh %s: %w (rerun the same range to resume)", c.ID, err)
		}
		log.Printf("refresh: %d/%d %s staged (%d capped rows)", i+1, len(selected), c.ID, fallbacks)
	}

	if st.Revised == nil {
		st.Revised = make(map[string]string)
	}
	for _, c := range selected {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := stageRevision(options.dir, stage, c.ID, st.Revised); err != nil {
			return "", fmt.Errorf("refresh %s: %w", c.ID, err)
		}
	}
	return stage, nil
}

func stageRevision(dir, stage, id string, revisions map[string]string) error {
	body, err := os.ReadFile(filepath.Join(stage, id+".tsv"))
	if err != nil {
		return err
	}
	current := appliedResult{ID: id, Revision: revisions[id]}
	old, err := os.ReadFile(current.path(dir))
	if err == nil && bytes.Equal(old, body) {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	sum := sha256.Sum256(body)
	current.Revision = fmt.Sprintf("%x", sum)
	path := current.path(dir)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := writeAtomic(path, func(w io.Writer) error {
			_, err := w.Write(body)
			return err
		}); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	revisions[id] = current.Revision
	return nil
}
