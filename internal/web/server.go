// Package web exposes read-only JSON and CSV endpoints and embedded web assets.
// SPDX-License-Identifier: GPL-3.0-only
package web

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"motus/internal/collector"
	"motus/internal/feed"
	"motus/internal/store"
)

type Server struct {
	Collector *collector.Collector
	Store     *store.Store
	Assets    fs.FS
	Log       *slog.Logger
}

func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/network", s.network)
	mux.HandleFunc("GET /api/history", s.history)
	mux.HandleFunc("GET /api/vehicles.csv", s.export)
	mux.HandleFunc("GET /", s.asset)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "geolocation=(), camera=(), microphone=()")
		// All assets are served locally. Leaflet uses inline styles for map geometry.
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		mux.ServeHTTP(w, r)
	})
}

func (s Server) json(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		s.Log.Debug("JSON response interrupted", "error", err)
	}
}

func (s Server) state(w http.ResponseWriter, r *http.Request) {
	s.json(w, http.StatusOK, s.Collector.Get(time.Now().UTC()))
}

func (s Server) network(w http.ResponseWriter, r *http.Request) {
	network, info := s.Collector.Network()
	if network == nil {
		s.json(w, http.StatusServiceUnavailable, map[string]any{"error": "GTFS network unavailable", "gtfs": info})
		return
	}
	s.json(w, http.StatusOK, map[string]any{"gtfs": info, "network": network})
}

func (s Server) history(w http.ResponseWriter, r *http.Request) {
	hours := 6
	if raw := r.URL.Query().Get("hours"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 168 {
			s.json(w, http.StatusBadRequest, map[string]string{"error": "hours must be an integer from 1 to 168"})
			return
		}
		hours = value
	}
	now := time.Now().UTC()
	history, err := s.Store.History(r.Context(), now.Add(-time.Duration(hours)*time.Hour), now)
	if err != nil {
		s.Log.Error("history query failed", "error", err)
		s.json(w, http.StatusServiceUnavailable, map[string]string{"error": "History unavailable"})
		return
	}
	s.json(w, http.StatusOK, history)
}

// formulaSafe protects spreadsheet consumers of untrusted text fields.
// Numerical columns are rendered separately and retain signed numeric values.
func formulaSafe(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	if strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") || strings.HasPrefix(value, "\n") {
		return "'" + value
	}
	return value
}

func number[T int | float64](ptr *T) string {
	if ptr == nil {
		return ""
	}
	return fmt.Sprint(*ptr)
}

func vehicleCSV(v feed.Vehicle) []string {
	measured := ""
	if v.MeasuredAt != nil {
		measured = v.MeasuredAt.Format(time.RFC3339)
	}
	return []string{
		formulaSafe(v.FleetNumber), formulaSafe(v.Mode), formulaSafe(v.Route),
		formulaSafe(v.RouteID), formulaSafe(v.Destination), formulaSafe(v.TripID),
		strconv.FormatFloat(v.Latitude, 'f', 6, 64),
		strconv.FormatFloat(v.Longitude, 'f', 6, 64),
		number(v.SpeedKPH), number(v.Bearing), number(v.DeviationSeconds),
		measured, strconv.FormatBool(v.Fresh),
	}
}

func (s Server) export(w http.ResponseWriter, r *http.Request) {
	state := s.Collector.Get(time.Now().UTC())
	if state.Snapshot == nil {
		s.json(w, http.StatusServiceUnavailable, map[string]string{"error": "No vehicle snapshot available"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="motus-vehicles.csv"`)
	writer := csv.NewWriter(w)
	_ = writer.Write([]string{"fleet_number", "mode", "route", "route_id", "destination", "gtfs_trip_id",
		"latitude", "longitude", "speed_kph", "bearing", "reported_deviation_seconds", "measured_at_utc", "fresh"})
	for _, vehicle := range state.Snapshot.Vehicles {
		if err := writer.Write(vehicleCSV(vehicle)); err != nil {
			break
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		s.Log.Debug("CSV export interrupted", "error", err)
	}
}

// Serve only actual embedded files to avoid directory listings and path fallbacks.
func (s Server) asset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || name == "index.html" {
		name = "index.html"
	} else if !strings.HasPrefix(name, "assets/") {
		http.NotFound(w, r)
		return
	}
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(s.Assets, name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	if name == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	if strings.HasSuffix(name, ".js") {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	}
	http.ServeFileFS(w, r, s.Assets, name)
}
