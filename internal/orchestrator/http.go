package orchestrator

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
	"github.com/gerardrecinto/fleetlink/internal/auth"
)

// Handler serves the REST API, the event feed and metrics. Reads are open to anyone who
// can reach the service (put it behind the ingress); commands need the operator role.
func (s *Server) Handler(v *auth.Verifier, reg prometheus.Gatherer, jwks []byte, origin string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	if jwks != nil {
		mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(jwks)
		})
	}
	mux.HandleFunc("GET /api/fleet", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, s.Fleet()) })
	mux.HandleFunc("GET /api/availability", func(w http.ResponseWriter, r *http.Request) {
		mins := 60
		fmt.Sscanf(r.URL.Query().Get("minutes"), "%d", &mins)
		rows, err := s.store.Availability(r.Context(), time.Now().Add(-time.Duration(mins)*time.Minute))
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "store unavailable"})
			return
		}
		writeJSON(w, 200, rows)
	})
	mux.HandleFunc("POST /api/aircraft/{id}/switch", func(w http.ResponseWriter, r *http.Request) {
		c, err := v.Verify(auth.BearerFromHeader(r.Header.Get("Authorization")))
		if err != nil {
			writeJSON(w, 401, map[string]string{"error": "invalid token"})
			return
		}
		if !c.HasRole("operator") {
			writeJSON(w, 403, map[string]string{"error": "operator role required"})
			return
		}
		var body struct{ Network string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": "bad body"})
			return
		}
		n, ok := pb.Network_value[strings.ToUpper(body.Network)]
		if !ok || n == 0 {
			writeJSON(w, 400, map[string]string{"error": "network must be KA_GEO, KU_GEO or LEO"})
			return
		}
		id, err := s.Switch(r.PathValue("id"), pb.Network(n), "operator "+c.Subject)
		switch err {
		case nil:
			writeJSON(w, 202, map[string]string{"command_id": id})
		case ErrNotConnected:
			writeJSON(w, 404, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, 409, map[string]string{"error": err.Error()})
		}
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		ch, cancel := s.Subscribe()
		defer cancel()
		fmt.Fprint(w, ": ok\n\n")
		fl.Flush()
		for {
			select {
			case e := <-ch:
				b, _ := json.Marshal(e)
				fmt.Fprintf(w, "data: %s\n\n", b)
				fl.Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	return cors(origin, mux)
}

func cors(origin string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
