package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type contest struct {
	ID        string `json:"contestScreenName"`
	Name      string `json:"contestName"`
	Type      string `json:"contestType"`
	Start     int64  `json:"startTime"`
	Duration  int64  `json:"duration"`
	RateRange []int  `json:"ratedrange"`
}

func (c contest) end() int64  { return c.Start + c.Duration }
func (c contest) rated() bool { return c.RateRange[0] <= c.RateRange[1] }

func (c contest) validate() error {
	if !contestID.MatchString(c.ID) || c.Name == "" ||
		(c.Type != "algorithm" && c.Type != "heuristic") ||
		c.Start <= 0 || c.Start > 253402300799 || c.Duration <= 0 || c.Duration > 315360000 ||
		len(c.RateRange) != 2 {
		return fmt.Errorf("invalid contest details for %q", c.ID)
	}
	return nil
}

var (
	contestID    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)
	catalogTable = regexp.MustCompile(`(?is)<table\b[^>]*>(.*?)</table>`)
	catalogRow   = regexp.MustCompile(`(?is)<tr\b[^>]*>(.*?)</tr>`)
	catalogCell  = regexp.MustCompile(`(?is)<td\b[^>]*>(.*?)</td>`)
	contestLink  = regexp.MustCompile(`(?is)<a\b[^>]*\bhref\s*=\s*["'](?:https://atcoder\.jp)?/contests/([a-zA-Z0-9_-]+)(?:\?[^"']*)?["'][^>]*>(.*?)</a>`)
	startLink    = regexp.MustCompile(`[?&]iso=(\d{8}T\d{4})`)
	htmlTag      = regexp.MustCompile(`<[^>]*>`)
	pageLink     = regexp.MustCompile(`(?i)\bhref\s*=\s*["'][^"']*/contests/archive\?[^"']*?\bpage=(\d+)`)
	japan        = time.FixedZone("JST", 9*60*60)
)

func cellText(s string) string {
	return strings.TrimSpace(html.UnescapeString(htmlTag.ReplaceAllString(s, "")))
}

func parseRange(s string) ([]int, error) {
	s = strings.ReplaceAll(s, " ", "")
	switch s {
	case "All":
		return []int{-10000, 10000}, nil
	case "-":
		return []int{1, 0}, nil
	}
	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid rated range %q", s)
	}
	bounds := []int{-10000, 10000}
	for i, part := range parts {
		if part == "" {
			continue
		}
		number, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("invalid rated range %q", s)
		}
		bounds[i] = number
	}
	return bounds, nil
}

func parseContestCellRow(cells [][]string, link []string) (contest, error) {
	c := contest{ID: link[1], Name: cellText(link[2])}
	switch typeText := cellText(cells[1][1]); {
	case strings.Contains(typeText, "Ⓐ"):
		c.Type = "algorithm"
	case strings.Contains(typeText, "Ⓗ"):
		c.Type = "heuristic"
	default:
		return c, fmt.Errorf("%s: missing contest type", c.ID)
	}
	date := startLink.FindStringSubmatch(html.UnescapeString(cells[0][1]))
	if len(date) == 0 {
		return c, fmt.Errorf("%s: missing contest start time", c.ID)
	}
	start, err := time.ParseInLocation("20060102T1504", date[1], japan)
	if err != nil {
		return c, fmt.Errorf("%s: %w", c.ID, err)
	}
	c.Start = start.Unix()

	duration := cellText(cells[2][1])
	hoursText, minutesText, ok := strings.Cut(duration, ":")
	hours, hoursErr := strconv.ParseInt(hoursText, 10, 32)
	minutes, minutesErr := strconv.ParseInt(minutesText, 10, 32)
	if !ok || hoursErr != nil || minutesErr != nil || hours < 0 || minutes < 0 || minutes >= 60 {
		return c, fmt.Errorf("%s: invalid contest duration %q", c.ID, duration)
	}
	c.Duration = hours*3600 + minutes*60
	c.RateRange, err = parseRange(cellText(cells[3][1]))
	if err != nil {
		return c, fmt.Errorf("%s: %w", c.ID, err)
	}
	return c, c.validate()
}

func parseCatalogPage(body string) ([]contest, error) {
	var contests []contest
	for _, table := range catalogTable.FindAllStringSubmatch(body, -1) {
		for _, row := range catalogRow.FindAllStringSubmatch(table[1], -1) {
			cells := catalogCell.FindAllStringSubmatch(row[1], -1)
			if len(cells) != 4 {
				continue
			}
			link := contestLink.FindStringSubmatch(cells[1][1])
			if link == nil {
				continue
			}
			c, err := parseContestCellRow(cells, link)
			if err != nil {
				return nil, err
			}
			contests = append(contests, c)
		}
	}
	return contests, nil
}

func (src *atcoder) catalogPage(ctx context.Context, path string) ([]contest, int, error) {
	body, err := src.get(ctx, path)
	if err != nil {
		return nil, 0, err
	}
	defer body.Close()
	content, err := io.ReadAll(io.LimitReader(body, 4<<20+1))
	if err != nil {
		return nil, 0, err
	}
	if len(content) > 4<<20 {
		return nil, 0, fmt.Errorf("%s exceeds the catalog size limit", path)
	}
	page := string(content)
	contests, err := parseCatalogPage(page)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", path, err)
	}
	last := 1
	for _, link := range pageLink.FindAllStringSubmatch(page, -1) {
		n, err := strconv.Atoi(link[1])
		if err == nil && n <= 1000 {
			last = max(last, n)
		}
	}
	return contests, last, nil
}

func (src *atcoder) updateCatalog(ctx context.Context, old map[string]contest, full bool) ([]contest, error) {
	upcoming, _, err := src.catalogPage(ctx, "/contests?lang=en")
	if err != nil {
		return nil, err
	}
	var archived []contest
	for page, last := 1, 1; page <= last; page++ {
		rows, nextLast, err := src.catalogPage(ctx, fmt.Sprintf("/contests/archive?lang=en&page=%d", page))
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			// New contests can shift pagination while a full scan is running.
			if page > 1 && page > nextLast {
				break
			}
			return nil, fmt.Errorf("AtCoder archive page %d contains no contest rows", page)
		}
		archived = append(archived, rows...)
		last = max(last, nextLast)
		known := true
		for _, c := range rows {
			if _, ok := old[c.ID]; !ok {
				known = false
				break
			}
		}
		if !full && page >= 2 && known {
			break
		}
	}
	return append(archived, upcoming...), nil
}

func readCatalog(path string) ([]contest, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	var contests []contest
	if err := decoder.Decode(&contests); err != nil {
		return nil, err
	}
	if len(contests) == 0 {
		return nil, fmt.Errorf("%s contains no contests", path)
	}
	for _, c := range contests {
		if err := c.validate(); err != nil {
			return nil, err
		}
	}
	return contests, endJSON(decoder)
}
