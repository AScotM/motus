package observe

import (
	"testing"
	"time"

	"motus/internal/feed"
)

func TestMetricsOnlyFreshAndNullAware(t *testing.T) {
	speed := 20.0
	offset := -90
	zero := 0
	m := Aggregate([]feed.Vehicle{
		{Mode: "bus", Route: "5", Fresh: true, SpeedKPH: &speed, DeviationSeconds: &offset},
		{Mode: "bus", Route: "5", Fresh: true, DeviationSeconds: &zero},
		{Mode: "trolleybus", Route: "5", Fresh: true},
		{Mode: "bus", Route: "1", Fresh: false, SpeedKPH: &speed},
	})
	if m.Fresh != 3 || m.Stale != 1 || m.ActiveRoutes != 2 || m.Bus != 2 || m.Trolleybus != 1 || m.SpeedSamples != 1 || *m.MeanSpeedKPH != 20 || m.DeviationSamples != 2 || *m.MeanAbsDeviation != 45 || m.Over60Seconds != 1 {
		t.Fatalf("bad metrics %+v", m)
	}
}

func TestAbsentMeasurementsRemainNull(t *testing.T) {
	m := Aggregate([]feed.Vehicle{{Mode: "bus", Fresh: true}})
	if m.MeanSpeedKPH != nil || m.MeanAbsDeviation != nil {
		t.Fatal("missing numbers became zero")
	}
}

func TestSnapshotAgesWithoutMutation(t *testing.T) {
	now := time.Now().UTC()
	v := feed.Vehicle{Mode: "bus", Route: "2", Fresh: true, MeasuredAt: &now}
	s := Build(feed.Result{Vehicles: []feed.Vehicle{v}}, "fixture", now, nil, 120*time.Second, nil)
	after := s.At(now.Add(121 * time.Second))
	if after.State != "stale" || after.Metrics.Fresh != 0 || s.Metrics.Fresh != 1 || !s.Vehicles[0].Fresh {
		t.Fatal("snapshot age or mutation")
	}
}

func TestEmptyAndPartialStates(t *testing.T) {
	now := time.Now().UTC()
	s := Build(feed.Result{}, "fixture", now, nil, time.Minute, nil)
	if s.State != "empty" {
		t.Fatal(s.State)
	}
	s = Build(feed.Result{Vehicles: []feed.Vehicle{{Fresh: true}}, Rejected: 1}, "fixture", now, nil, time.Minute, nil)
	if s.State != "partial" {
		t.Fatal(s.State)
	}
}
