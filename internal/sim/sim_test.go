package sim

import (
	"testing"

	"github.com/gerardrecinto/fleetlink/internal/snmpsim"
)

func TestFadeTakesKaDownAndRecovers(t *testing.T) {
	w, err := New(2, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Step(1)
	a := w.Aircraft[0]
	if a.Modem.Value(snmpsim.LinkOID(1, 4)) != 1 {
		t.Fatal("Ka should start up")
	}
	a.FadeKa(5)
	w.Step(1)
	if a.Modem.Value(snmpsim.LinkOID(1, 4)) != 2 {
		t.Fatal("Ka should be down in a fade")
	}
	if w.Aircraft[1].Modem.Value(snmpsim.LinkOID(1, 4)) != 1 {
		t.Fatal("the fade must only hit one aircraft")
	}
	w.Step(10)
	if a.Modem.Value(snmpsim.LinkOID(1, 4)) != 1 {
		t.Fatal("Ka should recover after the fade")
	}
}

func TestDeterministicForASeed(t *testing.T) {
	read := func() int64 {
		w, _ := New(1, 7)
		defer w.Close()
		for i := 0; i < 20; i++ {
			w.Step(1)
		}
		return w.Aircraft[0].Modem.Value(snmpsim.LinkOID(3, 1))
	}
	if read() != read() {
		t.Fatal("same seed, different values")
	}
}

func TestIDsAreUniqueAndAircraftMove(t *testing.T) {
	w, _ := New(12, 1)
	defer w.Close()
	seen := map[string]bool{}
	for _, a := range w.Aircraft {
		if seen[a.ID] {
			t.Fatalf("duplicate id %s", a.ID)
		}
		seen[a.ID] = true
	}
	lat0, _ := w.Aircraft[0].Position()
	for i := 0; i < 60; i++ {
		w.Step(1)
	}
	if lat1, _ := w.Aircraft[0].Position(); lat1 == lat0 {
		t.Fatal("aircraft did not move")
	}
}
