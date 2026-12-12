// Command orchestrator runs the cloud side: gRPC telemetry with mutual TLS and JWT, the REST
// API and event feed, and metrics.
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
	"github.com/gerardrecinto/fleetlink/internal/auth"
	"github.com/gerardrecinto/fleetlink/internal/orchestrator"
	"github.com/gerardrecinto/fleetlink/internal/pki"
	"github.com/gerardrecinto/fleetlink/internal/telemetry"
)

func main() {
	grpcAddr := flag.String("grpc", ":9090", "gRPC listen address")
	httpAddr := flag.String("http", ":8088", "REST listen address")
	tlsDir := flag.String("tls-dir", "", "directory with ca.crt, server.crt, server.key (mutual TLS)")
	insecure := flag.Bool("insecure", false, "serve gRPC without TLS (local development only)")
	jwksFile := flag.String("jwks-file", "", "JWKS of the token issuer")
	devIssuer := flag.Bool("dev-issuer", false, "mint tokens at /dev/token and trust them (demo only, not an OIDC provider)")
	origin := flag.String("cors-origin", "", "allowed browser origin for the REST API")
	flag.Parse()

	log := telemetry.Logger()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdownTrace, err := telemetry.Setup(ctx, "fleetlink-orchestrator")
	if err != nil {
		log.Error("telemetry", "err", err)
		os.Exit(1)
	}
	defer shutdownTrace(context.Background())

	var store orchestrator.Store = &orchestrator.MemStore{}
	if url := os.Getenv("DATABASE_URL"); url != "" {
		pg, err := orchestrator.OpenPG(ctx, url)
		if err != nil {
			log.Error("database", "err", err)
			os.Exit(1)
		}
		store = pg
		log.Info("using postgres")
	} else {
		log.Warn("DATABASE_URL not set, keeping history in memory")
	}
	defer store.Close()

	var iss *auth.Issuer
	var jwks []byte
	switch {
	case *devIssuer:
		iss, _ = auth.NewIssuer()
		jwks = iss.JWKS()
	case *jwksFile != "":
		jwks, err = os.ReadFile(*jwksFile)
		if err != nil {
			log.Error("jwks", "err", err)
			os.Exit(1)
		}
	default:
		log.Error("set -jwks-file or -dev-issuer")
		os.Exit(1)
	}
	ver, err := auth.NewVerifier(jwks)
	if err != nil {
		log.Error("jwks", "err", err)
		os.Exit(1)
	}

	opts := []grpc.ServerOption{grpc.StreamInterceptor(ver.StreamInterceptor()), grpc.StatsHandler(otelgrpc.NewServerHandler())}
	switch {
	case *tlsDir != "":
		cfg, err := serverTLS(*tlsDir)
		if err != nil {
			log.Error("tls", "err", err)
			os.Exit(1)
		}
		opts = append(opts, grpc.Creds(credentials.NewTLS(cfg)))
	case *insecure:
		log.Warn("gRPC without TLS: development only")
	default:
		log.Error("set -tls-dir, or -insecure for local development")
		os.Exit(1)
	}

	reg := prometheus.NewRegistry()
	srv := orchestrator.New(orchestrator.Config{}, store, log, reg)
	g := grpc.NewServer(opts...)
	pb.RegisterTelemetryServer(g, srv)
	l, err := net.Listen("tcp", *grpcAddr)
	if err != nil {
		log.Error("listen", "err", err)
		os.Exit(1)
	}
	go func() {
		log.Info("grpc listening", "addr", *grpcAddr)
		if err := g.Serve(l); err != nil {
			log.Error("grpc", "err", err)
		}
	}()

	h := srv.Handler(ver, reg, jwks, *origin)
	if *devIssuer {
		h = devToken(iss, h, *origin)
	}
	hs := &http.Server{Addr: *httpAddr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Info("http listening", "addr", *httpAddr)
		if err := hs.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("shutting down")
	g.GracefulStop()
	sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
	defer c()
	hs.Shutdown(sctx)
}

func serverTLS(dir string) (*tls.Config, error) {
	var files [3][]byte
	for i, n := range []string{"server.crt", "server.key", "ca.crt"} {
		b, err := os.ReadFile(dir + "/" + n)
		if err != nil {
			return nil, err // say which file, instead of failing later with "no PEM data"
		}
		files[i] = b
	}
	return pki.ServerTLS(files[0], files[1], files[2])
}

// devToken mounts POST /dev/token?sub=N101&roles=operator. It is a stand-in for an OIDC
// provider so the demo is self-contained; the flag name says so.
func devToken(iss *auth.Issuer, next http.Handler, origin string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /dev/token", func(w http.ResponseWriter, r *http.Request) {
		sub := r.URL.Query().Get("sub")
		if sub == "" {
			http.Error(w, "sub required", 400)
			return
		}
		var roles []string
		if rs := r.URL.Query().Get("roles"); rs != "" {
			roles = strings.Split(rs, ",")
		}
		t, _ := iss.Sign(sub, roles, 10*time.Minute)
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		w.Write([]byte(t))
	})
	mux.Handle("/", next)
	return mux
}
