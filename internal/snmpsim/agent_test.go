package snmpsim

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

func client(t *testing.T, a *Agent, community string) *gosnmp.GoSNMP {
	t.Helper()
	g := &gosnmp.GoSNMP{
		Target: "127.0.0.1", Port: uint16(a.Addr().Port), Community: community, Version: gosnmp.Version2c,
		Timeout: 400 * time.Millisecond, Retries: 0,
	}
	if err := g.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Conn.Close() })
	return g
}

func newAgent(t *testing.T) *Agent {
	a, err := New("127.0.0.1:0", "public", "test modem")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

// The gosnmp client is an independent implementation of SNMP, so a pass here means the
// hand-written agent speaks the real protocol.
func TestGetIntegersAndString(t *testing.T) {
	a := newAgent(t)
	a.Put(LinkOID(1, 1), 123) // 12.3 dB
	a.Put(LinkOID(3, 2), 40)
	a.Put(LinkOID(2, 1), -45) // negative values must survive BER
	g := client(t, a, "public")
	res, err := g.Get([]string{LinkOID(1, 1), LinkOID(3, 2), LinkOID(2, 1), OIDSysDesc})
	if err != nil {
		t.Fatal(err)
	}
	if res.Error != gosnmp.NoError {
		t.Fatalf("error status %v", res.Error)
	}
	if got := gosnmp.ToBigInt(res.Variables[0].Value).Int64(); got != 123 {
		t.Fatalf("snr %d", got)
	}
	if got := gosnmp.ToBigInt(res.Variables[1].Value).Int64(); got != 40 {
		t.Fatalf("latency %d", got)
	}
	if got := gosnmp.ToBigInt(res.Variables[2].Value).Int64(); got != -45 {
		t.Fatalf("negative %d", got)
	}
	if s, _ := res.Variables[3].Value.([]byte); string(s) != "test modem" {
		t.Fatalf("sysDescr %v", res.Variables[3].Value)
	}
}

func TestUnknownOIDIsNoSuchObject(t *testing.T) {
	a := newAgent(t)
	g := client(t, a, "public")
	res, err := g.Get([]string{Base + ".9.9.9"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Variables[0].Type != gosnmp.NoSuchObject {
		t.Fatalf("type %v", res.Variables[0].Type)
	}
}

func TestWrongCommunityGetsNoAnswer(t *testing.T) {
	a := newAgent(t)
	g := client(t, a, "private")
	if _, err := g.Get([]string{OIDSysDesc}); err == nil {
		t.Fatal("expected a timeout")
	}
}

func TestSetActiveNetwork(t *testing.T) {
	a := newAgent(t)
	var got atomic.Int64
	a.OnSet(func(oid string, v int64) error {
		if v < 1 || v > 3 {
			return errors.New("no such network")
		}
		got.Store(v)
		return nil
	})
	g := client(t, a, "public")
	if _, err := g.Set([]gosnmp.SnmpPDU{{Name: OIDActive, Type: gosnmp.Integer, Value: 3}}); err != nil {
		t.Fatal(err)
	}
	if got.Load() != 3 || a.Value(OIDActive) != 3 {
		t.Fatalf("set not applied: %d %d", got.Load(), a.Value(OIDActive))
	}
	res, err := g.Set([]gosnmp.SnmpPDU{{Name: OIDActive, Type: gosnmp.Integer, Value: 9}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Error != gosnmp.WrongValue {
		t.Fatalf("want WrongValue, got %v", res.Error)
	}
	res, err = g.Set([]gosnmp.SnmpPDU{{Name: LinkOID(1, 1), Type: gosnmp.Integer, Value: 5}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Error != gosnmp.NotWritable {
		t.Fatalf("want NotWritable, got %v", res.Error)
	}
}

func TestBERRoundTrip(t *testing.T) {
	for _, v := range []int64{0, 1, 127, 128, 255, 256, -1, -128, -129, 65535, 1 << 31, -(1 << 31)} {
		_, val, _, err := readTLV(encInt(v))
		if err != nil || decInt(val) != v {
			t.Fatalf("%d -> %d (%v)", v, decInt(val), err)
		}
	}
	enc, _ := encOID(LinkOID(2, 3))
	_, val, _, _ := readTLV(enc)
	if decOID(val) != LinkOID(2, 3) {
		t.Fatalf("oid %s", decOID(val))
	}
}

func FuzzHandle(f *testing.F) {
	a, _ := New("127.0.0.1:0", "public", "x")
	defer a.Close()
	f.Add([]byte{0x30, 0x00})
	f.Add([]byte{0x30, 0x84, 0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, b []byte) { a.handle(b) }) // must never panic
}
