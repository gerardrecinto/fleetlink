# fleetlink

**Live site: https://gerardrecinto.github.io/fleetlink/**

Command and control for a fleet of aircraft that can use more than one satellite network. Each aircraft's edge agent reads its modem over SNMP and streams link quality to a Go orchestrator over mutual TLS. A policy picks between Ka, Ku and LEO without flapping, and the switch goes back down the same stream and is written to the modem with an SNMP SET. A React console shows the fleet, a Spring Boot service reports on history in Postgres, and a Helm chart runs the lot on k3s.

The radios are simulated: link quality comes from a seeded model. Everything around them runs for real.

```
modem (SNMPv2c) -> edge agent (Go) -> gRPC stream, mTLS + JWT -> orchestrator (Go) -> Postgres
                                                                     |                    |
                                                         REST + SSE  v                    v
                                                      console (React/TS)        reports (Spring Boot)
```

## Run it

```
git clone https://github.com/gerardrecinto/fleetlink && cd fleetlink
docker compose up --build
open "http://localhost:5173/?api=http://localhost:8088&control=http://localhost:9091"
```

Pick an aircraft and press "Simulate Ka rain fade": its Ka link drops, the policy moves it to LEO or Ku, and the event feed shows the switch and the modem's acknowledgement. Reports are at `http://localhost:8089/reports/availability`.

Without Docker: `go test -race ./...` and `cd web && npm ci && npm test`. On Kubernetes: `helm install fleetlink deploy/helm/fleetlink -n fl --create-namespace` or `skaffold dev`.

## What is in it

| Piece | Where | Notes |
|---|---|---|
| Orchestrator | `internal/orchestrator`, `cmd/orchestrator` | One stream per aircraft, a writer goroutine, mutex-guarded state, command acks with a timeout, REST, SSE, Prometheus metrics |
| Policy | `internal/policy` | A down link is never chosen; a challenger must lead by a margin for several reports; a dead active link switches at once |
| Edge agent | `internal/edge` | SNMP Get and Set with `gosnmp`, reconnect with capped backoff, fresh token on every connect |
| SNMP agent | `internal/snmpsim` | SNMPv2c over UDP with a hand-written BER codec, checked against `gosnmp` and fuzzed |
| Auth | `internal/auth`, `internal/pki` | RS256 JWT with audience and expiry; client certificate must match the token subject and every report |
| Telemetry | `internal/telemetry` | OpenTelemetry spans through otelgrpc, JSON logs with trace ids |
| Console | `web/` | React and TypeScript, typed model with tests, live mode and replay mode |
| Reports | `reports/` | Spring Boot, read-only availability, switch and latency reports, tested against Postgres |
| Deploy | `deploy/helm`, `skaffold.yaml`, `compose.yaml` | Restricted pod security, default-deny network policy, generated mTLS secret |
| Security CI | `.github/workflows/security.yml` | CodeQL, govulncheck, Trivy, gitleaks, SBOM, keyless Cosign signature, build provenance, ZAP scan from `docs/openapi.yaml` |

## Decisions

- **A bidirectional gRPC stream per aircraft.** Commands go down the stream the aircraft already opened, so the aircraft never needs an inbound port. Cost: the orchestrator holds state per connection, so there is one replica and in-memory fleet state. With more replicas, route each aircraft to one by id and rebuild state from Postgres.
- **Hysteresis in the policy.** A link has to lead by 8 points for 3 reports before the aircraft leaves its network. Cost: a few seconds of staying on a worse link. A dead link bypasses it.
- **An operator's choice holds for two minutes** unless the active link dies. Without that the policy undid manual switches within seconds.
- **Spring Boot reads, Go writes.** The reports service has no write path, so a bug there cannot damage telemetry. Cost: two codebases share a table definition.
- **Hand-written SNMP agent, not a library.** The edge side uses `gosnmp`, an independent implementation, so passing tests mean the agent speaks real SNMPv2c. The agent handles only Get and Set and is fuzzed.

## What this does not do

No radios, no real modem MIB, no real antennas. The token issuer is a development stand-in for an OIDC provider, and the certificates come from a throwaway CA. The orchestrator runs as one replica. No Secret-clearance work.

MIT licensed.
