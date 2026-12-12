package orchestrator_test

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
	"github.com/gerardrecinto/fleetlink/internal/auth"
	"github.com/gerardrecinto/fleetlink/internal/edge"
	"github.com/gerardrecinto/fleetlink/internal/orchestrator"
	"github.com/gerardrecinto/fleetlink/internal/pki"
	"github.com/gerardrecinto/fleetlink/internal/snmpsim"
)

type rig struct {
	srv    *orchestrator.Server
	store  *orchestrator.MemStore
	addr   string
	ca     *pki.CA
	iss    *auth.Issuer
	ver    *auth.Verifier
	reg    *prometheus.Registry
	srvTLS *tls.Config
	spans  *tracetest.InMemoryExporter
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ca, _ := pki.NewCA()
	sc, sk, _ := ca.Issue("orchestrator", true, "127.0.0.1", "localhost")
	srvTLS, err := pki.ServerTLS(sc, sk, ca.PEM)
	if err != nil {
		t.Fatal(err)
	}
	iss, _ := auth.NewIssuer()
	ver, _ := auth.NewVerifier(iss.JWKS())
	st := &orchestrator.MemStore{}
	reg := prometheus.NewRegistry()
	srv := orchestrator.New(orchestrator.Config{AckTimeout: 300 * time.Millisecond}, st, slog.New(slog.NewTextHandler(io.Discard, nil)), reg)
	spans := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))
	g := grpc.NewServer(grpc.Creds(credentials.NewTLS(srvTLS)), grpc.StreamInterceptor(ver.StreamInterceptor()),
		grpc.StatsHandler(otelgrpc.NewServerHandler(otelgrpc.WithTracerProvider(tp))))
	pb.RegisterTelemetryServer(g, srv)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	go g.Serve(l)
	t.Cleanup(g.Stop)
	return &rig{srv, st, l.Addr().String(), ca, iss, ver, reg, srvTLS, spans}
}

type modem struct {
	a *snmpsim.Agent
}

