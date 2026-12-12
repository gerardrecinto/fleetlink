// Package orchestrator is the cloud side: it terminates one long-lived gRPC stream per
// aircraft, keeps the live picture of the fleet, applies the network policy, and sends
// commands down. REST and a server-sent event feed for the UI sit on top (http.go).
package orchestrator

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
	"github.com/gerardrecinto/fleetlink/internal/auth"
	"github.com/gerardrecinto/fleetlink/internal/policy"
)

var (
	ErrNotConnected = errors.New("aircraft not connected")
	ErrLinkDown     = errors.New("target link is down")
	ErrPending      = errors.New("a command is already in flight")
)

type Config struct {
	Policy     policy.Config
	AckTimeout time.Duration
	PinFor     time.Duration // how long an operator's choice holds against the policy
}

type LinkState struct {
	Network        string  `json:"network"`
	SnrDb          float64 `json:"snr_db"`
	LatencyMs      float64 `json:"latency_ms"`
	ThroughputMbps float64 `json:"throughput_mbps"`
	Up             bool    `json:"up"`
}

type AircraftState struct {
	ID        string      `json:"id"`
	Connected bool        `json:"connected"`
	LastSeen  time.Time   `json:"last_seen"`
	Active    string      `json:"active"`
	Links     []LinkState `json:"links"`
	Lat       float64     `json:"lat"`
	Lon       float64     `json:"lon"`
	Switches  int         `json:"switches"`
	Pending   string      `json:"pending,omitempty"`
}

type aircraft struct {
	st      AircraftState
	pol     policy.State
	out     chan *pb.Downlink
	pending map[string]pb.Network
	links   []*pb.LinkSample
	pinned  time.Time
}

type Server struct {
	pb.UnimplementedTelemetryServer
	cfg   Config
	store Store
	log   *slog.Logger
	m     *metrics

	mu   sync.Mutex
	air  map[string]*aircraft
	subs map[chan Event]struct{}
}

type metrics struct {
	reports, switches, storeErrors, acks *prometheus.CounterVec
	connected                            prometheus.Gauge
	decide                               prometheus.Histogram
}

func newMetrics(r prometheus.Registerer) *metrics {
	m := &metrics{
		reports:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "fleetlink_reports_total", Help: "Telemetry reports received."}, []string{}),
		switches:    prometheus.NewCounterVec(prometheus.CounterOpts{Name: "fleetlink_switch_commands_total", Help: "Switch commands sent, by reason."}, []string{"reason"}),
		storeErrors: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "fleetlink_store_errors_total", Help: "Failed store writes."}, []string{"op"}),
		acks:        prometheus.NewCounterVec(prometheus.CounterOpts{Name: "fleetlink_acks_total", Help: "Command acks, by result."}, []string{"result"}),
		connected:   prometheus.NewGauge(prometheus.GaugeOpts{Name: "fleetlink_aircraft_connected", Help: "Aircraft with a live stream."}),
		decide:      prometheus.NewHistogram(prometheus.HistogramOpts{Name: "fleetlink_decision_seconds", Help: "Time to store and decide on one report.", Buckets: prometheus.DefBuckets}),
	}
	r.MustRegister(m.reports, m.switches, m.storeErrors, m.acks, m.connected, m.decide)
	return m
}

func New(cfg Config, st Store, log *slog.Logger, reg prometheus.Registerer) *Server {
	if cfg.AckTimeout == 0 {
		cfg.AckTimeout = 5 * time.Second
	}
	if cfg.PinFor == 0 {
		cfg.PinFor = 2 * time.Minute
	}
	if cfg.Policy.Streak == 0 {
		cfg.Policy = policy.Default
	}
	return &Server{cfg: cfg, store: st, log: log, m: newMetrics(reg), air: map[string]*aircraft{}, subs: map[chan Event]struct{}{}}
}

func newID() string { b := make([]byte, 6); rand.Read(b); return hex.EncodeToString(b) }

