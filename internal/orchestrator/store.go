package orchestrator

import (
	"context"
	"sort"
	"sync"
	"time"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
)

// Event is something worth showing an operator or keeping for a report.
type Event struct {
	TS       time.Time `json:"ts"`
	Aircraft string    `json:"aircraft"`
	Kind     string    `json:"kind"`
	Detail   string    `json:"detail"`
}

// Availability is per aircraft and network: how many samples were up out of all samples.
type Availability struct {
	Aircraft string  `json:"aircraft"`
	Network  string  `json:"network"`
	Samples  int     `json:"samples"`
	UpPct    float64 `json:"up_pct"`
}

// Store keeps link history and events. The Postgres implementation is the real one;
// the memory one backs tests and the no-database demo.
type Store interface {
	SaveReport(ctx context.Context, r *pb.Report) error
	SaveEvent(ctx context.Context, e Event) error
	Availability(ctx context.Context, since time.Time) ([]Availability, error)
	Close()
}

type MemStore struct {
	mu      sync.Mutex
	reports []*pb.Report
	events  []Event
}

// EventList and ReportCount are safe to call while streams are running.
func (m *MemStore) EventList() []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Event(nil), m.events...)
}

func (m *MemStore) ReportCount() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.reports) }

func (m *MemStore) SaveReport(_ context.Context, r *pb.Report) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reports = append(m.reports, r)
	return nil
}

func (m *MemStore) SaveEvent(_ context.Context, e Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, e)
	return nil
}

func (m *MemStore) Availability(_ context.Context, since time.Time) ([]Availability, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type k struct{ a, n string }
	tot, up := map[k]int{}, map[k]int{}
	for _, r := range m.reports {
		if time.UnixMilli(r.TsUnixMs).Before(since) {
			continue
		}
		for _, l := range r.Links {
			key := k{r.AircraftId, l.Network.String()}
			tot[key]++
			if l.Up {
				up[key]++
			}
		}
	}
	var out []Availability
	for key, n := range tot {
		out = append(out, Availability{key.a, key.n, n, 100 * float64(up[key]) / float64(n)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Aircraft != out[j].Aircraft {
			return out[i].Aircraft < out[j].Aircraft
		}
		return out[i].Network < out[j].Network
	})
	return out, nil
}

func (m *MemStore) Close() {}
