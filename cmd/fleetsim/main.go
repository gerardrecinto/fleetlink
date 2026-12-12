// Command fleetsim flies a simulated fleet: one modem and one edge agent per aircraft,
// all talking to the orchestrator over mutual TLS with a JWT each.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"google.golang.org/grpc/credentials"

	"github.com/gerardrecinto/fleetlink/internal/edge"
	"github.com/gerardrecinto/fleetlink/internal/pki"
	"github.com/gerardrecinto/fleetlink/internal/sim"
	"github.com/gerardrecinto/fleetlink/internal/telemetry"
)

func main() {
	orch := flag.String("orchestrator", "localhost:9090", "orchestrator gRPC address")
	n := flag.Int("n", 8, "aircraft")
	tlsDir := flag.String("tls-dir", "certs", "ca.crt plus <id>.crt and <id>.key per aircraft")
	serverName := flag.String("server-name", "localhost", "name in the orchestrator certificate")
	tokenURL := flag.String("token-url", "http://localhost:8088/dev/token", "dev token endpoint")
	interval := flag.Duration("interval", time.Second, "poll and simulation step")
	control := flag.String("control", ":9091", "fault injection endpoint, demo only")
	origin := flag.String("cors-origin", "", "browser origin allowed to call the control endpoint")
	flag.Parse()

	log := telemetry.Logger()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	w, err := sim.New(*n, 1)
	if err != nil {
		log.Error("sim", "err", err)
		os.Exit(1)
	}
	defer w.Close()
	ca, err := os.ReadFile(*tlsDir + "/ca.crt")
	if err != nil {
		log.Error("ca certificate", "err", err)
		os.Exit(1)
	}

	for _, a := range w.Aircraft {
		a := a
		crt, err1 := os.ReadFile(fmt.Sprintf("%s/%s.crt", *tlsDir, a.ID))
		key, err2 := os.ReadFile(fmt.Sprintf("%s/%s.key", *tlsDir, a.ID))
		if err1 != nil || err2 != nil {
			log.Error("client certificate", "aircraft", a.ID, "err", errors.Join(err1, err2))
			os.Exit(1)
		}
		ctls, err := pki.ClientTLS(crt, key, ca, *serverName)
		if err != nil {
			log.Error("client tls", "aircraft", a.ID, "err", err)
			os.Exit(1)
		}
		ag, err := edge.New(edge.Config{ID: a.ID, SNMPHost: "127.0.0.1", SNMPPort: uint16(a.Modem.Addr().Port), Community: "public",
			Orchestrator: *orch, Creds: credentials.NewTLS(ctls), Interval: *interval, Position: a.Position, Log: log,
			Token: func() (string, error) { return fetchToken(*tokenURL, a.ID) }})
		if err != nil {
			log.Error("edge", "err", err)
			os.Exit(1)
		}
		defer ag.Close()
		go ag.Run(ctx)
	}

	go func() {
		t := time.NewTicker(*interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				w.Step(1)
			case <-ctx.Done():
				return
			}
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("POST /fade", func(rw http.ResponseWriter, r *http.Request) {
		if *origin != "" {
			rw.Header().Set("Access-Control-Allow-Origin", *origin)
		}
		secs, _ := strconv.ParseFloat(r.URL.Query().Get("seconds"), 64)
		if secs <= 0 || secs > 600 {
			secs = 30
		}
		for _, a := range w.Aircraft {
			if a.ID == r.URL.Query().Get("aircraft") {
				a.FadeKa(secs)
				fmt.Fprintf(rw, "rain fade on %s for %.0f s\n", a.ID, secs)
				return
			}
		}
		http.Error(rw, "unknown aircraft", 404)
	})
	mux.HandleFunc("OPTIONS /fade", func(rw http.ResponseWriter, r *http.Request) {
		if *origin != "" {
			rw.Header().Set("Access-Control-Allow-Origin", *origin)
		}
		rw.WriteHeader(204)
	})
	srv := &http.Server{Addr: *control, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("control endpoint", "err", err)
		}
	}()
	log.Info("fleet flying", "aircraft", *n)
	<-ctx.Done()
	srv.Close()
}

func fetchToken(url, sub string) (string, error) {
	resp, err := http.Post(url+"?sub="+sub, "text/plain", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		return "", fmt.Errorf("token endpoint: %d %v", resp.StatusCode, err)
	}
	return string(b), nil
}