// newModem starts a simulated modem with the given link state.
func newModem(t *testing.T, active int64, up [3]bool) *modem {
	a, err := snmpsim.New("127.0.0.1:0", "public", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	a.OnSet(func(_ string, v int64) error {
		if v < 1 || v > 3 {
			return io.ErrUnexpectedEOF
		}
		return nil
	})
	a.Put(snmpsim.OIDActive, active)
	m := &modem{a}
	for n := 1; n <= 3; n++ {
		m.set(n, up[n-1])
	}
	return m
}

func (m *modem) set(network int, up bool) {
	snr, lat, tput, state := int64(120), int64(600), int64(60000), int64(1)
	if network == 3 {
		snr, lat, tput = 150, 40, 120000
	}
	if !up {
		snr, state = 0, 2
	}
	m.a.Put(snmpsim.LinkOID(network, 1), snr)
	m.a.Put(snmpsim.LinkOID(network, 2), lat)
	m.a.Put(snmpsim.LinkOID(network, 3), tput)
	m.a.Put(snmpsim.LinkOID(network, 4), state)
}

func (r *rig) agent(t *testing.T, id, certID string, m *modem, token func() (string, error)) *edge.Agent {
	t.Helper()
	cc, ck, _ := r.ca.Issue(certID, false)
	ctls, _ := pki.ClientTLS(cc, ck, r.ca.PEM, "127.0.0.1")
	if token == nil {
		token = func() (string, error) { return r.iss.Sign(id, nil, time.Minute) }
	}
	a, err := edge.New(edge.Config{ID: id, SNMPHost: "127.0.0.1", SNMPPort: uint16(m.a.Addr().Port), Community: "public",
		Orchestrator: r.addr, Creds: credentials.NewTLS(ctls), Token: token, Interval: 50 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if f() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func state(r *rig, id string) (orchestrator.AircraftState, bool) {
	for _, a := range r.srv.Fleet() {
		if a.ID == id {
			return a, true
		}
	}
	return orchestrator.AircraftState{}, false
}

func TestReportsReachFleetAndStore(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 1, [3]bool{true, true, true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.agent(t, "N101", "N101", m, nil).Run(ctx)
	waitFor(t, "aircraft online", func() bool { s, ok := state(r, "N101"); return ok && s.Connected && len(s.Links) == 3 })
	s, _ := state(r, "N101")
	if s.Active != "KA_GEO" || s.Links[2].Network != "LEO" || s.Links[2].LatencyMs != 40 || s.Links[0].SnrDb != 12 {
		t.Fatalf("%+v", s)
	}
	waitFor(t, "stored", func() bool {
		rows, _ := r.store.Availability(context.Background(), time.Now().Add(-time.Minute))
		return len(rows) == 3
	})
}

func TestLinkDownTriggersSwitchOverSNMP(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 1, [3]bool{true, true, true}) // on Ka, LEO is better but needs a streak
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.agent(t, "N101", "N101", m, nil).Run(ctx)
	waitFor(t, "online", func() bool { s, ok := state(r, "N101"); return ok && s.Connected && len(s.Links) == 3 })
	m.set(1, false) // Ka drops: switch must be immediate
	waitFor(t, "modem switched by SNMP SET", func() bool { return m.a.Value(snmpsim.OIDActive) == 3 })
	waitFor(t, "ack recorded", func() bool { s, _ := state(r, "N101"); return s.Active == "LEO" && s.Switches == 1 && s.Pending == "" })
	kinds := ""
	for _, e := range r.store.EventList() {
		kinds += e.Kind + ","
	}
	for _, want := range []string{"connected", "link_down", "switch_requested", "switched"} {
		if !strings.Contains(kinds, want) {
			t.Fatalf("missing event %q in %s", want, kinds)
		}
	}
}

func TestBetterLinkNeedsAStreakNotOneReport(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 1, [3]bool{true, true, true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.agent(t, "N101", "N101", m, nil).Run(ctx)
	// LEO (150 dB x10, 120 Mbps, 40 ms) beats Ka by far, so after a few reports it switches
	waitFor(t, "switch after streak", func() bool { return m.a.Value(snmpsim.OIDActive) == 3 })
	for _, e := range r.store.EventList() {
		if e.Kind == "switch_requested" && !strings.Contains(e.Detail, "several reports") {
			t.Fatalf("wrong reason: %s", e.Detail)
		}
	}
}

func TestModemRefusalIsReportedNotSwallowed(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 1, [3]bool{true, true, true})
	m.a.OnSet(func(string, int64) error { return io.ErrUnexpectedEOF })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.agent(t, "N101", "N101", m, nil).Run(ctx)
	waitFor(t, "failure event", func() bool {
		for _, e := range r.store.EventList() {
			if e.Kind == "switch_failed" {
				return true
			}
		}
		return false
	})
	if s, _ := state(r, "N101"); s.Active == "LEO" {
		t.Fatal("state claims a switch the modem refused")
	}
}

func TestCertificateMustMatchToken(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 1, [3]bool{true, true, true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// certificate says N999, token says N101
	go r.agent(t, "N101", "N999", m, nil).Run(ctx)
	time.Sleep(600 * time.Millisecond)
	if _, ok := state(r, "N101"); ok && r.store.ReportCount() > 0 {
		t.Fatal("stream accepted a certificate that does not match the token")
	}
}

func TestExpiredTokenRefused(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 1, [3]bool{true, true, true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.agent(t, "N101", "N101", m, func() (string, error) { return r.iss.Sign("N101", nil, -time.Minute) }).Run(ctx)
	time.Sleep(600 * time.Millisecond)
	if r.store.ReportCount() > 0 {
		t.Fatal("expired token accepted")
	}
}

func TestNoClientCertificateRefused(t *testing.T) {
	r := newRig(t)
	cc, err := grpc.NewClient(r.addr, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{InsecureSkipVerify: true})))
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s, err := pb.NewTelemetryClient(cc).Connect(ctx)
	if err == nil {
		_, err = s.Recv() // TLS 1.3 reports the rejected handshake on first use
	}
	if err == nil {
		t.Fatal("connected without a client certificate")
	}
}

func TestOperatorSwitchNeedsRoleAndUpLink(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 3, [3]bool{true, true, true}) // on LEO already, nothing better, stays put
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.agent(t, "N101", "N101", m, nil).Run(ctx)
	waitFor(t, "online", func() bool { s, ok := state(r, "N101"); return ok && len(s.Links) == 3 })

	h := httptest.NewServer(r.srv.Handler(r.ver, r.reg, r.iss.JWKS(), ""))
	defer h.Close()
	post := func(tok, id, body string) int {
		req, _ := http.NewRequest("POST", h.URL+"/api/aircraft/"+id+"/switch", strings.NewReader(body))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	viewer, _ := r.iss.Sign("bob", []string{"viewer"}, time.Minute)
	op, _ := r.iss.Sign("alice", []string{"operator"}, time.Minute)
	if c := post("", "N101", `{"network":"KU_GEO"}`); c != 401 {
		t.Fatalf("no token: %d", c)
	}
	if c := post(viewer, "N101", `{"network":"KU_GEO"}`); c != 403 {
		t.Fatalf("viewer: %d", c)
	}
	if c := post(op, "N101", `{"network":"NOPE"}`); c != 400 {
		t.Fatalf("bad network: %d", c)
	}
	if c := post(op, "N404", `{"network":"KU_GEO"}`); c != 404 {
		t.Fatalf("unknown aircraft: %d", c)
	}
	m.set(2, false)
	waitFor(t, "ku down seen", func() bool { s, _ := state(r, "N101"); return !s.Links[1].Up })
	if c := post(op, "N101", `{"network":"KU_GEO"}`); c != 409 {
		t.Fatalf("down link: %d", c)
	}
	m.set(2, true)
	waitFor(t, "ku up seen", func() bool { s, _ := state(r, "N101"); return s.Links[1].Up })
	if c := post(op, "N101", `{"network":"KU_GEO"}`); c != 202 {
		t.Fatalf("operator switch: %d", c)
	}
	waitFor(t, "operator switch applied", func() bool { return m.a.Value(snmpsim.OIDActive) == 2 })
}

func TestMetricsExposed(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 3, [3]bool{true, true, true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.agent(t, "N101", "N101", m, nil).Run(ctx)
	waitFor(t, "reports", func() bool { s, ok := state(r, "N101"); return ok && len(s.Links) == 3 })
	h := httptest.NewServer(r.srv.Handler(r.ver, r.reg, nil, ""))
	defer h.Close()
	resp, _ := http.Get(h.URL + "/metrics")
	b, _ := io.ReadAll(resp.Body)
	for _, want := range []string{"fleetlink_reports_total", "fleetlink_aircraft_connected 1", "fleetlink_decision_seconds_bucket"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("metrics missing %q", want)
		}
	}
}

func TestStreamIsTraced(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 3, [3]bool{true, true, true})
	ctx, cancel := context.WithCancel(context.Background())
	go r.agent(t, "N101", "N101", m, nil).Run(ctx)
	waitFor(t, "online", func() bool { s, ok := state(r, "N101"); return ok && len(s.Links) == 3 })
	cancel() // closing the stream ends its span
	waitFor(t, "span exported", func() bool {
		for _, sp := range r.spans.GetSpans() {
			if sp.Name == "fleetlink.v1.Telemetry/Connect" {
				return true
			}
		}
		return false
	})
}

func TestOperatorChoiceHoldsAgainstPolicyUntilLinkDies(t *testing.T) {
	r := newRig(t)
	m := newModem(t, 1, [3]bool{true, true, true}) // policy would move this to LEO after a streak
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.agent(t, "N101", "N101", m, nil).Run(ctx)
	waitFor(t, "online", func() bool { s, ok := state(r, "N101"); return ok && len(s.Links) == 3 })
	// pin to Ku before the policy streak completes
	if _, err := r.srv.Switch("N101", pb.Network_KU_GEO, "operator test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "ku active", func() bool { return m.a.Value(snmpsim.OIDActive) == 2 })
	time.Sleep(700 * time.Millisecond) // many reports, far more than the streak
	if m.a.Value(snmpsim.OIDActive) != 2 {
		t.Fatal("policy overrode the operator's choice")
	}
	m.set(2, false) // the pinned link dies: safety wins
	waitFor(t, "moved off the dead link", func() bool { return m.a.Value(snmpsim.OIDActive) != 2 })
}
