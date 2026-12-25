// Package observe derives metrics and publishes consistent feed snapshots.
// SPDX-License-Identifier: GPL-3.0-only
package observe

import (
	"math"
	"sort"
	"time"

	"motus/internal/feed"
	"motus/internal/gtfs"
)

type RouteMetric struct {
	Mode      string `json:"mode"`
	Route     string `json:"route"`
	RouteID   string `json:"route_id,omitempty"`
	RouteName string `json:"route_name,omitempty"`
	Vehicles  int    `json:"vehicles"`
}

type Metrics struct {
	Reported         int           `json:"reported"`
	Fresh            int           `json:"fresh"`
	Stale            int           `json:"stale"`
	Bus              int           `json:"bus"`
	Trolleybus       int           `json:"trolleybus"`
	Other            int           `json:"other"`
	ActiveRoutes     int           `json:"active_routes"`
	SpeedSamples     int           `json:"speed_samples"`
	MeanSpeedKPH     *float64      `json:"mean_speed_kph"`
	DeviationSamples int           `json:"deviation_samples"`
	MeanAbsDeviation *float64      `json:"mean_abs_deviation_seconds"`
	Over60Seconds    int           `json:"over_60_seconds"`
	Routes           []RouteMetric `json:"routes"`
}

type Snapshot struct {
	SchemaVersion     int            `json:"schema_version"`
	Provider          string         `json:"provider"`
	Source            string         `json:"source"`
	ReceivedAt        time.Time      `json:"received_at"`
	ProviderModified  *time.Time     `json:"provider_modified"`
	LatestMeasurement *time.Time     `json:"latest_measurement"`
	StaleAfterSeconds int            `json:"stale_after_seconds"`
	State             string         `json:"state"`
	Rows              int            `json:"rows"`
	Rejected          int            `json:"rejected"`
	Duplicates        int            `json:"duplicates"`
	Vehicles          []feed.Vehicle `json:"vehicles"`
	Metrics           Metrics        `json:"metrics"`
}

func average(total float64, count int) *float64 {
	if count == 0 {
		return nil
	}
	value := total / float64(count)
	return &value
}

func Aggregate(vehicles []feed.Vehicle) Metrics {
	m := Metrics{Reported: len(vehicles), Routes: []RouteMetric{}}
	routes := map[string]RouteMetric{}
	var speeds, deviations float64
	for _, v := range vehicles {
		if !v.Fresh {
			m.Stale++
			continue
		}
		m.Fresh++
		switch v.Mode {
		case "bus":
			m.Bus++
		case "trolleybus":
			m.Trolleybus++
		default:
			m.Other++
		}
		key := v.Mode + ":" + v.Route
		r := routes[key]
		r.Mode, r.Route, r.RouteID, r.RouteName = v.Mode, v.Route, v.RouteID, v.RouteName
		r.Vehicles++
		routes[key] = r
		if v.SpeedKPH != nil {
			m.SpeedSamples++
			speeds += *v.SpeedKPH
		}
		if v.DeviationSeconds != nil {
			m.DeviationSamples++
			absolute := math.Abs(float64(*v.DeviationSeconds))
			deviations += absolute
			if absolute > 60 {
				m.Over60Seconds++
			}
		}
	}
	m.ActiveRoutes = len(routes)
	for _, route := range routes {
		m.Routes = append(m.Routes, route)
	}
	sort.Slice(m.Routes, func(i, j int) bool {
		a, b := m.Routes[i], m.Routes[j]
		if a.Vehicles != b.Vehicles {
			return a.Vehicles > b.Vehicles
		}
		if a.Mode != b.Mode {
			return a.Mode < b.Mode
		}
		return a.Route < b.Route
	})
	m.MeanSpeedKPH = average(speeds, m.SpeedSamples)
	m.MeanAbsDeviation = average(deviations, m.DeviationSamples)
	return m
}

func Build(parsed feed.Result, source string, received time.Time, modified *time.Time, staleAfter time.Duration, network *gtfs.Network) Snapshot {
	vehicles := make([]feed.Vehicle, 0, len(parsed.Vehicles))
	var latest *time.Time
	for _, vehicle := range parsed.Vehicles {
		if route, ok := network.Match(vehicle); ok {
			vehicle.RouteID = route.ID
			vehicle.RouteName = route.Long
		}
		if vehicle.MeasuredAt != nil && (latest == nil || vehicle.MeasuredAt.After(*latest)) {
			latest = vehicle.MeasuredAt
		}
		vehicles = append(vehicles, vehicle)
	}
	metrics := Aggregate(vehicles)
	state := "fresh"
	switch {
	case metrics.Reported == 0:
		state = "empty"
	case metrics.Fresh == 0:
		state = "stale"
	case metrics.Stale > 0 || parsed.Rejected > 0:
		state = "partial"
	}
	return Snapshot{
		SchemaVersion: 1, Provider: feed.Provider, Source: source,
		ReceivedAt: received, ProviderModified: modified, LatestMeasurement: latest,
		StaleAfterSeconds: int(staleAfter.Seconds()), State: state,
		Rows: parsed.Rows, Rejected: parsed.Rejected, Duplicates: parsed.Duplicates,
		Vehicles: vehicles, Metrics: metrics,
	}
}

// At recalculates freshness when a poll stalls or the API is queried later.
// Published snapshots are never modified in place.
func (s Snapshot) At(now time.Time) Snapshot {
	out := s
	out.Vehicles = make([]feed.Vehicle, len(s.Vehicles))
	copy(out.Vehicles, s.Vehicles)
	for i := range out.Vehicles {
		out.Vehicles[i].Fresh = feed.Fresh(out.Vehicles[i].MeasuredAt, now, time.Duration(s.StaleAfterSeconds)*time.Second)
	}
	out.Metrics = Aggregate(out.Vehicles)
	if out.Metrics.Reported > 0 {
		switch {
		case out.Metrics.Fresh == 0:
			out.State = "stale"
		case out.Metrics.Stale > 0 || out.Rejected > 0:
			out.State = "partial"
		default:
			out.State = "fresh"
		}
	}
	return out
}
