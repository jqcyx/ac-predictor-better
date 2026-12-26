package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const pagesBlockSize = 64
const pagesCheckpointSize = 128

type pagesBlock struct {
	Start int    `json:"start"`
	Count int    `json:"count"`
	Path  string `json:"path"`
}
type pagesCheckpoint struct {
	Count int    `json:"count"`
	Path  string `json:"path"`
}
type pagesTrack struct {
	Ends        []int64           `json:"ends"`
	Revisions   []string          `json:"revisions,omitempty"`
	Blocks      []pagesBlock      `json:"blocks"`
	Checkpoints []pagesCheckpoint `json:"checkpoints"`
}
type pagesEvent struct {
	End  int64          `json:"end"`
	Rows map[string]int `json:"rows"`
}
type pagesManifest struct {
	Version     int                   `json:"version"`
	GeneratedAt string                `json:"generatedAt"`
	Pending     int                   `json:"pending"`
	Contests    []contest             `json:"contests"`
	Tracks      map[string]pagesTrack `json:"tracks"`
}

func pagesBlob(out string, value any) (string, error) {
	var buffer bytes.Buffer
	compressed := gzip.NewWriter(&buffer)
	if err := json.NewEncoder(compressed).Encode(value); err != nil {
		return "", err
	}
	if err := compressed.Close(); err != nil {
		return "", err
	}
	if buffer.Len() >= 95<<20 {
		return "", errors.New("Pages data file exceeds 95 MiB; reduce checkpoint or block size")
	}
	digest := sha256.Sum256(buffer.Bytes())
	name := "data/" + hex.EncodeToString(digest[:]) + ".gz"
	path := filepath.Join(out, filepath.FromSlash(name))
	if _, err := os.Stat(path); err == nil {
		return name, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return name, writeAtomic(path, func(w io.Writer) error {
		_, err := buffer.WriteTo(w)
		return err
	})
}

func exportPagesTrack(ctx context.Context, dir, out string, applied []appliedResult) (pagesTrack, error) {
	result := pagesTrack{Ends: []int64{}, Blocks: []pagesBlock{}, Checkpoints: []pagesCheckpoint{}}
	users := make(map[string]average)
	block := make([]pagesEvent, 0, pagesBlockSize)
	var prefix [sha256.Size]byte
	for i, event := range applied {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		file, err := os.Open(resultPath(dir, event.ID))
		if err != nil {
			return result, err
		}
		rows := make(map[string]int)
		revision := sha256.New()
		revision.Write(prefix[:])
		fmt.Fprintf(revision, "%s\t%d\n", event.ID, event.End)
		scanner := bufio.NewScanner(io.TeeReader(file, revision))
		for scanner.Scan() {
			user, text, ok := strings.Cut(scanner.Text(), "\t")
			perf, parseErr := strconv.Atoi(text)
			if !ok || !username.MatchString(user) || parseErr != nil || perf < -100000 || perf > 100000 {
				file.Close()
				return result, fmt.Errorf("%s: invalid cached result", event.ID)
			}
			if _, duplicate := rows[user]; duplicate {
				file.Close()
				return result, fmt.Errorf("%s: duplicate user", event.ID)
			}
			rows[user] = perf
			users[user] = users[user].add(perf)
		}
		err = errors.Join(scanner.Err(), file.Close())
		if err != nil {
			return result, err
		}
		result.Ends = append(result.Ends, event.End)
		// The prefix identity stays stable when a later result changes gzip boundaries.
		revision.Sum(prefix[:0])
		result.Revisions = append(result.Revisions, hex.EncodeToString(prefix[:16]))
		block = append(block, pagesEvent{End: event.End, Rows: rows})
		count := i + 1
		if len(block) == pagesBlockSize || count == len(applied) {
			name, err := pagesBlob(out, block)
			if err != nil {
				return result, err
			}
			result.Blocks = append(result.Blocks, pagesBlock{Start: count - len(block), Count: len(block), Path: name})
			block = make([]pagesEvent, 0, pagesBlockSize)
		}
		if count%pagesCheckpointSize == 0 || count == len(applied) {
			name, err := pagesBlob(out, users)
			if err != nil {
				return result, err
			}
			result.Checkpoints = append(result.Checkpoints, pagesCheckpoint{Count: count, Path: name})
		}
	}
	return result, nil
}

func buildDataset(ctx context.Context, dir, out string, st *state, reuse map[string]pagesTrack) (*pagesManifest, error) {
	if err := os.MkdirAll(filepath.Join(out, "data"), 0755); err != nil {
		return nil, err
	}
	manifest := &pagesManifest{Version: 1, Pending: st.Pending, Tracks: make(map[string]pagesTrack)}
	for _, c := range st.Contests {
		manifest.Contests = append(manifest.Contests, c)
	}
	sort.Slice(manifest.Contests, func(i, j int) bool {
		a, b := manifest.Contests[i], manifest.Contests[j]
		return a.Start < b.Start || a.Start == b.Start && a.ID < b.ID
	})
	for _, kind := range []string{"algorithm", "heuristic"} {
		track, ok := reuse[kind]
		if !ok {
			var err error
			track, err = exportPagesTrack(ctx, dir, out, st.track(kind).Applied)
			if err != nil {
				return nil, fmt.Errorf("export %s: %w", kind, err)
			}
		}
		manifest.Tracks[kind] = track
	}
	manifest.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	return manifest, nil
}

func exportPages(ctx context.Context, dir, out, baseURL string) error {
	st, err := loadState(dir)
	if err != nil {
		return err
	}
	if len(st.Contests) == 0 {
		return errors.New("no contest data: run sync before exporting Pages")
	}
	if entries, err := os.ReadDir(out); err == nil && len(entries) > 0 {
		return errors.New("Pages output directory must be empty; use a new directory to avoid publishing stale files")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	manifest, err := buildDataset(ctx, dir, out, st, nil)
	if err != nil {
		return err
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "manifest"), body, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, ".nojekyll"), nil, 0644); err != nil {
		return err
	}
	for _, name := range []string{userscriptName, previousPagesScriptName} {
		// Keep the previous installer URL working for automatic Pages updates.
		if err := os.WriteFile(filepath.Join(out, name), renderUserscript(baseURL, name), 0644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(out, "index.html"), []byte(datasetIndex), 0644)
}

const datasetIndex = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>ac-predictor-better</title><style>body{max-width:760px;margin:60px auto;padding:0 24px;font:17px/1.7 system-ui;color:#223}a{color:#1666c5}</style><h1>ac-predictor-better</h1><p><a href="./ac-predictor-better.user.js">安装油猴脚本</a>（安装后请禁用其他版本）</p><p id="status">正在读取数据状态…</p><script>fetch('./manifest?t='+Date.now()).then(r=>{if(!r.ok)throw Error(r.status);return r.json()}).then(m=>{document.getElementById('status').textContent='数据时间：'+new Date(m.generatedAt).toLocaleString()+'；比赛数：'+m.contests.length+'；待同步赛果：'+m.pending}).catch(e=>{document.getElementById('status').textContent='数据尚未就绪：'+e.message})</script></html>`
