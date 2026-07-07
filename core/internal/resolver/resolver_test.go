package resolver

import (
	"context"
	"net"
	"testing"

	"github.com/miekg/dns"
)

// startZoneServer runs a plain-DNS UDP server on a random loopback port that
// answers every A query with the given IP. Returns its address.
func startZoneServer(t *testing.T, ip string) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	mux := dns.NewServeMux()
	mux.HandleFunc(".", func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		q := req.Question[0]
		if q.Qtype == dns.TypeA {
			m.Answer = append(m.Answer, &dns.A{
				Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
				A:   net.ParseIP(ip),
			})
		}
		_ = w.WriteMsg(m)
	})
	srv := &dns.Server{PacketConn: pc, Handler: mux}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String()
}

func query(name string) *dns.Msg {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), dns.TypeA)
	return m
}

// bogusDoH is an endpoint that always fails, so any test that resolves
// successfully must have gone through a forward zone instead.
const bogusDoH = "http://127.0.0.1:1/dns-query"

func TestForwardZoneRoutesToZoneServer(t *testing.T) {
	addr := startZoneServer(t, "100.89.133.43")
	r := New([]string{bogusDoH}, []ForwardZone{{Zone: "ts.net", Servers: []string{addr}}}, 16)

	resp, err := r.Resolve(context.Background(), query("studio.taile85139.ts.net"))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(resp.Answer) != 1 {
		t.Fatalf("want 1 answer, got %d", len(resp.Answer))
	}
	a, ok := resp.Answer[0].(*dns.A)
	if !ok {
		t.Fatalf("want A record, got %T", resp.Answer[0])
	}
	if got := a.A.String(); got != "100.89.133.43" {
		t.Fatalf("want 100.89.133.43, got %s", got)
	}
}

func TestForwardZoneMatchesZoneApex(t *testing.T) {
	addr := startZoneServer(t, "100.89.133.43")
	r := New([]string{bogusDoH}, []ForwardZone{{Zone: "ts.net", Servers: []string{addr}}}, 16)

	if _, err := r.Resolve(context.Background(), query("ts.net")); err != nil {
		t.Fatalf("apex should route to zone server: %v", err)
	}
}

func TestForwardZoneRespectsLabelBoundary(t *testing.T) {
	addr := startZoneServer(t, "100.89.133.43")
	r := New([]string{bogusDoH}, []ForwardZone{{Zone: "ts.net", Servers: []string{addr}}}, 16)

	// "notts.net" ends in "ts.net" as a string but is a different domain;
	// it must go to (failing) DoH, not the zone server.
	if _, err := r.Resolve(context.Background(), query("notts.net")); err == nil {
		t.Fatal("notts.net must not match zone ts.net")
	}
}

func TestForwardZoneMatchIsCaseInsensitive(t *testing.T) {
	addr := startZoneServer(t, "100.89.133.43")
	r := New([]string{bogusDoH}, []ForwardZone{{Zone: "ts.net", Servers: []string{addr}}}, 16)

	if _, err := r.Resolve(context.Background(), query("Studio.TAILE85139.Ts.Net")); err != nil {
		t.Fatalf("mixed-case name should route to zone server: %v", err)
	}
}

func TestNonZoneQueryUsesDoH(t *testing.T) {
	addr := startZoneServer(t, "100.89.133.43")
	r := New([]string{bogusDoH}, []ForwardZone{{Zone: "ts.net", Servers: []string{addr}}}, 16)

	// example.com is outside every forward zone; with only a bogus DoH
	// endpoint the resolve must fail rather than hit the zone server.
	if _, err := r.Resolve(context.Background(), query("example.com")); err == nil {
		t.Fatal("non-zone query must go to DoH, not the zone server")
	}
}

func TestForwardZoneTriesServersInOrder(t *testing.T) {
	addr := startZoneServer(t, "100.89.133.43")
	dead := "127.0.0.1:1" // nothing listening
	r := New([]string{bogusDoH}, []ForwardZone{{Zone: "ts.net", Servers: []string{dead, addr}}}, 16)

	resp, err := r.Resolve(context.Background(), query("studio.taile85139.ts.net"))
	if err != nil {
		t.Fatalf("should fall through to the second server: %v", err)
	}
	if len(resp.Answer) != 1 {
		t.Fatalf("want 1 answer, got %d", len(resp.Answer))
	}
}