// Subscribe returns a channel of events and a cancel func. Slow readers drop events
// rather than block the stream handlers.
func (s *Server) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() { s.mu.Lock(); delete(s.subs, ch); s.mu.Unlock() }
}

func (s *Server) emit(ac, kind, detail string) {
	e := Event{TS: time.Now(), Aircraft: ac, Kind: kind, Detail: detail}
	if err := s.store.SaveEvent(context.Background(), e); err != nil {
		s.m.storeErrors.WithLabelValues("event").Inc()
	}
	s.log.Info("event", "aircraft", ac, "kind", kind, "detail", detail)
	s.mu.Lock()
	for ch := range s.subs {
		select {
		case ch <- e:
		default:
		}
	}
	s.mu.Unlock()
}

// Fleet is a stable snapshot for the UI.
func (s *Server) Fleet() []AircraftState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AircraftState, 0, len(s.air))
	for _, a := range s.air {
		out = append(out, a.st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// certIdentity is the common name of the verified client certificate, when TLS is on.
func certIdentity(ctx context.Context) (string, bool) {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return "", false
	}
	ti, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(ti.State.VerifiedChains) == 0 {
		return "", false
	}
	return ti.State.VerifiedChains[0][0].Subject.CommonName, true
}

func (s *Server) Connect(stream pb.Telemetry_ConnectServer) error {
	ctx := stream.Context()
	id, ok := auth.Subject(ctx)
	if !ok || id == "" {
		return status.Error(codes.Unauthenticated, "no identity")
	}
	if cn, tlsOn := certIdentity(ctx); tlsOn && cn != id {
		return status.Errorf(codes.PermissionDenied, "certificate %q does not match token %q", cn, id)
	}

	s.mu.Lock()
	a, ok := s.air[id]
	if !ok {
		a = &aircraft{st: AircraftState{ID: id}}
		s.air[id] = a
	}
	out := make(chan *pb.Downlink, 8)
	a.out, a.pending = out, map[string]pb.Network{}
	a.st.Connected, a.st.Pending = true, ""
	s.mu.Unlock()
	s.m.connected.Inc()
	s.emit(id, "connected", "")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case d := <-out:
				if err := stream.Send(d); err != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	defer func() {
		s.mu.Lock()
		if a.out == out {
			a.st.Connected, a.out = false, nil
		}
		s.mu.Unlock()
		s.m.connected.Dec()
		s.emit(id, "disconnected", "")
		<-done
	}()

	for {
		msg, err := stream.Recv()
		if err != nil {
			return nil
		}
		switch m := msg.Msg.(type) {
		case *pb.Uplink_Report:
			if m.Report.AircraftId != id {
				return status.Errorf(codes.PermissionDenied, "report for %q on the stream of %q", m.Report.AircraftId, id)
			}
			s.onReport(ctx, a, m.Report)
		case *pb.Uplink_Ack:
			s.onAck(a, id, m.Ack)
		}
	}
}

func (s *Server) onReport(ctx context.Context, a *aircraft, r *pb.Report) {
	start := time.Now()
	s.m.reports.WithLabelValues().Inc()
	if err := s.store.SaveReport(ctx, r); err != nil {
		s.m.storeErrors.WithLabelValues("report").Inc()
		s.log.Error("save report", "err", err)
	}
	s.mu.Lock()
	prevDown := map[string]bool{}
	for _, l := range a.st.Links {
		prevDown[l.Network] = !l.Up
	}
	a.st.LastSeen, a.st.Active, a.st.Lat, a.st.Lon = time.UnixMilli(r.TsUnixMs), r.Active.String(), r.Lat, r.Lon
	// a fresh slice every time: Fleet() hands copies of the state to readers, and they
	// must never see the backing array change underneath them
	a.st.Links = make([]LinkState, 0, len(r.Links))
	for _, l := range r.Links {
		a.st.Links = append(a.st.Links, LinkState{l.Network.String(), l.SnrDb, l.LatencyMs, l.ThroughputMbps, l.Up})
	}
	a.links = r.Links
	var flips []string
	for _, l := range a.st.Links {
		if !l.Up && !prevDown[l.Network] && len(prevDown) > 0 {
			flips = append(flips, l.Network)
		}
	}
	var target pb.Network
	var why string
	// an operator's choice holds for PinFor, except that a dead active link still moves
	pinned := time.Now().Before(a.pinned)
	for _, l := range r.Links {
		if l.Network == r.Active && !l.Up {
			pinned = false
		}
	}
	if len(a.pending) == 0 && !pinned {
		target, why = policy.Decide(s.cfg.Policy, &a.pol, r.Active, r.Links)
	}
	s.mu.Unlock()
	for _, n := range flips {
		s.emit(r.AircraftId, "link_down", n)
	}
	if target != pb.Network_NETWORK_UNSPECIFIED {
		s.sendSwitch(a, r.AircraftId, target, why)
	}
	s.m.decide.Observe(time.Since(start).Seconds())
}

func (s *Server) sendSwitch(a *aircraft, id string, target pb.Network, why string) (string, error) {
	cmd := newID()
	s.mu.Lock()
	if a.out == nil {
		s.mu.Unlock()
		return "", ErrNotConnected
	}
	if len(a.pending) > 0 {
		s.mu.Unlock()
		return "", ErrPending
	}
	out := a.out
	a.pending[cmd] = target
	a.st.Pending = target.String()
	s.mu.Unlock()
	select {
	case out <- &pb.Downlink{Command: &pb.Command{Id: cmd, Action: &pb.Command_Switch{Switch: &pb.SwitchNetwork{Target: target, Reason: why}}}}:
	default:
		s.mu.Lock()
		delete(a.pending, cmd)
		a.st.Pending = ""
		s.mu.Unlock()
		return "", ErrNotConnected
	}
	s.m.switches.WithLabelValues(why).Inc()
	s.emit(id, "switch_requested", target.String()+": "+why)
	time.AfterFunc(s.cfg.AckTimeout, func() {
		s.mu.Lock()
		_, still := a.pending[cmd]
		if still {
			delete(a.pending, cmd)
			a.st.Pending = ""
		}
		s.mu.Unlock()
		if still {
			s.m.acks.WithLabelValues("timeout").Inc()
			s.emit(id, "ack_timeout", target.String())
		}
	})
	return cmd, nil
}

func (s *Server) onAck(a *aircraft, id string, k *pb.Ack) {
	s.mu.Lock()
	target, ok := a.pending[k.CommandId]
	if ok {
		delete(a.pending, k.CommandId)
		a.st.Pending = ""
		if k.Ok {
			a.st.Active, a.st.Switches = target.String(), a.st.Switches+1
		}
	}
	s.mu.Unlock()
	if !ok {
		return // late or unknown ack: the timeout already reported it
	}
	if k.Ok {
		s.m.acks.WithLabelValues("ok").Inc()
		s.emit(id, "switched", target.String())
	} else {
		s.m.acks.WithLabelValues("failed").Inc()
		s.emit(id, "switch_failed", target.String()+": "+k.Detail)
	}
}

// Switch is the operator path: same command, same ack, but the target link must be up.
func (s *Server) Switch(id string, target pb.Network, reason string) (string, error) {
	s.mu.Lock()
	a, ok := s.air[id]
	var up bool
	if ok {
		for _, l := range a.links {
			if l.Network == target && l.Up {
				up = true
			}
		}
	}
	s.mu.Unlock()
	if !ok {
		return "", ErrNotConnected
	}
	if !up {
		return "", ErrLinkDown
	}
	cmd, err := s.sendSwitch(a, id, target, reason)
	if err == nil {
		s.mu.Lock()
		a.pinned = time.Now().Add(s.cfg.PinFor)
		s.mu.Unlock()
	}
	return cmd, err
}

func (s *Server) Store() Store { return s.store }
