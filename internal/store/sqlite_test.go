package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"motus/internal/feed"
	"motus/internal/observe"
)

func fixture(at time.Time, count int, speed *float64) observe.Snapshot {
	vehicles := make([]feed.Vehicle, count)
	for i := range vehicles {
		vehicles[i] = feed.Vehicle{Fresh: true, MeasuredAt: &at, Mode: "bus", Route: "fixture", SpeedKPH: speed}
	}
	return observe.Build(feed.Result{Vehicles: vehicles}, "fixture", at, nil, time.Minute, nil)
}

func TestRecordDeduplicatesAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		added, err := s.Record(ctx, fixture(now, 2, nil), time.Hour)
		if err != nil || added != (i == 0) {
			t.Fatalf("insert %d %v %v", i, added, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h, err := s.History(ctx, now.Add(-time.Hour), now.Add(time.Minute))
	if err != nil || len(h.Points) != 1 || h.Points[0].Observations != 1 || h.Points[0].MeanVehicles != 2 || h.Points[0].MeanSpeedKPH != nil {
		t.Fatalf("bad history %+v %v", h, err)
	}
}

func TestHistoryWeightedSpeedAndRetention(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute).Add(10 * time.Second)
	a, b := 10.0, 30.0
	for _, sample := range []observe.Snapshot{fixture(now.Add(-2*time.Hour), 1, &a), fixture(now, 1, &a), fixture(now.Add(time.Second), 3, &b)} {
		if _, err := s.Record(ctx, sample, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	h, err := s.History(ctx, now.Add(-3*time.Hour), now.Add(time.Minute))
	if err != nil || len(h.Points) != 1 || h.Points[0].Observations != 2 || h.Points[0].MeanSpeedKPH == nil || *h.Points[0].MeanSpeedKPH != 25 {
		t.Fatalf("weighted query %+v %v", h, err)
	}
}

func TestNoHistoryForStaleOrEmpty(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	sample := fixture(now, 1, nil).At(now.Add(time.Hour))
	if added, err := s.Record(context.Background(), sample, time.Hour); err != nil || added {
		t.Fatalf("stale sample added %v %v", added, err)
	}
}

func TestHistoryInvalidWindow(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	if _, err := s.History(context.Background(), now, now); err == nil {
		t.Fatal("accepted empty range")
	}
}
