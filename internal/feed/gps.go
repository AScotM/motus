// Package feed decodes JUDU's publicly documented GPS CSV feed.
// SPDX-License-Identifier: GPL-3.0-only
package feed

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const DefaultURL = "https://stops.lt/vilnius/gps_full.txt"
const Provider = "SĮ Susisiekimo paslaugos (JUDU)"
const SourcePage = "https://judu.lt/atviri-duomenys/"
const maxRows = 20000

type Vehicle struct {
	ID                string     `json:"id"`
	FleetNumber       string     `json:"fleet_number"`
	Mode              string     `json:"mode"`
	SourceMode        string     `json:"source_mode"`
	Route             string     `json:"route"`
	RouteID           string     `json:"route_id,omitempty"`
	RouteName         string     `json:"route_name,omitempty"`
	TripID            string     `json:"trip_id,omitempty"`
	SourceTripID      string     `json:"source_trip_id,omitempty"`
	Destination       string     `json:"destination,omitempty"`
	Direction         string     `json:"direction,omitempty"`
	VehicleType       string     `json:"vehicle_type,omitempty"`
	Latitude          float64    `json:"latitude"`
	Longitude         float64    `json:"longitude"`
	SpeedKPH          *float64   `json:"speed_kph"`
	Bearing           *int       `json:"bearing"`
	DeviationSeconds  *int       `json:"deviation_seconds"`
	MeasurementSecond *int       `json:"measurement_second"`
	MeasuredAt        *time.Time `json:"measured_at"`
	Fresh             bool       `json:"fresh"`
}

type Result struct {
	Vehicles   []Vehicle `json:"vehicles"`
	Rows       int       `json:"rows"`
	Rejected   int       `json:"rejected"`
	Duplicates int       `json:"duplicates"`
}

func Mode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "autobusai", "autobusas":
		return "bus"
	case "troleibusai", "troleibusas":
		return "trolleybus"
	default:
		return "other"
	}
}

func limitedText(s string) string {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || len(s) > 1024 {
		return ""
	}
	return s
}

func optionalInt(s string, min, max int) *int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < min || n > max {
		return nil
	}
	return &n
}

func optionalFloat(s string, min, max float64) *float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < min || n > max {
		return nil
	}
	return &n
}

// Coordinates in gps_full.txt are signed integer microdegrees, longitude first.
// A generous Vilnius-area envelope prevents drawing malformed global locations.
func coordinates(lon, lat string) (float64, float64, bool) {
	x := optionalInt(lon, 24000000, 27000000)
	y := optionalInt(lat, 54000000, 56000000)
	if x == nil || y == nil {
		return 0, 0, false
	}
	return float64(*y) / 1e6, float64(*x) / 1e6, true
}

// MeasurementTime interprets the feed's time-of-day in Europe/Vilnius.
// There is no date in an individual CSV row. Choose the closest valid local
// wall-clock candidate around the provider modification/receipt time, also
// accounting for the repeated hour when daylight saving time ends.
func MeasurementTime(second int, anchor time.Time, loc *time.Location) *time.Time {
	if second < 0 || second >= 86400 || anchor.IsZero() || loc == nil {
		return nil
	}
	local := anchor.In(loc)
	hour, minute, sec := second/3600, second%3600/60, second%60
	var best time.Time
	bestDistance := time.Duration(math.MaxInt64)
	for day := -1; day <= 1; day++ {
		date := local.AddDate(0, 0, day)
		base := time.Date(date.Year(), date.Month(), date.Day(), hour, minute, sec, 0, loc)
		for _, offset := range []time.Duration{-time.Hour, 0, time.Hour} {
			candidate := base.Add(offset).In(loc)
			if candidate.Year() != date.Year() || candidate.YearDay() != date.YearDay() ||
				candidate.Hour() != hour || candidate.Minute() != minute || candidate.Second() != sec {
				continue
			}
			distance := candidate.Sub(anchor)
			if distance < 0 {
				distance = -distance
			}
			if distance < bestDistance {
				best, bestDistance = candidate, distance
			}
		}
	}
	if best.IsZero() {
		return nil
	}
	result := best.UTC()
	return &result
}

