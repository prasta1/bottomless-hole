// Package dnsserver runs the DNS sinkhole: it evaluates each query against the
// blocklist engine, sinkholes blocked names, forwards allowed names upstream,
// and records every query to the metrics store.
package dnsserver

import (
	"context"
	"log/slog"
	"net"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"

	"github.com/prasta1/bottomlesshole/core/internal/blocklist"
	"github.com/prasta1/bottomlesshole/core/internal/metrics"
	"github.com/prasta1/bottomlesshole/core/internal/resolver"
)

// Server is the DNS sinkhole.
type Server struct {
	engine    *blocklist.Engine
	resolver  *resolver.Resolver
	store     *metrics.Store
	blockMode string

	srvUDP *dns.Server
	srvTCP *dns.Server

	// pausedUntil holds a unix-nano timestamp; blocking is disabled while
	// now < pausedUntil. Zero means active. -1 means paused indefinitely.
	pausedUntil atomic.Int64
}

// New constructs a Server.
func New(engine *blocklist.Engine, res *resolver.Resolver, store *metrics.Store, blockMode string) *Server {
	return &Server{engine: engine, resolver: res, store: store, blockMode: blockMode}
}

// ListenAndServe starts UDP and TCP listeners on addr and blocks until Shutdown.
func (s *Server) ListenAndServe(addr string) error {
	mux := dns.NewServeMux()
	mux.HandleFunc(".", s.handle)

	s.srvUDP = &dns.Server{Addr: addr, Net: "udp", Handler: mux}
	s.srvTCP = &dns.Server{Addr: addr, Net: "tcp", Handler: mux}

	errCh := make(chan error, 2)
	go func() { errCh <- s.srvUDP.ListenAndServe() }()
	go func() { errCh <- s.srvTCP.ListenAndServe() }()
	slog.Info("dns sinkhole listening", "addr", addr)
	return <-errCh
}

// Shutdown stops the listeners.
func (s *Server) Shutdown(ctx context.Context) {
	if s.srvUDP != nil {
		_ = s.srvUDP.ShutdownContext(ctx)
	}
	if s.srvTCP != nil {
		_ = s.srvTCP.ShutdownContext(ctx)
	}
}

// Pause disables blocking. d <= 0 pauses indefinitely.
func (s *Server) Pause(d time.Duration) {
	if d <= 0 {
		s.pausedUntil.Store(-1)
		return
	}
	s.pausedUntil.Store(time.Now().Add(d).UnixNano())
}

// Resume re-enables blocking.
func (s *Server) Resume() { s.pausedUntil.Store(0) }

// Paused reports whether blocking is currently disabled.
func (s *Server) Paused() bool {
	v := s.pausedUntil.Load()
	if v == 0 {
		return false
	}
	if v < 0 {
		return true
	}
	return time.Now().UnixNano() < v
}

func (s *Server) handle(w dns.ResponseWriter, req *dns.Msg) {
	if len(req.Question) == 0 {
		s.refuse(w, req)
		return
	}
	q := req.Question[0]
	client := clientIP(w.RemoteAddr())

	decision := s.engine.Evaluate(q.Name)
	blocked := decision.Action == blocklist.Block && !s.Paused()

	s.record(client, q, blocked, decision.Reason)

	if blocked {
		s.writeBlocked(w, req)
		return
	}

	resp, err := s.resolver.Resolve(context.Background(), req)
	if err != nil {
		slog.Debug("upstream resolve failed", "name", q.Name, "err", err)
		s.servfail(w, req)
		return
	}
	resp.Id = req.Id
	_ = w.WriteMsg(resp)
}

// writeBlocked answers a sinkholed query per the configured block mode.
func (s *Server) writeBlocked(w dns.ResponseWriter, req *dns.Msg) {
	m := new(dns.Msg)
	m.SetReply(req)
	q := req.Question[0]

	if s.blockMode == "nxdomain" {
		m.Rcode = dns.RcodeNameError
		_ = w.WriteMsg(m)
		return
	}
	// zeroip: return 0.0.0.0 / :: so the connection goes nowhere.
	switch q.Qtype {
	case dns.TypeA:
		m.Answer = append(m.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   net.IPv4zero,
		})
	case dns.TypeAAAA:
		m.Answer = append(m.Answer, &dns.AAAA{
			Hdr:  dns.RR_Header{Name: q.Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: 60},
			AAAA: net.IPv6zero,
		})
	}
	// For other qtypes we simply return an empty NOERROR answer.
	_ = w.WriteMsg(m)
}

func (s *Server) record(client string, q dns.Question, blocked bool, reason string) {
	if s.store == nil {
		return
	}
	err := s.store.Log(metrics.QueryRecord{
		Time:    time.Now(),
		Client:  client,
		Name:    q.Name,
		QType:   dns.TypeToString[q.Qtype],
		Blocked: blocked,
		Reason:  reason,
	})
	if err != nil {
		slog.Debug("metrics log failed", "err", err)
	}
}

func (s *Server) refuse(w dns.ResponseWriter, req *dns.Msg) {
	m := new(dns.Msg)
	m.SetRcode(req, dns.RcodeRefused)
	_ = w.WriteMsg(m)
}

func (s *Server) servfail(w dns.ResponseWriter, req *dns.Msg) {
	m := new(dns.Msg)
	m.SetRcode(req, dns.RcodeServerFailure)
	_ = w.WriteMsg(m)
}

func clientIP(addr net.Addr) string {
	if host, _, err := net.SplitHostPort(addr.String()); err == nil {
		return host
	}
	return addr.String()
}
