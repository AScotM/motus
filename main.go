// Motus — Vilnius public transport observatory.
// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata"

	"motus/internal/collector"
	"motus/internal/feed"
	"motus/internal/gtfs"
	"motus/internal/store"
	"motus/internal/web"
)

const version = "1.0.0"

//go:embed web/index.html web/assets
var embedded embed.FS

func validSource(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func run() error {
	var cfg collector.Config
	var stateDir, address string
	var accept, showVersion bool
	flag.StringVar(&address, "listen", "127.0.0.1:8090", "HTTP listener (loopback only)")
	flag.StringVar(&stateDir, "state-dir", ".motus", "local private SQLite and GTFS cache directory")
	flag.StringVar(&cfg.GPSURL, "gps-url", feed.DefaultURL, "HTTPS JUDU vehicle CSV URL")
	flag.StringVar(&cfg.GTFSURL, "gtfs-url", gtfs.DefaultURL, "HTTPS static GTFS ZIP URL")
	flag.DurationVar(&cfg.Interval, "interval", 30*time.Second, "GPS refresh interval (minimum 30s)")
	flag.DurationVar(&cfg.GTFSInterval, "gtfs-interval", 30*time.Minute, "GTFS refresh interval (minimum 15m)")
	flag.DurationVar(&cfg.StaleAfter, "stale-after", 120*time.Second, "maximum age of a current observation")
	flag.DurationVar(&cfg.Retention, "retention", 7*24*time.Hour, "local aggregate history retention (1h–168h)")
	flag.BoolVar(&accept, "accept-terms", false, "confirm you have read and will follow JUDU data terms")
	flag.BoolVar(&showVersion, "version", false, "print version and exit")
	flag.Parse()
	if showVersion {
		fmt.Println("Motus", version)
		return nil
	}
	if !accept {
		return errors.New("read https://judu.lt/atviri-duomenys/ and its data terms, then start with -accept-terms")
	}
	host, port, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || !ip.IsLoopback() || port == "" {
		return errors.New("listen address must be a loopback IP and port; use Apache for public access")
	}
	if !validSource(cfg.GPSURL) || !validSource(cfg.GTFSURL) {
		return errors.New("feed URLs must use HTTPS and cannot include credentials or fragments")
	}
	if cfg.Interval < 30*time.Second || cfg.Interval > 5*time.Minute ||
		cfg.GTFSInterval < 15*time.Minute || cfg.GTFSInterval > 24*time.Hour ||
		cfg.StaleAfter < 30*time.Second || cfg.StaleAfter > 15*time.Minute ||
		cfg.Retention < time.Hour || cfg.Retention > 168*time.Hour {
		return errors.New("refresh, freshness or retention interval outside allowed bounds")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return err
	}
	cfg.CachePath = filepath.Join(stateDir, "gtfs.zip")
	db, err := store.Open(filepath.Join(stateDir, "history.sqlite"))
	if err != nil {
		return err
	}
	defer db.Close()
	loc, err := time.LoadLocation("Europe/Vilnius")
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	client := &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(req *http.Request, prior []*http.Request) error {
		if len(prior) >= 5 || !validSource(req.URL.String()) {
			return errors.New("unsafe or excessive upstream redirect")
		}
		return nil
	}}
	c := collector.New(cfg, client, db, loc, log)
	c.LoadCache()
	assets, err := fs.Sub(embedded, "web")
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr: address, Handler: (web.Server{Collector: c, Store: db, Assets: assets, Log: log}).Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.Serve(listener) }()
	log.Info("Motus ready", "version", version, "url", "http://"+listener.Addr().String(), "state_dir", stateDir)
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-serverErr:
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
	}
	cancel()
	shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err := server.Shutdown(shutdown); err != nil {
		_ = server.Close()
		if serveErr == nil {
			serveErr = err
		}
	}
	<-done
	return serveErr
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "motus:", err)
		os.Exit(1)
	}
}
