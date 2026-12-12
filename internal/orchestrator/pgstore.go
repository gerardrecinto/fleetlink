package orchestrator

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
)

const Schema = `
CREATE TABLE IF NOT EXISTS link_samples (
  ts          timestamptz NOT NULL,
  aircraft    text        NOT NULL,
  network     text        NOT NULL,
  snr_db      real        NOT NULL,
  latency_ms  real        NOT NULL,
  tput_mbps   real        NOT NULL,
  up          boolean     NOT NULL,
  active      boolean     NOT NULL
);
CREATE INDEX IF NOT EXISTS link_samples_aircraft_ts ON link_samples (aircraft, ts DESC);
CREATE INDEX IF NOT EXISTS link_samples_ts_brin ON link_samples USING brin (ts);
CREATE TABLE IF NOT EXISTS events (
  ts       timestamptz NOT NULL,
  aircraft text        NOT NULL,
  kind     text        NOT NULL,
  detail   text        NOT NULL
);
CREATE INDEX IF NOT EXISTS events_ts ON events (ts DESC);
`

type PGStore struct{ pool *pgxpool.Pool }

// OpenPG connects and creates the schema, retrying for up to ~30 s so the service can
// start before its database does (normal when both come up together).
func OpenPG(ctx context.Context, url string) (*PGStore, error) {
	var err error
	for i := 0; i < 30; i++ {
		var p *pgxpool.Pool
		if p, err = pgxpool.New(ctx, url); err == nil {
			if _, err = p.Exec(ctx, Schema); err == nil {
				return &PGStore{p}, nil
			}
			p.Close()
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, err
}

func (s *PGStore) SaveReport(ctx context.Context, r *pb.Report) error {
	b := &pgx.Batch{}
	ts := time.UnixMilli(r.TsUnixMs)
	for _, l := range r.Links {
		b.Queue(`INSERT INTO link_samples VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			ts, r.AircraftId, l.Network.String(), l.SnrDb, l.LatencyMs, l.ThroughputMbps, l.Up, l.Network == r.Active)
	}
	return s.pool.SendBatch(ctx, b).Close()
}

func (s *PGStore) SaveEvent(ctx context.Context, e Event) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO events VALUES ($1,$2,$3,$4)`, e.TS, e.Aircraft, e.Kind, e.Detail)
	return err
}

func (s *PGStore) Availability(ctx context.Context, since time.Time) ([]Availability, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT aircraft, network, count(*), 100.0 * avg(up::int)
		FROM link_samples WHERE ts >= $1 GROUP BY aircraft, network ORDER BY aircraft, network`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Availability
	for rows.Next() {
		var a Availability
		if err := rows.Scan(&a.Aircraft, &a.Network, &a.Samples, &a.UpPct); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *PGStore) Close() { s.pool.Close() }
