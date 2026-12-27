package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	const usage = "usage: ac-predictor <sync|serve|export-pages> [options]; use a command with -h for options"
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	options := syncOptions{}
	flags.StringVar(&options.dir, "data", "data", "directory containing state and result cache")
	flags.DurationVar(&options.delay, "result-delay", 20*time.Minute, "wait after contest end before looking for results")
	flags.BoolVar(&options.resultsOnly, "results-only", false, "use only contest results, even when public performance is capped")
	spacing := flags.Duration("request-interval", 2*time.Second, "minimum interval between requests to AtCoder")
	base := flags.String("atcoder-url", "https://atcoder.jp", "base URL for the contest catalog and results")
	listen, cert, key := "", "", ""
	var period time.Duration
	var pagesOut, baseURL string
	switch command {
	case "sync":
		flags.BoolVar(&options.full, "full", false, "scan the entire AtCoder contest archive")
		flags.StringVar(&options.refreshFrom, "refresh-from", "", "refetch rated Algorithm results from a JST date (YYYY-MM-DD) or contest ID, inclusive")
		flags.StringVar(&options.refreshThrough, "refresh-through", "", "last JST date (YYYY-MM-DD) or contest ID to refetch, inclusive")
		flags.StringVar(&options.catalog, "catalog", "", "import an existing contest-details.json instead of fetching the catalog")
		flags.StringVar(&options.resultsDir, "results-dir", "", "read <contest>.json files locally instead of fetching results")
	case "serve":
		flags.StringVar(&listen, "listen", "127.0.0.1:8080", "HTTP or HTTPS listen address")
		flags.StringVar(&baseURL, "base-url", "", "public base URL for the userscript, including any proxy path prefix")
		flags.StringVar(&cert, "cert", "", "HTTPS certificate PEM file")
		flags.StringVar(&key, "key", "", "HTTPS private key PEM file")
		flags.DurationVar(&period, "sync-interval", 15*time.Minute, "automatic sync interval, or 0 to only serve imported data")
	case "export-pages":
		flags.StringVar(&pagesOut, "out", "_site", "directory for the GitHub Pages dataset")
		flags.StringVar(&baseURL, "base-url", "http://127.0.0.1:8080", "public base URL for the exported userscript")
	default:
		return errors.New(usage)
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() > 0 || options.delay < 0 || *spacing < 0 || period < 0 {
		return errors.New("unexpected argument or negative interval")
	}
	if options.refreshThrough != "" && options.refreshFrom == "" {
		return errors.New("-refresh-through requires -refresh-from")
	}
	if (cert == "") != (key == "") {
		return errors.New("for HTTPS, specify both -cert and -key")
	}
	if baseURL != "" || command == "export-pages" {
		var err error
		baseURL, err = normalizeBaseURL(baseURL)
		if err != nil {
			return err
		}
	}
	source := &atcoder{
		client: &http.Client{Timeout: 45 * time.Second},
		base:   strings.TrimRight(*base, "/"), interval: *spacing,
	}
	if command == "sync" || period > 0 {
		unlock, err := lockData(options.dir)
		if err != nil {
			return err
		}
		defer unlock()
	}
	if command == "sync" {
		_, err := syncData(ctx, source, options)
		return err
	}
	if command == "export-pages" {
		return exportPages(ctx, options.dir, pagesOut, baseURL)
	}
	initial, err := loadState(options.dir)
	if err != nil {
		return err
	}
	if len(initial.Contests) == 0 {
		return errors.New("no contest data: run sync with the same data directory first")
	}
	datasetDir, err := os.MkdirTemp("", "ac-predictor-dataset-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(datasetDir)
	service := &server{dir: options.dir, datasetDir: datasetDir, baseURL: baseURL, historical: make(chan struct{}, 1)}
	if err := service.publish(ctx, initial); err != nil {
		return err
	}
	web := &http.Server{
		Addr: listen, Handler: service.handlers(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 120 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	return serve(ctx, web, cert, key, service, source, options, period)
}

func serve(ctx context.Context, web *http.Server, cert, key string, service *server, source *atcoder, options syncOptions, period time.Duration) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	updated := make(chan struct{})
	go func() {
		defer close(updated)
		if period == 0 {
			return
		}
		var pending *state
		for ctx.Err() == nil {
			select {
			case service.historical <- struct{}{}:
			case <-ctx.Done():
				return
			}
			st, err := syncData(ctx, source, options)
			if err != nil && ctx.Err() == nil {
				log.Printf("sync: %v", err)
			}
			if st != nil {
				pending = st
			}
			if pending != nil {
				if err := service.publish(ctx, pending); err != nil {
					log.Print(err)
				} else {
					pending = nil
				}
			} else if err == nil {
				service.markDatasetChecked()
			}
			<-service.historical
			timer := time.NewTimer(period)
			select {
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
	}()
	stopped := make(chan error, 1)
	go func() {
		log.Printf("listening on %s", web.Addr)
		if cert != "" {
			stopped <- web.ListenAndServeTLS(cert, key)
			return
		}
		stopped <- web.ListenAndServe()
	}()
	var err error
	select {
	case err = <-stopped:
	case <-ctx.Done():
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		err = web.Shutdown(shutdown)
		done()
	}
	cancel()
	<-updated
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
