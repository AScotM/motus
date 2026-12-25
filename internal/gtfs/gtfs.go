// Package gtfs parses the static GTFS tables needed by the map and vehicle
// enrichment. The ZIP is read in place, never extracted to the filesystem.
// SPDX-License-Identifier: GPL-3.0-only
package gtfs

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"motus/internal/feed"
)

const DefaultURL = "https://www.stops.lt/vilnius/vilnius/gtfs.zip"
const maxTableBytes = 64 << 20
const maxTableRows = 1_000_000

type Route struct {
	ID    string `json:"id"`
	Short string `json:"short_name"`
	Long  string `json:"long_name"`
	Mode  string `json:"mode"`
	Type  int    `json:"type"`
}

type Stop struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}

type Shape struct {
	ID       string       `json:"id"`
	RouteIDs []string     `json:"route_ids"`
	Points   [][2]float64 `json:"points"` // [latitude, longitude]
}

type Network struct {
	Routes      []Route          `json:"routes"`
	Stops       []Stop           `json:"stops"`
	Shapes      []Shape          `json:"shapes"`
	TripCount   int              `json:"trip_count"`
	TripToRoute map[string]Route `json:"-"`
	ByID        map[string]Route `json:"-"`
	UniqueRoute map[string]Route `json:"-"`
}

func routeMode(kind int) string {
	switch {
	case kind == 800:
		return "trolleybus"
	case kind == 3 || (kind >= 700 && kind < 800):
		return "bus"
	default:
		return "other"
	}
}

func point(lat, lon string) (float64, float64, bool) {
	y, e1 := strconv.ParseFloat(lat, 64)
	x, e2 := strconv.ParseFloat(lon, 64)
	valid := e1 == nil && e2 == nil && !math.IsNaN(y) && !math.IsNaN(x) &&
		y >= 54 && y <= 56 && x >= 24 && x <= 27
	return y, x, valid
}

// readTable is strict about headers and structural CSV errors. Individual
// coordinates can be absent or invalid; callers discard those rows explicitly.
func readTable(files map[string]*zip.File, name string, required []string, consume func(func(string) string) error) error {
	file, exists := files[name]
	if !exists {
		return fmt.Errorf("GTFS missing %s", name)
	}
	if file.UncompressedSize64 > maxTableBytes {
		return fmt.Errorf("GTFS %s uncompressed size exceeds limit", name)
	}
	rc, err := file.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	reader := csv.NewReader(io.LimitReader(rc, maxTableBytes+1))
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("GTFS %s header: %w", name, err)
	}
	indices := make(map[string]int, len(header))
	for i, column := range header {
		column = strings.TrimSpace(strings.TrimPrefix(column, "\ufeff"))
		if _, ok := indices[column]; ok {
			return fmt.Errorf("GTFS %s duplicate column %q", name, column)
		}
		indices[column] = i
	}
	for _, column := range required {
		if _, exists := indices[column]; !exists {
			return fmt.Errorf("GTFS %s lacks %s", name, column)
		}
	}
	for n := 0; ; n++ {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("GTFS %s: %w", name, err)
		}
		if n >= maxTableRows {
			return fmt.Errorf("GTFS %s row limit exceeded", name)
		}
		if len(row) != len(header) {
			return fmt.Errorf("GTFS %s row %d has %d columns; expected %d", name, n+2, len(row), len(header))
		}
		get := func(name string) string {
			if i, ok := indices[name]; ok {
				value := strings.TrimSpace(row[i])
				if len(value) <= 1024 {
					return value
				}
			}
			return ""
		}
		if err := consume(get); err != nil {
			return fmt.Errorf("GTFS %s row %d: %w", name, n+2, err)
		}
	}
}

type indexedPoint struct {
	sequence int
	point    [2]float64
}

