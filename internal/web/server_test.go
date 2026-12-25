package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"motus/internal/collector"
	"motus/internal/feed"
	"motus/internal/store"
)

func testServer(t *testing.T) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c := collector.New(collector.Config{Interval: 30 * time.Second}, &http.Client{}, nil, time.UTC, logger)
	assets := fstest.MapFS{"index.html": {Data: []byte("<title>Motus</title>")}, "assets/app.js": {Data: []byte("export const ready=true;")}}
	return (Server{Collector: c, Store: db, Assets: assets, Log: logger}).Handler()
}
func TestHTTPRoutesAndNoInventedData(t *testing.T) {
	handler := testServer(t)
	for _, tc := range []struct {
		path     string
		status   int
		contains string
	}{
		{"/", 200, "Motus"}, {"/assets/app.js", 200, "ready=true"}, {"/api/state", 200, `"snapshot":null`},
		{"/api/network", 503, "unavailable"}, {"/api/history?hours=1", 200, `"points":[]`},
		{"/api/history?hours=999", 400, "integer"}, {"/api/vehicles.csv", 503, "No vehicle"},
		{"/assets/", 404, "404"}, {"/api/unknown", 404, "404"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("missing header")
			}
		})
	}
}
func TestHTTPReadOnly(t *testing.T) {
	w := httptest.NewRecorder()
	testServer(t).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/state", nil))
	if w.Code != 405 {
		t.Fatalf("expected 405, got %d", w.Code)
	}
}
func TestCSVFormulaProtectionAndSignedValues(t *testing.T) {
	offset := -12
	v := feed.Vehicle{FleetNumber: "=2+2", Destination: "  @SUM(1)", DeviationSeconds: &offset}
	row := vehicleCSV(v)
	if row[0] != "'=2+2" || row[4] != "'  @SUM(1)" || row[10] != "-12" {
		t.Fatalf("CSV fields %v", row)
	}
}
