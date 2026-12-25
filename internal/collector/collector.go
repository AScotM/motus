// Package collector coordinates independent, bounded GPS and GTFS refresh loops.
// SPDX-License-Identifier: GPL-3.0-only
package collector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"motus/internal/feed"
	"motus/internal/gtfs"
	"motus/internal/observe"
)

const gpsLimit = 4 << 20
const gtfsLimit = 32 << 20

type Config struct {
	GPSURL       string
	GTFSURL      string
	Interval     time.Duration
	GTFSInterval time.Duration
	StaleAfter   time.Duration
	Retention    time.Duration
	CachePath    string
}

type Recorder interface {
	Record(context.Context, observe.Snapshot, time.Duration) (bool, error)
}

type Health struct {
	State       string     `json:"state"`
	LastAttempt *time.Time `json:"last_attempt"`
	LastSuccess *time.Time `json:"last_success"`
	Error       string     `json:"error,omitempty"`
}

type NetworkInfo struct {
	Health
	Revision string `json:"revision,omitempty"`
	Routes   int    `json:"routes"`
	Stops    int    `json:"stops"`
	Shapes   int    `json:"shapes"`
	Trips    int    `json:"trips"`
}

type State struct {
	SchemaVersion int               `json:"schema_version"`
	ServerTime    time.Time         `json:"server_time"`
	Provider      string            `json:"provider"`
	SourcePage    string            `json:"source_page"`
	Interval      int               `json:"interval_seconds"`
	GPS           Health            `json:"gps"`
	GTFS          NetworkInfo       `json:"gtfs"`
	History       Health            `json:"history"`
	Snapshot      *observe.Snapshot `json:"snapshot"`
}

type Collector struct {
	cfg      Config
	client   *http.Client
	recorder Recorder
	loc      *time.Location
	log      *slog.Logger

	mu          sync.RWMutex
	gps         Health
	network     *gtfs.Network
	networkInfo NetworkInfo
	history     Health
	snapshot    *observe.Snapshot
	// Accessed only by the independent static poll loop.
	staticETag     string
	staticModified *time.Time
}

func New(cfg Config, client *http.Client, recorder Recorder, loc *time.Location, log *slog.Logger) *Collector {
	return &Collector{
		cfg: cfg, client: client, recorder: recorder, loc: loc, log: log,
		gps: Health{State: "waiting"}, networkInfo: NetworkInfo{Health: Health{State: "waiting"}},
		history: Health{State: "waiting"},
	}
}

func networkDetails(net *gtfs.Network, revision string, h Health) NetworkInfo {
	return NetworkInfo{
		Health: h, Revision: revision, Routes: len(net.Routes), Stops: len(net.Stops),
		Shapes: len(net.Shapes), Trips: net.TripCount,
	}
}

func revision(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// LoadCache makes the last valid archive usable immediately after restart.
// A failed or oversized cache never prevents the live endpoints from being used.
func (c *Collector) LoadCache() {
	if c.cfg.CachePath == "" {
		return
	}
	info, err := os.Stat(c.cfg.CachePath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			c.log.Warn("GTFS cache stat", "error", err)
		}
		return
	}
	if !info.Mode().IsRegular() || info.Size() > gtfsLimit {
		c.log.Warn("GTFS cache rejected", "reason", "not a bounded regular file")
		return
	}
	data, err := os.ReadFile(c.cfg.CachePath)
	if err != nil {
		c.log.Warn("GTFS cache read", "error", err)
		return
	}
	if len(data) > gtfsLimit {
		return
	}
	net, err := gtfs.Parse(data)
	if err != nil {
		c.log.Warn("GTFS cache rejected", "error", err)
		return
	}
	modified := info.ModTime().UTC()
	c.mu.Lock()
	c.network = net
	c.networkInfo = networkDetails(net, revision(data), Health{State: "cached", LastSuccess: &modified})
	c.mu.Unlock()
}

