package policy

import (
	"testing"

	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
)

func links(ka, ku, leo float64, kaUp, kuUp, leoUp bool) []*pb.LinkSample {
	return []*pb.LinkSample{
		{Network: pb.Network_KA_GEO, SnrDb: ka, LatencyMs: 600, ThroughputMbps: 80, Up: kaUp},
		{Network: pb.Network_KU_GEO, SnrDb: ku, LatencyMs: 600, ThroughputMbps: 40, Up: kuUp},
		{Network: pb.Network_LEO, SnrDb: leo, LatencyMs: 40, ThroughputMbps: 150, Up: leoUp},
	}
}

func TestStaysOnActiveWhenNothingBetter(t *testing.T) {
	var st State
	got, _ := Decide(Default, &st, pb.Network_LEO, links(10, 8, 14, true, true, true))
	if got != pb.Network_NETWORK_UNSPECIFIED {
		t.Fatalf("switched to %v", got)
	}
}

func TestDownActiveLinkSwitchesImmediately(t *testing.T) {
	var st State
	got, why := Decide(Default, &st, pb.Network_KA_GEO, links(0, 9, 12, false, true, true))
	if got != pb.Network_LEO || why != "active link down" {
		t.Fatalf("got %v %q", got, why)
	}
}

func TestChallengerNeedsAStreak(t *testing.T) {
	var st State
	l := links(8, 7, 20, true, true, true) // LEO clearly better than Ka
	for i := 1; i < Default.Streak; i++ {
		if got, _ := Decide(Default, &st, pb.Network_KA_GEO, l); got != pb.Network_NETWORK_UNSPECIFIED {
			t.Fatalf("switched after %d reports", i)
		}
	}
	if got, _ := Decide(Default, &st, pb.Network_KA_GEO, l); got != pb.Network_LEO {
		t.Fatalf("did not switch after a full streak: %v", got)
	}
}

func TestNoFlapOnOneGoodReport(t *testing.T) {
	var st State
	Decide(Default, &st, pb.Network_KA_GEO, links(8, 7, 20, true, true, true))
	Decide(Default, &st, pb.Network_KA_GEO, links(12, 7, 10, true, true, false)) // lead gone, streak resets
	if st.Lead != 0 {
		t.Fatalf("streak should reset, lead=%d", st.Lead)
	}
}

func TestNothingUpNoSwitch(t *testing.T) {
	var st State
	if got, _ := Decide(Default, &st, pb.Network_KA_GEO, links(0, 0, 0, false, false, false)); got != pb.Network_NETWORK_UNSPECIFIED {
		t.Fatalf("got %v", got)
	}
}

func TestChallengerChangeRestartsStreak(t *testing.T) {
	var st State
	Decide(Default, &st, pb.Network_KA_GEO, links(5, 20, 4, true, true, false)) // LEO down, Ku leads
	Decide(Default, &st, pb.Network_KA_GEO, links(5, 4, 22, true, true, true))  // now LEO leads
	if st.Challenger != pb.Network_LEO || st.Lead != 1 {
		t.Fatalf("%+v", st)
	}
}
