// Package edge is the agent that runs on the aircraft. It polls the onboard modem over
// SNMP, streams the readings to the orchestrator over gRPC, and carries out the switch
// commands it gets back by writing the modem's active-network object over SNMP.
package edge

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/gosnmp/gosnmp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
	"github.com/gerardrecinto/fleetlink/internal/snmpsim"
)

var networks = []pb.Network{pb.Network_KA_GEO, pb.Network_KU_GEO, pb.Network_LEO}

type Config struct {
	ID           string
	SNMPHost     string
	SNMPPort     uint16
	Community    string
	Orchestrator string
	Creds        credentials.TransportCredentials
	Token        func() (string, error) // fetched on every (re)connect, tokens expire
	Interval     time.Duration
	Position     func() (lat, lon float64)
	Log          *slog.Logger
}

type Agent struct {
	cfg  Config
	snmp *gosnmp.GoSNMP
}

func New(cfg Config) (*Agent, error) {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Interval == 0 {
		cfg.Interval = time.Second
	}
	g := &gosnmp.GoSNMP{Target: cfg.SNMPHost, Port: cfg.SNMPPort, Community: cfg.Community, Version: gosnmp.Version2c,
		Timeout: 800 * time.Millisecond, Retries: 1}
	if err := g.Connect(); err != nil {
		return nil, err
	}
	return &Agent{cfg: cfg, snmp: g}, nil
}

func (a *Agent) Close() { a.snmp.Conn.Close() }

func toInt(v any) int64 { return gosnmp.ToBigInt(v).Int64() }

// Poll reads every network's link quality and the active network in one SNMP Get.
func (a *Agent) Poll() (*pb.Report, error) {
	oids := []string{snmpsim.OIDActive}
	for n := range networks {
		for f := 1; f <= 4; f++ {
			oids = append(oids, snmpsim.LinkOID(n+1, f))
		}
	}
	res, err := a.snmp.Get(oids)
	if err != nil {
		return nil, err
	}
	if res.Error != gosnmp.NoError || len(res.Variables) != len(oids) {
		return nil, fmt.Errorf("snmp error status %v", res.Error)
	}
	for _, v := range res.Variables {
		if v.Type == gosnmp.NoSuchObject || v.Type == gosnmp.NoSuchInstance {
			return nil, fmt.Errorf("modem has no object %s", v.Name)
		}
	}
	r := &pb.Report{AircraftId: a.cfg.ID, TsUnixMs: time.Now().UnixMilli(), Active: pb.Network(toInt(res.Variables[0].Value))}
	for n := range networks {
		base := 1 + n*4
		r.Links = append(r.Links, &pb.LinkSample{
			Network:        networks[n],
			SnrDb:          float64(toInt(res.Variables[base].Value)) / 10,
			LatencyMs:      float64(toInt(res.Variables[base+1].Value)),
			ThroughputMbps: float64(toInt(res.Variables[base+2].Value)) / 1000,
			Up:             toInt(res.Variables[base+3].Value) == 1,
		})
	}
	if a.cfg.Position != nil {
		r.Lat, r.Lon = a.cfg.Position()
	}
	return r, nil
}

// SetActive writes the modem's active-network object.
func (a *Agent) SetActive(n pb.Network) error {
	res, err := a.snmp.Set([]gosnmp.SnmpPDU{{Name: snmpsim.OIDActive, Type: gosnmp.Integer, Value: int(n)}})
	if err != nil {
		return err
	}
	if res.Error != gosnmp.NoError {
		return fmt.Errorf("modem refused: %v", res.Error)
	}
	return nil
}

// Run keeps one stream up until ctx ends, reconnecting with capped backoff.
func (a *Agent) Run(ctx context.Context) {
	backoff := 200 * time.Millisecond
	for ctx.Err() == nil {
		start := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 5*time.Second {
			backoff = 200 * time.Millisecond // it was healthy for a while
		}
		a.cfg.Log.Warn("stream ended, reconnecting", "aircraft", a.cfg.ID, "err", err, "in", backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		if backoff < 5*time.Second {
			backoff *= 2
		}
	}
}

func (a *Agent) session(ctx context.Context) error {
	tok, err := a.cfg.Token()
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(a.cfg.Orchestrator, grpc.WithTransportCredentials(a.cfg.Creds))
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+tok))
	defer cancel()
	stream, err := pb.NewTelemetryClient(conn).Connect(ctx)
	if err != nil {
		return err
	}

	cmds := make(chan error, 1)
	acks := make(chan *pb.Ack, 4)
	go func() {
		for {
			d, err := stream.Recv()
			if err != nil {
				cmds <- err
				return
			}
			if sw := d.GetCommand().GetSwitch(); sw != nil {
				ack := &pb.Ack{CommandId: d.Command.Id, Ok: true}
				if err := a.SetActive(sw.Target); err != nil {
					ack.Ok, ack.Detail = false, err.Error()
				}
				acks <- ack
			}
		}
	}()

	t := time.NewTicker(a.cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-cmds:
			return err
		case ack := <-acks:
			if err := stream.Send(&pb.Uplink{Msg: &pb.Uplink_Ack{Ack: ack}}); err != nil {
				return err
			}
		case <-t.C:
			r, err := a.Poll()
			if err != nil {
				a.cfg.Log.Warn("snmp poll failed", "aircraft", a.cfg.ID, "err", err)
				continue
			}
			if err := stream.Send(&pb.Uplink{Msg: &pb.Uplink_Report{Report: r}}); err != nil {
				return err
			}
		}
	}
}
