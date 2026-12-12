// Package snmpsim is a tiny SNMPv2c agent that stands in for an aircraft's modem. It
// answers Get and Set over UDP with a private MIB: per-network link quality, and one
// writable object that selects the active network. It exists so the edge agent can be
// tested against a real SNMP exchange without hardware. The tests read it with the
// independent gosnmp client.
package snmpsim

import (
	"fmt"
	"net"
	"sync"
)

const (
	Base       = "1.3.6.1.4.1.99999.1"
	OIDActive  = Base + ".2.0"
	OIDSysDesc = "1.3.6.1.2.1.1.1.0"
)

// LinkOID returns the OID of one field of one network (field 1 snr in deci-dB,
// 2 latency ms, 3 throughput kbps, 4 state 1=up 2=down).
func LinkOID(network, field int) string { return fmt.Sprintf("%s.1.%d.%d", Base, network, field) }

type Agent struct {
	mu        sync.RWMutex
	conn      net.PacketConn
	community string
	ints      map[string]int64
	desc      string
	onSet     func(oid string, v int64) error
	wg        sync.WaitGroup
}

// New listens on addr (use "127.0.0.1:0" for a free port).
func New(addr, community, desc string) (*Agent, error) {
	c, err := net.ListenPacket("udp", addr)
	if err != nil {
		return nil, err
	}
	a := &Agent{conn: c, community: community, ints: map[string]int64{}, desc: desc}
	a.wg.Add(1)
	go a.serve()
	return a, nil
}

func (a *Agent) Addr() *net.UDPAddr { return a.conn.LocalAddr().(*net.UDPAddr) }

func (a *Agent) Close() error { err := a.conn.Close(); a.wg.Wait(); return err }

// Put sets a value from the simulation side.
func (a *Agent) Put(oid string, v int64) { a.mu.Lock(); a.ints[oid] = v; a.mu.Unlock() }

func (a *Agent) Value(oid string) int64 { a.mu.RLock(); defer a.mu.RUnlock(); return a.ints[oid] }

// OnSet installs the handler for SNMP Set requests. Only OIDActive is writable.
func (a *Agent) OnSet(f func(oid string, v int64) error) { a.mu.Lock(); a.onSet = f; a.mu.Unlock() }

func (a *Agent) serve() {
	defer a.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, from, err := a.conn.ReadFrom(buf)
		if err != nil {
			return
		}
		if resp := a.handle(append([]byte(nil), buf[:n]...)); resp != nil {
			a.conn.WriteTo(resp, from)
		}
	}
}

// handle decodes one message and returns the response, or nil to drop it (wrong
// community, malformed input, unsupported version).
func (a *Agent) handle(msg []byte) []byte {
	tag, body, _, err := readTLV(msg)
	if err != nil || tag != tagSeq {
		return nil
	}
	t, ver, rest, err := readTLV(body)
	if err != nil || t != tagInt || decInt(ver) != 1 { // 1 = SNMPv2c
		return nil
	}
	t, comm, rest, err := readTLV(rest)
	if err != nil || t != tagOctets || string(comm) != a.community {
		return nil
	}
	pt, pdu, _, err := readTLV(rest)
	if err != nil || (pt != tagGet && pt != tagSet) {
		return nil
	}
	_, reqID, rest, err := readTLV(pdu)
	if err != nil {
		return nil
	}
	_, _, rest, err = readTLV(rest) // error-status
	if err != nil {
		return nil
	}
	_, _, rest, err = readTLV(rest) // error-index
	if err != nil {
		return nil
	}
	t, vbl, _, err := readTLV(rest)
	if err != nil || t != tagSeq {
		return nil
	}
	var out []byte
	errStatus, errIndex := int64(0), int64(0)
	idx := int64(0)
	for len(vbl) > 0 {
		var vb []byte
		t, vb, vbl, err = readTLV(vbl)
		if err != nil || t != tagSeq {
			return nil
		}
		idx++
		t, oidb, vrest, err := readTLV(vb)
		if err != nil || t != tagOID {
			return nil
		}
		oid := decOID(oidb)
		enc, _ := encOID(oid)
		a.mu.RLock()
		onSet := a.onSet
		a.mu.RUnlock()
		if pt == tagSet {
			vt, vv, _, err := readTLV(vrest)
			if err != nil || vt != tagInt {
				return nil
			}
			if oid != OIDActive || onSet == nil {
				errStatus, errIndex = 17, idx // notWritable
			} else if err := onSet(oid, decInt(vv)); err != nil {
				errStatus, errIndex = 10, idx // wrongValue
			} else {
				a.Put(oid, decInt(vv))
			}
			out = append(out, tlv(tagSeq, append(enc, encInt(decInt(vv))...))...)
			continue
		}
		out = append(out, tlv(tagSeq, append(enc, a.read(oid)...))...)
	}
	respPDU := append(append(append(tlv(tagInt, reqID), encInt(errStatus)...), encInt(errIndex)...), tlv(tagSeq, out)...)
	return tlv(tagSeq, append(append(encInt(1), tlv(tagOctets, comm)...), tlv(tagResponse, respPDU)...))
}

func (a *Agent) read(oid string) []byte {
	if oid == OIDSysDesc {
		return tlv(tagOctets, []byte(a.desc))
	}
	a.mu.RLock()
	v, ok := a.ints[oid]
	a.mu.RUnlock()
	if !ok {
		return tlv(tagNoSuch, nil)
	}
	return encInt(v)
}
