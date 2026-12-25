// Package store persists aggregate observations, not vehicle movement histories.
// SPDX-License-Identifier: GPL-3.0-only
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
	"motus/internal/observe"
)

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS samples (
    measured_at INTEGER PRIMARY KEY,
    received_at INTEGER NOT NULL,
    fresh INTEGER NOT NULL,
    buses INTEGER NOT NULL,
    trolleybuses INTEGER NOT NULL,
    other INTEGER NOT NULL,
    routes INTEGER NOT NULL,
    speed_samples INTEGER NOT NULL,
    mean_speed REAL,
    deviation_samples INTEGER NOT NULL,
    mean_abs_deviation REAL,
    over_60_seconds INTEGER NOT NULL
);
PRAGMA user_version=1;
`

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		// Precreate with restrictive permissions; SQLite creates auxiliary files.
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL;"); err != nil {
		db.Close()
		return nil, fmt.Errorf("SQLite PRAGMA: %w", err)
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version > 1 {
		db.Close()
		return nil, fmt.Errorf("unsupported SQLite schema version %d: %v", version, err)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("SQLite schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Record writes only observations containing fresh vehicle measurements. The
// latest fresh measurement is the unique key, so a frozen upstream feed does
// not produce fictitious history. A transaction couples retention and insert.
func (s *Store) Record(ctx context.Context, sample observe.Snapshot, retention time.Duration) (bool, error) {
	var latest time.Time
	for _, v := range sample.Vehicles {
		if v.Fresh && v.MeasuredAt != nil && v.MeasuredAt.After(latest) {
			latest = *v.MeasuredAt
		}
	}
	if latest.IsZero() || sample.Metrics.Fresh == 0 {
		return false, nil
	}
	m := sample.Metrics
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO samples
		(measured_at, received_at, fresh, buses, trolleybuses, other, routes, speed_samples,
		 mean_speed, deviation_samples, mean_abs_deviation, over_60_seconds)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		latest.Unix(), sample.ReceivedAt.Unix(), m.Fresh, m.Bus, m.Trolleybus, m.Other,
		m.ActiveRoutes, m.SpeedSamples, m.MeanSpeedKPH, m.DeviationSamples, m.MeanAbsDeviation, m.Over60Seconds)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM samples WHERE received_at < ?", sample.ReceivedAt.Add(-retention).Unix()); err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return changed > 0, nil
}

type Point struct {
	Time             time.Time `json:"time"`
	Observations     int       `json:"observations"`
	MeanVehicles     float64   `json:"mean_vehicles"`
	MeanBuses        float64   `json:"mean_buses"`
	MeanTrolleybuses float64   `json:"mean_trolleybuses"`
	MeanOther        float64   `json:"mean_other"`
	MeanActiveRoutes float64   `json:"mean_active_routes"`
	MeanSpeedKPH     *float64  `json:"mean_speed_kph"`
	MeanAbsDeviation *float64  `json:"mean_abs_deviation_seconds"`
}

type History struct {
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`
	BucketSeconds int64     `json:"bucket_seconds"`
	Points        []Point   `json:"points"`
}

// History returns at most about 360 buckets. Missing buckets are not filled;
// the browser displays gaps. Speeds/deviations use measurement-count weighting.
func (s *Store) History(ctx context.Context, from, to time.Time) (History, error) {
	if !from.Before(to) || to.Sub(from) > 168*time.Hour {
		return History{}, errors.New("invalid history interval")
	}
	bucket := int64((to.Sub(from).Seconds() + 359) / 360)
	bucket = ((bucket + 59) / 60) * 60
	if bucket < 60 {
		bucket = 60
	}
	out := History{From: from, To: to, BucketSeconds: bucket, Points: []Point{}}
	rows, err := s.db.QueryContext(ctx, `SELECT (measured_at / ?) * ? AS bucket, COUNT(*),
		AVG(fresh), AVG(buses), AVG(trolleybuses), AVG(other), AVG(routes),
		SUM(mean_speed * speed_samples) / NULLIF(SUM(speed_samples),0),
		SUM(mean_abs_deviation * deviation_samples) / NULLIF(SUM(deviation_samples),0)
		FROM samples WHERE measured_at >= ? AND measured_at <= ?
		GROUP BY bucket ORDER BY bucket LIMIT 362`, bucket, bucket, from.Unix(), to.Unix())
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Point
		var ts int64
		if err := rows.Scan(&ts, &p.Observations, &p.MeanVehicles, &p.MeanBuses, &p.MeanTrolleybuses,
			&p.MeanOther, &p.MeanActiveRoutes, &p.MeanSpeedKPH, &p.MeanAbsDeviation); err != nil {
			return out, err
		}
		p.Time = time.Unix(ts, 0).UTC()
		out.Points = append(out.Points, p)
	}
	return out, rows.Err()
}
