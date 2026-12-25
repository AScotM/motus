package collector

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	_ "time/tzdata"

	"motus/internal/observe"
)

type recorderFixture struct{ count int }

func (r *recorderFixture) Record(_ context.Context, s observe.Snapshot, _ time.Duration) (bool, error) {
	r.count++
	return true, nil
}

func cfg() Config {
	return Config{Interval: 30 * time.Second, GTFSInterval: 30 * time.Minute, StaleAfter: 120 * time.Second, Retention: time.Hour}
}
func logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
func loc(t *testing.T) *time.Location {
	t.Helper()
	l, e := time.LoadLocation("Europe/Vilnius")
	if e != nil {
		t.Fatal(e)
	}
	return l
}

func TestOutageRetainsSnapshotButReevaluatesAge(t *testing.T) {
	l := loc(t)
	var fail atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		now := time.Now().In(l)
		seconds := now.Hour()*3600 + now.Minute()*60 + now.Second()
		fmt.Fprintf(w, "Transportas,Marsrutas,MasinosNumeris,Ilguma,Platuma,MatavimoLaikas\nAutobusai,9,fixture,25280000,54690000,%d\n", seconds)
	}))
	defer s.Close()
	config := cfg()
	config.GPSURL = s.URL
	recorder := &recorderFixture{}
	c := New(config, s.Client(), recorder, l, logger())
	if err := c.PollGPS(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := c.Get(time.Now())
	if before.Snapshot == nil || before.Snapshot.Metrics.Fresh != 1 || recorder.count != 1 {
		t.Fatalf("bad initial state %+v", before)
	}
	fail.Store(true)
	if err := c.PollGPS(context.Background()); err == nil {
		t.Fatal("expected upstream failure")
	}
	after := c.Get(time.Now().Add(3 * time.Minute))
	if after.GPS.State != "unavailable" || after.Snapshot == nil || after.Snapshot.Metrics.Fresh != 0 || after.Snapshot.State != "stale" || recorder.count != 1 {
		t.Fatalf("bad cached state %+v", after)
	}
}

func staticArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	files := map[string]string{
		"routes.txt": "route_id,route_short_name,route_type\nr,9,3\n",
		"trips.txt":  "route_id,trip_id,shape_id\nr,t,s\n",
		"stops.txt":  "stop_id,stop_name,stop_lat,stop_lon\np,Test,54.69,25.28\n",
		"shapes.txt": "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\ns,54.69,25.28,1\ns,54.70,25.29,2\n",
	}
	for name, body := range files {
		w, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write([]byte(body)); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}

func TestGTFSConditionalCacheAndCorruptRefresh(t *testing.T) {
	data := staticArchive(t)
	var mode atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			w.Header().Set("ETag", "fixture")
			w.Write(data)
		case 1:
			if r.Header.Get("If-None-Match") != "fixture" {
				t.Error("missing ETag")
			}
			w.WriteHeader(304)
		default:
			w.Write([]byte("bad archive"))
		}
	}))
	defer s.Close()
	config := cfg()
	config.GTFSURL = s.URL
	config.CachePath = filepath.Join(t.TempDir(), "gtfs.zip")
	c := New(config, s.Client(), nil, loc(t), logger())
	if err := c.PollGTFS(context.Background()); err != nil {
		t.Fatal(err)
	}
	net, info := c.Network()
	if net == nil || info.State != "fresh" || info.Revision == "" {
		t.Fatal("missing network")
	}
	mode.Store(1)
	if err := c.PollGTFS(context.Background()); err != nil {
		t.Fatal(err)
	}
	mode.Store(2)
	if err := c.PollGTFS(context.Background()); err == nil {
		t.Fatal("accepted corrupt refresh")
	}
	current, updated := c.Network()
	if updated.State != "cached" || current != net || updated.Revision != info.Revision {
		t.Fatal("valid archive lost")
	}
	restarted := New(config, s.Client(), nil, loc(t), logger())
	restarted.LoadCache()
	n, h := restarted.Network()
	if n == nil || h.State != "cached" || h.Revision != info.Revision {
		t.Fatal("cache not restored")
	}
}
