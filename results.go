package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxResultsBytes = 64 << 20

var username = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type atcoder struct {
	client   *http.Client
	base     string
	interval time.Duration
	next     time.Time
}

type upstreamStatus struct {
	path string
	code int
}

func (err upstreamStatus) Error() string {
	return fmt.Sprintf("AtCoder %s returned HTTP %d", err.path, err.code)
}

func (src *atcoder) get(ctx context.Context, path string) (io.ReadCloser, error) {
	if pause := time.Until(src.next); pause > 0 {
		timer := time.NewTimer(pause)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, src.base+path, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "ac-predictor-better/1.0")
	src.next = time.Now().Add(src.interval)
	response, err := src.client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusOK {
		return response.Body, nil
	}
	response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusServiceUnavailable {
		header := response.Header.Get("Retry-After")
		retry, err := http.ParseTime(header)
		if seconds, parseErr := strconv.ParseInt(header, 10, 32); parseErr == nil && seconds > 0 {
			retry, err = time.Now().Add(time.Duration(seconds)*time.Second), nil
		}
		if err == nil && retry.After(src.next) {
			src.next = retry
		}
	}
	return nil, upstreamStatus{path: path, code: response.StatusCode}
}

func endJSON(decoder *json.Decoder) error {
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("unexpected data after JSON")
	}
	return nil
}

var errResultsPending = errors.New("rated results are not available yet")

type resultRow struct {
	User        string `json:"UserScreenName"`
	Rated       *bool  `json:"IsRated"`
	Performance *int   `json:"Performance"`
	Inner       *int   `json:"InnerPerformance"`
}

type cappedRow struct {
	user string
	perf int
}

// Keep only rated usernames and their raw performance for rebuilding old views.
func cacheResults(path string, input io.Reader, c contest, history func(string) (int, bool, error)) (fallbacks int, err error) {
	limited := &io.LimitedReader{R: input, N: maxResultsBytes + 1}
	decoder := json.NewDecoder(limited)
	err = writeAtomic(path, func(output io.Writer) error {
		open, err := decoder.Token()
		if err != nil {
			return err
		}
		if open != json.Delim('[') {
			return errors.New("results must be a JSON array")
		}
		writer := bufio.NewWriter(output)
		seen := make(map[string]struct{})
		var capped []cappedRow
		for decoder.More() {
			var row resultRow
			if err := decoder.Decode(&row); err != nil {
				return err
			}
			if row.Rated == nil {
				return errors.New("result is missing IsRated")
			}
			if !*row.Rated {
				continue
			}
			if !username.MatchString(row.User) {
				return fmt.Errorf("invalid rated username %q", row.User)
			}
			user := row.User
			if _, duplicate := seen[user]; duplicate {
				return fmt.Errorf("duplicate rated result for %q", row.User)
			}
			seen[user] = struct{}{}
			perf := row.Inner
			if perf == nil {
				perf = row.Performance
			}
			if perf == nil || *perf < -100000 || *perf > 100000 {
				return fmt.Errorf("invalid performance for %q", row.User)
			}
			if row.Inner == nil && c.Type == "algorithm" && c.RateRange[1] < 4000 && *perf == c.RateRange[1]+401 {
				capped = append(capped, cappedRow{user, *perf})
				continue
			}
			if _, err := fmt.Fprintf(writer, "%s\t%d\n", user, *perf); err != nil {
				return err
			}
		}
		if _, err := decoder.Token(); err != nil {
			return err
		}
		if err := endJSON(decoder); err != nil {
			return err
		}
		if limited.N == 0 {
			return errors.New("results exceed the size limit")
		}
		if len(seen) == 0 {
			return errResultsPending
		}
		for _, row := range capped {
			resolved := false
			if history != nil {
				perf, ok, err := history(row.user)
				if err != nil {
					return fmt.Errorf("history for %s: %w", row.user, err)
				}
				if ok {
					row.perf, resolved = perf, true
				}
			}
			if !resolved {
				fallbacks++
			}
			if _, err := fmt.Fprintf(writer, "%s\t%d\n", row.user, row.perf); err != nil {
				return err
			}
		}
		return writer.Flush()
	})
	return fallbacks, err
}

const maxCachedHistories = 256
const maxCachedHistoryResults = 16384

// One public history response can repair capped performances in several contests.
// Keep this cache for a single sync so recent results get a fresh lookup next time.
type historyLookup struct {
	source  *atcoder
	users   map[string]map[string]int
	entries int
}

func (h *historyLookup) performance(ctx context.Context, contestID, user string) (int, bool, error) {
	results, cached := h.users[user]
	if !cached {
		var err error
		results, err = h.source.algorithmHistory(ctx, user)
		if err != nil {
			return 0, false, err
		}
		if len(h.users) >= maxCachedHistories || h.entries+len(results) > maxCachedHistoryResults {
			clear(h.users)
			h.entries = 0
		}
		if len(results) <= maxCachedHistoryResults {
			h.users[user] = results
			h.entries += len(results)
		}
	}
	perf, found := results[contestID]
	return perf, found, nil
}

func (src *atcoder) algorithmHistory(ctx context.Context, user string) (map[string]int, error) {
	body, err := src.get(ctx, "/users/"+url.PathEscape(user)+"/history/json?contestType=algorithm")
	var status upstreamStatus
	if errors.As(err, &status) && (status.code == http.StatusNotFound || status.code == http.StatusGone) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer body.Close()
	decoder := json.NewDecoder(io.LimitReader(body, 8<<20))
	var rows []struct {
		ID    string `json:"ContestScreenName"`
		Rated bool   `json:"IsRated"`
		Inner *int   `json:"InnerPerformance"`
	}
	if err := decoder.Decode(&rows); err != nil {
		return nil, err
	}
	if err := endJSON(decoder); err != nil {
		return nil, err
	}
	results := make(map[string]int, len(rows))
	for _, row := range rows {
		id, _, _ := strings.Cut(row.ID, ".")
		if row.Rated && row.Inner != nil && *row.Inner >= -100000 && *row.Inner <= 100000 {
			results[id] = *row.Inner
		}
	}
	return results, nil
}

func resultPath(dir, id string) string {
	return filepath.Join(dir, "results", id+".tsv")
}

func (result appliedResult) path(dir string) string {
	id := result.ID
	if result.Revision != "" {
		id += "." + result.Revision
	}
	return resultPath(dir, id)
}

func fetchResult(ctx context.Context, source *atcoder, resultsDir, id string) (io.ReadCloser, error) {
	if resultsDir != "" {
		return os.Open(filepath.Join(resultsDir, id+".json"))
	}
	input, err := source.get(ctx, "/contests/"+id+"/results/json")
	var status upstreamStatus
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		return nil, errResultsPending
	}
	return input, err
}

func scanResult(ctx context.Context, dir string, result appliedResult, users map[string]average) error {
	file, err := os.Open(result.path(dir))
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		user, perfText, ok := strings.Cut(scanner.Text(), "\t")
		if !ok {
			return fmt.Errorf("%s: invalid cached result", result.ID)
		}
		perf, err := strconv.Atoi(perfText)
		if err != nil {
			return fmt.Errorf("%s: invalid cached performance: %w", result.ID, err)
		}
		users[user] = users[user].add(perf)
	}
	return scanner.Err()
}
