package orchestrator_test

import (
	"context"
	"os"
	"testing"
	"time"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
	"github.com/gerardrecinto/fleetlink/internal/orchestrator"
)

// Runs against a real PostgreSQL when DATABASE_URL is set (CI starts one); skipped otherwise.
func TestPostgresStoreRoundTrip(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := orchestrator.OpenPG(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id := "T" + time.Now().Format("150405.000")
	now := time.Now()
	for i := 0; i < 4; i++ {
		up := i != 3 // the last sample has Ka down
		err := st.SaveReport(ctx, &pb.Report{AircraftId: id, TsUnixMs: now.UnixMilli(), Active: pb.Network_KA_GEO, Links: []*pb.LinkSample{
			{Network: pb.Network_KA_GEO, Up: up, SnrDb: 12}, {Network: pb.Network_LEO, Up: true, SnrDb: 15},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveEvent(ctx, orchestrator.Event{TS: now, Aircraft: id, Kind: "x", Detail: "y"}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.Availability(ctx, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]orchestrator.Availability{}
	for _, r := range rows {
		if r.Aircraft == id {
			got[r.Network] = r
		}
	}
	if got["KA_GEO"].Samples != 4 || got["KA_GEO"].UpPct != 75 || got["LEO"].UpPct != 100 {
		t.Fatalf("%+v", got)
	}
}
