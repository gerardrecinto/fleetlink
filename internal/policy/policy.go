// Package policy picks which satellite network an aircraft should use.
//
// Rules: a down link is never chosen. Among up links the best score wins, but the
// aircraft only leaves its active network when a better one has been better by a
// margin for several reports in a row, so a noisy link does not flap. If the active
// link goes down the switch is immediate.
package policy

import (
	pb "github.com/gerardrecinto/fleetlink/gen/fleetlinkv1"
)

type Config struct {
	Margin float64 // score a challenger must beat the active link by
	Streak int     // consecutive reports the challenger must lead
}

var Default = Config{Margin: 8, Streak: 3}

// Score is higher for a better link: signal and throughput help, latency hurts.
func Score(l *pb.LinkSample) float64 {
	if !l.Up {
		return -1
	}
	return l.SnrDb*2 + l.ThroughputMbps/4 - l.LatencyMs/20
}

// State is the per-aircraft memory the decision needs.
type State struct {
	Challenger pb.Network
	Lead       int
}

// Decide returns the network to switch to, or NETWORK_UNSPECIFIED to stay put, and a
// reason. It updates st.
func Decide(c Config, st *State, active pb.Network, links []*pb.LinkSample) (pb.Network, string) {
	var best *pb.LinkSample
	var act *pb.LinkSample
	for _, l := range links {
		if l.Network == active {
			act = l
		}
		if l.Up && (best == nil || Score(l) > Score(best)) {
			best = l
		}
	}
	if best == nil {
		return pb.Network_NETWORK_UNSPECIFIED, "" // nothing is up; nothing to switch to
	}
	if act == nil || !act.Up {
		*st = State{}
		return best.Network, "active link down"
	}
	if best.Network == active || Score(best) < Score(act)+c.Margin {
		*st = State{}
		return pb.Network_NETWORK_UNSPECIFIED, ""
	}
	if st.Challenger != best.Network {
		*st = State{Challenger: best.Network, Lead: 1}
	} else {
		st.Lead++
	}
	if st.Lead >= c.Streak {
		*st = State{}
		return best.Network, "better link for several reports"
	}
	return pb.Network_NETWORK_UNSPECIFIED, ""
}
