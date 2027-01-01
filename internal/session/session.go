package session

import (
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// IdleTimeout is how long a session can stay inactive before it expires.
	IdleTimeout = 2 * time.Minute
	// deadlineRefreshInterval limits SetReadDeadline syscalls on hot paths.
	deadlineRefreshInterval = IdleTimeout / 4
)

type Session struct {
	conn       net.Conn
	client     netip.AddrPort
	mu         sync.Mutex
	closed     bool
	lastActive atomic.Int64
	deadlineAt atomic.Int64
}

func New(conn net.Conn, client netip.AddrPort) *Session {
	now := time.Now().UnixNano()
	s := &Session{
		conn:   conn,
		client: NormalizeAddrPort(client),
	}
	s.lastActive.Store(now)
	s.deadlineAt.Store(now)
	_ = conn.SetReadDeadline(time.Unix(0, now).Add(IdleTimeout))
	return s
}

// NormalizeAddrPort unmaps IPv4-mapped IPv6 addresses so the same IPv4 client
// always maps to a single canonical session key.
func NormalizeAddrPort(addr netip.AddrPort) netip.AddrPort {
	if !addr.IsValid() {
		return addr
	}
	if addr.Addr().Is4In6() {
		return netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
	}
	return addr
}

func (s *Session) Touch() {
	now := time.Now().UnixNano()
	s.lastActive.Store(now)

	prev := s.deadlineAt.Load()
	if now-prev >= int64(deadlineRefreshInterval) && s.deadlineAt.CompareAndSwap(prev, now) {
		_ = s.conn.SetReadDeadline(time.Unix(0, now).Add(IdleTimeout))
	}
}

func (s *Session) LastActive() time.Time {
	return time.Unix(0, s.lastActive.Load())
}

func (s *Session) Send(packet []byte) error {
	
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return net.ErrClosed
	}
	_, err := s.conn.Write(packet)
	s.mu.Unlock()
	if err == nil {
		s.Touch()
	}
	return err
}

func (s *Session) Close() {
		s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		_ = s.conn.Close()
	}
}

func (s *Session) Conn() net.Conn { return s.conn }

func (s *Session) ClientAddr() netip.AddrPort { return s.client }