func writeCache(path string, data []byte) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gtfs-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (c *Collector) PollGTFS(ctx context.Context) error {
	now := time.Now().UTC()
	c.mu.Lock()
	c.networkInfo.LastAttempt = &now
	c.mu.Unlock()
	download, err := feed.Fetch(ctx, c.client, c.cfg.GTFSURL, gtfsLimit, c.staticETag, c.staticModified)
	if err != nil {
		c.staticFailure(err)
		return err
	}
	if download.Unchanged {
		c.mu.Lock()
		if c.network == nil {
			c.mu.Unlock()
			err := errors.New("GTFS returned 304 without a cached network")
			c.staticFailure(err)
			return err
		}
		c.networkInfo.Health = Health{State: "fresh", LastAttempt: &now, LastSuccess: &download.Received}
		c.mu.Unlock()
		return nil
	}
	net, err := gtfs.Parse(download.Data)
	if err != nil {
		c.staticFailure(err)
		return err
	}
	c.staticETag, c.staticModified = download.ETag, download.Modified
	c.mu.Lock()
	c.network = net
	c.networkInfo = networkDetails(net, revision(download.Data), Health{State: "fresh", LastAttempt: &now, LastSuccess: &download.Received})
	c.mu.Unlock()
	if err := writeCache(c.cfg.CachePath, download.Data); err != nil {
		c.log.Warn("GTFS cache write failed; live network retained", "error", err)
	}
	return nil
}

func (c *Collector) staticFailure(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.networkInfo.State = "unavailable"
	if c.network != nil {
		c.networkInfo.State = "cached"
	}
	c.networkInfo.Error = err.Error()
}

func (c *Collector) PollGPS(ctx context.Context) error {
	now := time.Now().UTC()
	c.mu.Lock()
	c.gps.LastAttempt = &now
	c.mu.Unlock()
	download, err := feed.Fetch(ctx, c.client, c.cfg.GPSURL, gpsLimit, "", nil)
	if err != nil {
		c.gpsFailure(err)
		return err
	}
	if download.Unchanged {
		err := errors.New("unexpected 304 for unconditional GPS request")
		c.gpsFailure(err)
		return err
	}
	parsed, err := feed.Parse(bytes.NewReader(download.Data), download.Received, download.Modified, c.loc, c.cfg.StaleAfter)
	if err != nil {
		c.gpsFailure(err)
		return err
	}
	c.mu.RLock()
	network := c.network
	c.mu.RUnlock()
	snapshot := observe.Build(parsed, c.cfg.GPSURL, download.Received, download.Modified, c.cfg.StaleAfter, network)
	c.mu.Lock()
	c.snapshot = &snapshot
	c.gps = Health{State: "reachable", LastAttempt: &now, LastSuccess: &download.Received}
	c.mu.Unlock()
	if c.recorder != nil {
		attempt := time.Now().UTC()
		_, err := c.recorder.Record(ctx, snapshot, c.cfg.Retention)
		c.mu.Lock()
		c.history.LastAttempt = &attempt
		if err != nil {
			c.history.State = "unavailable"
			c.history.Error = err.Error()
		} else {
			c.history.State = "ready"
			c.history.LastSuccess = &attempt
			c.history.Error = ""
		}
		c.mu.Unlock()
		if err != nil {
			c.log.Warn("history write failed", "error", err)
		}
	}
	return nil
}

func (c *Collector) gpsFailure(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gps.State = "unavailable"
	c.gps.Error = err.Error()
}

// Get re-evaluates observation age even if upstream access is interrupted.
func (c *Collector) Get(now time.Time) State {
	c.mu.RLock()
	state := State{
		SchemaVersion: 1, ServerTime: now.UTC(), Provider: feed.Provider, SourcePage: feed.SourcePage,
		Interval: int(c.cfg.Interval.Seconds()), GPS: c.gps, GTFS: c.networkInfo, History: c.history,
	}
	snapshot, network := c.snapshot, c.network
	c.mu.RUnlock()
	if snapshot != nil {
		current := snapshot.At(now)
		// Static metadata may have arrived after the first GPS poll.
		for i, v := range current.Vehicles {
			if route, ok := network.Match(v); ok {
				current.Vehicles[i].RouteID, current.Vehicles[i].RouteName = route.ID, route.Long
			} else {
				current.Vehicles[i].RouteID, current.Vehicles[i].RouteName = "", ""
			}
		}
		current.Metrics = observe.Aggregate(current.Vehicles)
		state.Snapshot = &current
	}
	return state
}

func (c *Collector) Network() (*gtfs.Network, NetworkInfo) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.network, c.networkInfo
}

func (c *Collector) Run(ctx context.Context) {
	var wg sync.WaitGroup
	run := func(name string, interval time.Duration, action func(context.Context) error) {
		defer wg.Done()
		// Sequential requests, no overlapping fetches and no tight retry loops.
		for {
			if ctx.Err() != nil {
				return
			}
			if err := action(ctx); err != nil && ctx.Err() == nil {
				c.log.Warn(name+" refresh failed", "error", err)
			}
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
	wg.Add(2)
	go run("GPS", c.cfg.Interval, c.PollGPS)
	go run("GTFS", c.cfg.GTFSInterval, c.PollGTFS)
	wg.Wait()
}
