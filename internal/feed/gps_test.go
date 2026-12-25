package feed

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

const header = "Transportas,Marsrutas,ReisoID,MasinosNumeris,Ilguma,Platuma,Greitis,Azimutas,NuokrypisSekundemis,MatavimoLaikas,KryptiesPavadinimas,ReisoIdGTFS,\n"
const testRow = "Autobusai,9,fixture-trip,fixture-1,25280000,54690000,0,360,-1,43200,Fixture stop,fixture-gtfs,\n"

func local(t *testing.T) (*time.Location, time.Time) {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatal(err)
	}
	return loc, time.Date(2026, 12, 25, 12, 0, 15, 0, loc)
}

func TestGPSCoordinatesMeasurementsAndSignedOffset(t *testing.T) {
	loc, now := local(t)
	r, err := Parse(strings.NewReader(header+testRow), now, nil, loc, 120*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	v := r.Vehicles[0]
	if v.Latitude != 54.69 || v.Longitude != 25.28 || v.Mode != "bus" || !v.Fresh || v.Route != "9" || v.TripID != "fixture-gtfs" {
		t.Fatalf("bad observation: %+v", v)
	}
	if *v.SpeedKPH != 0 || *v.DeviationSeconds != -1 || *v.Bearing != 0 {
		t.Fatal("zero or signed measurement lost")
	}
	if v.MeasuredAt.In(loc).Hour() != 12 {
		t.Fatal("incorrect measurement time")
	}
}

func TestHeaderMappingAndMissingValues(t *testing.T) {
	loc, now := local(t)
	data := "\ufeffMarsrutas,MasinosNumeris,MatavimoLaikas,Transportas,Platuma,Ilguma,Greitis,NuokrypisSekundemis\n" +
		"2,fixture-2,43200,Troleibusai,54690000,25280000,,\n"
	r, err := Parse(strings.NewReader(data), now, nil, loc, 120*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	v := r.Vehicles[0]
	if v.Mode != "trolleybus" || v.SpeedKPH != nil || v.DeviationSeconds != nil || v.Bearing != nil {
		t.Fatalf("missing values not null: %+v", v)
	}
}

func TestDuplicatesKeepNewest(t *testing.T) {
	loc, now := local(t)
	newer := strings.Replace(testRow, "43200", "43210", 1)
	r, err := Parse(strings.NewReader(header+newer+testRow), now, nil, loc, 120*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if r.Duplicates != 1 || len(r.Vehicles) != 1 || *r.Vehicles[0].MeasurementSecond != 43210 {
		t.Fatal("deduplication failed")
	}
}

func TestRejectMalformedAndOutOfArea(t *testing.T) {
	loc, now := local(t)
	for _, data := range []string{"<html>not CSV</html>", header + strings.Replace(testRow, "54690000", "10000000", 1), header + "\"broken\n"} {
		if _, err := Parse(strings.NewReader(data), now, nil, loc, time.Minute); err == nil {
			t.Fatalf("accepted malformed feed %q", data)
		}
	}
	r, err := Parse(strings.NewReader(header+testRow+strings.Replace(testRow, "54690000", "10000000", 1)), now, nil, loc, 120*time.Second)
	if err != nil || r.Rejected != 1 || len(r.Vehicles) != 1 {
		t.Fatalf("partially invalid feed: %+v %v", r, err)
	}
}

func TestHeaderOnlyFeed(t *testing.T) {
	loc, now := local(t)
	r, err := Parse(strings.NewReader(header), now, nil, loc, time.Minute)
	if err != nil || r.Rows != 0 || r.Vehicles == nil || len(r.Vehicles) != 0 {
		t.Fatalf("bad empty feed %+v %v", r, err)
	}
}

func TestMidnightAndCachedProviderTime(t *testing.T) {
	loc, _ := local(t)
	now := time.Date(2026, 12, 26, 0, 0, 5, 0, loc)
	at := MeasurementTime(86395, now, loc)
	if at == nil || at.In(loc).Day() != 25 || now.Sub(*at) != 10*time.Second {
		t.Fatalf("midnight rollover: %v", at)
	}
	stale := now.Add(-24 * time.Hour)
	measured := MeasurementTime(86395, stale, loc)
	if Fresh(measured, now, 120*time.Second) {
		t.Fatal("cached measurement appears fresh")
	}
}

func TestDSTFoldAndFreshness(t *testing.T) {
	loc, _ := local(t)
	// Vilnius UTC+2 after the autumn clock change, second occurrence of 03:30.
	anchor := time.Date(2026, 10, 25, 1, 30, 10, 0, time.UTC)
	p := MeasurementTime(3*3600+30*60, anchor, loc)
	if p == nil || anchor.Sub(*p) != 10*time.Second {
		t.Fatalf("DST fold: %v", p)
	}
	if Fresh(nil, anchor, time.Minute) || Fresh(p, anchor.Add(2*time.Minute), time.Minute) {
		t.Fatal("stale or absent position accepted")
	}
}

func TestInvalidOptionalValues(t *testing.T) {
	loc, now := local(t)
	row := "Autobusai,9,x,v,25280000,54690000,-1,999,broken,999999,Test,trip,\n"
	r, err := Parse(strings.NewReader(header+row), now, nil, loc, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	v := r.Vehicles[0]
	if v.SpeedKPH != nil || v.Bearing != nil || v.DeviationSeconds != nil || v.MeasuredAt != nil || v.Fresh {
		t.Fatal("invalid values not marked unknown")
	}
}

func TestFetchBoundsAndStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		max    int64
		ok     bool
	}{
		{"ok", 200, "hello", 10, true}, {"oversize", 200, "too long", 2, false}, {"bad", 503, "bad", 10, false}, {"empty", 200, "", 10, false}, {"not-modified", 304, "", 10, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
			defer s.Close()
			d, err := Fetch(context.Background(), s.Client(), s.URL, tc.max, "", nil)
			if (err == nil) != tc.ok {
				t.Fatalf("result %v %v", d, err)
			}
			if tc.status == 304 && !d.Unchanged {
				t.Fatal("304 not recognised")
			}
		})
	}
}

func TestFetchConditionalAndLastModified(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "fixture" || r.Header.Get("If-Modified-Since") != now.Format(http.TimeFormat) {
			t.Error("missing conditional headers")
		}
		w.Header().Set("Last-Modified", now.Format(http.TimeFormat))
		w.Header().Set("ETag", "fixture")
		fmt.Fprint(w, "data")
	}))
	defer s.Close()
	d, err := Fetch(context.Background(), s.Client(), s.URL, 100, "fixture", &now)
	if err != nil || d.Modified == nil || !d.Modified.Equal(now) || d.ETag != "fixture" {
		t.Fatalf("bad metadata: %+v %v", d, err)
	}
}
