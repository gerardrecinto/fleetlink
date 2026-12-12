// Package sim is the fleet simulator: aircraft flying routes, and for each one a modem
// (an SNMP agent) whose link values follow a simple weather and coverage model. It is a
// model for exercising the platform, not an RF simulation.
package sim

import (
	"fmt"
	"math"
	"math/rand"
	"sync"
	"time"

	"github.com/gerardrecinto/fleetlink/internal/snmpsim"
)

type route struct{ fromLat, fromLon, toLat, toLon float64 }

var routes = []route{
	{32.7, -117.2, 40.6, -73.8}, // San Diego to New York
	{51.5, -0.5, 25.8, -80.3},   // London to Miami
	{35.5, 139.8, 37.6, -122.4}, // Tokyo to San Francisco
	{-33.9, 151.2, 1.4, 103.9},  // Sydney to Singapore
	{25.2, 55.4, 48.4, 2.5},     // Dubai to Paris
	{-23.4, -46.5, 38.7, -9.1},  // Sao Paulo to Lisbon
	{47.4, 8.5, 39.9, 116.4},    // Zurich to Beijing
	{33.6, -84.4, 52.3, 4.8},    // Atlanta to Amsterdam
}

type Aircraft struct {
	ID    string
	Modem *snmpsim.Agent
	route route
	phase float64 // where on the route, 0..1
	speed float64 // fraction of the route per simulated second
	seed  int64

	mu       sync.Mutex
	rainTill float64 // simulated seconds until the Ka fade ends
}

type World struct {
	Aircraft []*Aircraft
	t        float64
	rng      *rand.Rand
}

// New builds n aircraft with their modems listening on free local ports.
func New(n int, seed int64) (*World, error) {
	w := &World{rng: rand.New(rand.NewSource(seed))}
	for i := 0; i < n; i++ {
		m, err := snmpsim.New("127.0.0.1:0", "public", "simulated modem")
		if err != nil {
			return nil, err
		}
		r := routes[i%len(routes)]
		a := &Aircraft{ID: aircraftID(i), Modem: m, route: r, phase: w.rng.Float64() * 0.6, speed: 1.0 / 7200, seed: seed + int64(i)}
		m.Put(snmpsim.OIDActive, 1)
		m.OnSet(func(_ string, v int64) error {
			if v < 1 || v > 3 {
				return errBadNetwork
			}
			return nil
		})
		w.Aircraft = append(w.Aircraft, a)
	}
	return w, nil
}

type simError string

func (e simError) Error() string { return string(e) }

const errBadNetwork = simError("no such network")

func aircraftID(i int) string { return fmt.Sprintf("N1%02d", i+1) }

func (w *World) Close() {
	for _, a := range w.Aircraft {
		a.Modem.Close()
	}
}

// Position is a straight line between the endpoints, good enough for a map.
func (a *Aircraft) Position() (lat, lon float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.route.fromLat + (a.route.toLat-a.route.fromLat)*a.phase, a.route.fromLon + (a.route.toLon-a.route.fromLon)*a.phase
}

// FadeKa starts a rain fade on the Ka link for the given simulated seconds.
func (a *Aircraft) FadeKa(seconds float64) { a.mu.Lock(); a.rainTill = seconds; a.mu.Unlock() }

// Step advances simulated time by dt seconds and rewrites every aircraft's modem values.
func (w *World) Step(dt float64) {
	w.t += dt
	for i, a := range w.Aircraft {
		a.mu.Lock()
		a.phase = math.Mod(a.phase+a.speed*dt*20, 1) // x20 so a demo shows movement
		if a.rainTill > 0 {
			a.rainTill = math.Max(0, a.rainTill-dt)
		}
		fade := a.rainTill > 0
		lat, lon := a.route.fromLat+(a.route.toLat-a.route.fromLat)*a.phase, a.route.fromLon+(a.route.toLon-a.route.fromLon)*a.phase
		a.mu.Unlock()
		a.update(w.t+float64(i)*37, fade, lat, lon)
	}
}

// update writes the three links. Ka: high throughput, drops hard in a rain fade. Ku:
// steadier, lower throughput. LEO: low latency and high throughput, with short handoff
// gaps every so often, and poor at high latitudes where the model has no coverage.
func (a *Aircraft) update(t float64, fade bool, lat, lon float64) {
	wob := func(period, amp float64) float64 { return amp * math.Sin(t/period+float64(a.seed)) }
	kaUp, kuUp, leoUp := true, true, true
	kaSNR := 13 + wob(45, 1.2)
	if fade {
		kaSNR, kaUp = 1.5, false
	}
	kuSNR := 10.5 + wob(70, 0.8)
	leoSNR := 15 + wob(25, 1.5)
	if math.Mod(t, 240) < 6 { // handoff between satellites
		leoUp = false
	}
	if math.Abs(lat) > 68 {
		leoUp = false
	}
	put := func(n int, snr, lat, tput float64, up bool) {
		state := int64(1)
		if !up {
			state, snr = 2, 0
		}
		a.Modem.Put(snmpsim.LinkOID(n, 1), int64(snr*10))
		a.Modem.Put(snmpsim.LinkOID(n, 2), int64(lat))
		a.Modem.Put(snmpsim.LinkOID(n, 3), int64(tput))
		a.Modem.Put(snmpsim.LinkOID(n, 4), state)
	}
	put(1, kaSNR, 590+wob(30, 25), 70000+wob(60, 8000), kaUp)
	put(2, kuSNR, 610+wob(33, 25), 38000+wob(50, 4000), kuUp)
	put(3, leoSNR, 42+wob(20, 8), 130000+wob(40, 15000), leoUp)
	_ = time.Second
}