func Parse(data []byte) (*Network, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("GTFS ZIP: %w", err)
	}
	if len(z.File) > 1024 {
		return nil, errors.New("GTFS ZIP entry limit exceeded")
	}
	files := make(map[string]*zip.File)
	for _, f := range z.File {
		switch f.Name {
		case "routes.txt", "trips.txt", "stops.txt", "shapes.txt":
			if _, duplicate := files[f.Name]; duplicate {
				return nil, fmt.Errorf("GTFS duplicate member %s", f.Name)
			}
			files[f.Name] = f
		}
	}
	net := &Network{
		Routes: []Route{}, Stops: []Stop{}, Shapes: []Shape{},
		ByID: map[string]Route{}, TripToRoute: map[string]Route{}, UniqueRoute: map[string]Route{},
	}
	ambiguous := map[string]bool{}
	if err := readTable(files, "routes.txt", []string{"route_id", "route_short_name", "route_type"}, func(get func(string) string) error {
		id, name := get("route_id"), get("route_short_name")
		kind, err := strconv.Atoi(get("route_type"))
		if err != nil || id == "" || name == "" || kind < 0 {
			return errors.New("invalid route identity or type")
		}
		if _, exists := net.ByID[id]; exists {
			return fmt.Errorf("duplicate route ID %q", id)
		}
		route := Route{ID: id, Short: name, Long: get("route_long_name"), Mode: routeMode(kind), Type: kind}
		net.ByID[id] = route
		net.Routes = append(net.Routes, route)
		key := route.Mode + ":" + strings.ToLower(name)
		if _, exists := net.UniqueRoute[key]; exists {
			ambiguous[key] = true
		}
		net.UniqueRoute[key] = route
		return nil
	}); err != nil {
		return nil, err
	}
	for key := range ambiguous {
		delete(net.UniqueRoute, key)
	}
	shapeRoutes := make(map[string]map[string]bool)
	if err := readTable(files, "trips.txt", []string{"route_id", "trip_id", "shape_id"}, func(get func(string) string) error {
		routeID, tripID, shapeID := get("route_id"), get("trip_id"), get("shape_id")
		route, exists := net.ByID[routeID]
		if !exists || tripID == "" {
			return errors.New("unknown route or missing trip ID")
		}
		if _, exists := net.TripToRoute[tripID]; exists {
			return fmt.Errorf("duplicate trip ID %q", tripID)
		}
		net.TripToRoute[tripID] = route
		if shapeID != "" {
			if shapeRoutes[shapeID] == nil {
				shapeRoutes[shapeID] = make(map[string]bool)
			}
			shapeRoutes[shapeID][routeID] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	net.TripCount = len(net.TripToRoute)
	stopIDs := make(map[string]bool)
	if err := readTable(files, "stops.txt", []string{"stop_id", "stop_name", "stop_lat", "stop_lon"}, func(get func(string) string) error {
		id, name := get("stop_id"), get("stop_name")
		lat, lon, valid := point(get("stop_lat"), get("stop_lon"))
		if !valid || id == "" || name == "" || stopIDs[id] {
			return nil
		}
		stopIDs[id] = true
		net.Stops = append(net.Stops, Stop{ID: id, Name: name, Lat: lat, Lon: lon})
		return nil
	}); err != nil {
		return nil, err
	}
	shapePoints := make(map[string][]indexedPoint)
	if err := readTable(files, "shapes.txt", []string{"shape_id", "shape_pt_lat", "shape_pt_lon", "shape_pt_sequence"}, func(get func(string) string) error {
		id := get("shape_id")
		// Only shapes referenced by known trips contribute to the network.
		if shapeRoutes[id] == nil {
			return nil
		}
		sequence, err := strconv.Atoi(get("shape_pt_sequence"))
		lat, lon, valid := point(get("shape_pt_lat"), get("shape_pt_lon"))
		if err != nil || sequence < 0 || !valid {
			return nil
		}
		shapePoints[id] = append(shapePoints[id], indexedPoint{sequence, [2]float64{lat, lon}})
		return nil
	}); err != nil {
		return nil, err
	}
	for id, points := range shapePoints {
		sort.SliceStable(points, func(i, j int) bool { return points[i].sequence < points[j].sequence })
		shape := Shape{ID: id, RouteIDs: []string{}, Points: [][2]float64{}}
		for routeID := range shapeRoutes[id] {
			shape.RouteIDs = append(shape.RouteIDs, routeID)
		}
		sort.Strings(shape.RouteIDs)
		lastSeq := -1
		for _, p := range points {
			if p.sequence == lastSeq {
				continue
			}
			lastSeq = p.sequence
			shape.Points = append(shape.Points, p.point)
		}
		if len(shape.Points) >= 2 {
			net.Shapes = append(net.Shapes, shape)
		}
	}
	if len(net.Routes) == 0 || len(net.Stops) == 0 || len(net.TripToRoute) == 0 || len(net.Shapes) == 0 {
		return nil, errors.New("GTFS is missing usable routes, trips, stops or shapes")
	}
	sort.Slice(net.Routes, func(i, j int) bool { return net.Routes[i].ID < net.Routes[j].ID })
	sort.Slice(net.Stops, func(i, j int) bool { return net.Stops[i].ID < net.Stops[j].ID })
	sort.Slice(net.Shapes, func(i, j int) bool { return net.Shapes[i].ID < net.Shapes[j].ID })
	return net, nil
}

// Match never guesses between ambiguous routes. An exact trip match wins.
func (n *Network) Match(v feed.Vehicle) (Route, bool) {
	if n == nil {
		return Route{}, false
	}
	if v.TripID != "" {
		if route, ok := n.TripToRoute[v.TripID]; ok {
			return route, true
		}
	}
	route, ok := n.UniqueRoute[v.Mode+":"+strings.ToLower(v.Route)]
	return route, ok
}