// Fresh reports whether a recorded position can be used as current telemetry.
// Small positive clock skew is tolerated, never silently replaced with receipt time.
func Fresh(measured *time.Time, now time.Time, staleAfter time.Duration) bool {
	if measured == nil {
		return false
	}
	age := now.Sub(*measured)
	return age >= -30*time.Second && age <= staleAfter
}

func Parse(r io.Reader, received time.Time, modified *time.Time, loc *time.Location, staleAfter time.Duration) (Result, error) {
	out := Result{Vehicles: []Vehicle{}}
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return out, fmt.Errorf("GPS CSV header: %w", err)
	}
	index := make(map[string]int, len(header))
	for i, name := range header {
		name = strings.TrimSpace(strings.TrimPrefix(name, "\ufeff"))
		if name == "" {
			continue // upstream supplies a trailing empty column
		}
		if _, exists := index[name]; exists {
			return out, fmt.Errorf("GPS CSV duplicate column %q", name)
		}
		index[name] = i
	}
	for _, name := range []string{"Transportas", "Marsrutas", "MasinosNumeris", "Ilguma", "Platuma", "MatavimoLaikas"} {
		if _, ok := index[name]; !ok {
			return out, fmt.Errorf("GPS CSV missing required column %q", name)
		}
	}
	anchor := received
	if modified != nil && !modified.IsZero() && !modified.After(received.Add(30*time.Second)) {
		anchor = *modified
	}
	byID := make(map[string]Vehicle)
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("GPS CSV malformed record: %w", err)
		}
		out.Rows++
		if out.Rows > maxRows {
			return out, errors.New("GPS CSV row limit exceeded")
		}
		get := func(name string) string {
			if i, ok := index[name]; ok && i < len(row) {
				return limitedText(row[i])
			}
			return ""
		}
		sourceMode, route, fleet := get("Transportas"), get("Marsrutas"), get("MasinosNumeris")
		lat, lon, valid := coordinates(get("Ilguma"), get("Platuma"))
		if !valid || sourceMode == "" || fleet == "" || route == "" {
			out.Rejected++
			continue
		}
		mode := Mode(sourceMode)
		// Include source mode in identity so unknown transport categories cannot merge.
		id := strings.ToLower(sourceMode) + ":" + fleet
		v := Vehicle{
			ID: id, FleetNumber: fleet, Mode: mode, SourceMode: sourceMode,
			Route: route, TripID: get("ReisoIdGTFS"), SourceTripID: get("ReisoID"),
			Destination: get("KryptiesPavadinimas"), Direction: get("KryptiesTipas"),
			VehicleType: get("MasinosTipas"), Latitude: lat, Longitude: lon,
			SpeedKPH:          optionalFloat(get("Greitis"), 0, 180),
			Bearing:           optionalInt(get("Azimutas"), 0, 360),
			DeviationSeconds:  optionalInt(get("NuokrypisSekundemis"), -86400, 86400),
			MeasurementSecond: optionalInt(get("MatavimoLaikas"), 0, 86399),
		}
		if v.Bearing != nil && *v.Bearing == 360 {
			zero := 0
			v.Bearing = &zero
		}
		if v.MeasurementSecond != nil {
			v.MeasuredAt = MeasurementTime(*v.MeasurementSecond, anchor, loc)
		}
		v.Fresh = Fresh(v.MeasuredAt, received, staleAfter)
		if previous, ok := byID[id]; ok {
			out.Duplicates++
			if previous.MeasuredAt != nil && (v.MeasuredAt == nil || !v.MeasuredAt.After(*previous.MeasuredAt)) {
				continue
			}
		}
		byID[id] = v
	}
	if out.Rows > 0 && len(byID) == 0 {
		return out, errors.New("GPS CSV contains no valid vehicle records")
	}
	for _, v := range byID {
		out.Vehicles = append(out.Vehicles, v)
	}
	sort.Slice(out.Vehicles, func(i, j int) bool { return out.Vehicles[i].ID < out.Vehicles[j].ID })
	return out, nil
}
