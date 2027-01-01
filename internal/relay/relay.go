package relay

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/sh1shd/docker-warp-relay/internal/session"
	"github.com/sh1shd/docker-warp-relay/internal/socks"
)

const (
	// packetBufferSize fits standard WireGuard/WARP datagrams (including IPv6
	// SOCKS5 UDP headers) while reducing memory per active session by 32x.
	packetBufferSize        = 2048
	udpSocketBufferSize     = 4 * 1024 * 1024
	upstreamResolveInterval = time.Minute
	idleSweepInterval       = 30 * time.Second
)

var packetBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, packetBufferSize)
		return &buf
	},
}

func acquirePacketBuf() *[]byte {
	return packetBufPool.Get().(*[]byte)
}

func releasePacketBuf(buf *[]byte) {
	if buf == nil || cap(*buf) < packetBufferSize {
		return
	}
	packetBufPool.Put(buf)
}

type Relay struct {
	listener     *net.UDPConn
	upstreamAddr string
	socks        *socks.Config

	upstreamMu         sync.RWMutex
	upstream           *net.UDPAddr
	upstreamResolvedAt time.Time

	mu       sync.RWMutex
	sessions map[netip.AddrPort]*session.Session

	wg       sync.WaitGroup
	stopOnce sync.Once
	stopCh   chan struct{}
}

func New(listener *net.UDPConn, upstream *net.UDPAddr, socksConfig ...*socks.Config) *Relay {
	var proxy *socks.Config
	if len(socksConfig) > 0 {
		proxy = socksConfig[0]
	}

	TuneUDPConn(listener)

	r := &Relay{
		listener:     listener,
		upstream:     upstream,
		upstreamAddr: upstreamString(upstream),
		socks:        proxy,
		sessions:     make(map[netip.AddrPort]*session.Session),
		stopCh:       make(chan struct{}),
	}
	if upstream != nil {
		r.upstreamResolvedAt = time.Now()
	}
	r.wg.Add(1)
	go r.sweepIdleSessions()
	return r
}

// SetUpstreamTarget configures a host:port string that will be re-resolved
// periodically so DNS changes for the upstream endpoint are picked up without restart.
func (r *Relay) SetUpstreamTarget(addr string) {
	r.upstreamMu.Lock()
	r.upstreamAddr = addr
	r.upstreamMu.Unlock()
}

// TuneUDPConn attempts to raise kernel UDP receive and send buffers to reduce
// packet drops during traffic bursts. Errors are ignored because unprivileged
// containers may cap SO_RCVBUF/SO_SNDBUF below the requested size.
func TuneUDPConn(conn *net.UDPConn) {
	if conn == nil {
		return
	}
	_ = conn.SetReadBuffer(udpSocketBufferSize)
	_ = conn.SetWriteBuffer(udpSocketBufferSize)
}

func (r *Relay) resolveUpstream(force bool) (*net.UDPAddr, error) {
	now := time.Now()

	r.upstreamMu.RLock()
	cached := r.upstream
	target := r.upstreamAddr
	age := now.Sub(r.upstreamResolvedAt)
	r.upstreamMu.RUnlock()

	if !force && cached != nil && (target == "" || age < upstreamResolveInterval) {
		return cached, nil
	}
	if target == "" {
		if cached == nil {
			return nil, errors.New("upstream address is empty")
		}
		return cached, nil
	}

	resolved, err := net.ResolveUDPAddr("udp", target)
	if err != nil {
		if cached != nil && !force {
			r.upstreamMu.Lock()
			r.upstreamResolvedAt = now
			r.upstreamMu.Unlock()
			log.Printf("failed re-resolve upstream %q (%v), keeping %s", target, err, cached)
			return cached, nil
		}
		return nil, fmt.Errorf("resolve upstream %q: %w", target, err)
	}

	r.upstreamMu.Lock()
	prev := r.upstream
	r.upstream = resolved
	r.upstreamResolvedAt = now
	r.upstreamMu.Unlock()

	if prev == nil || !prev.IP.Equal(resolved.IP) || prev.Port != resolved.Port || prev.Zone != resolved.Zone {
		log.Printf("upstream %q resolved to %s", target, resolved)
	}
	return resolved, nil
}

func (r *Relay) GetSession(client netip.AddrPort) (*session.Session, error) {
	key := session.NormalizeAddrPort(client)

	r.mu.RLock()
	existing := r.sessions[key]
	r.mu.RUnlock()
	if existing != nil {
		return existing, nil
	}

	upstream, err := r.resolveUpstream(false)
	if err != nil {
		return nil, err
	}

	conn, err := r.dialUpstream(upstream)
	if err != nil {
		// Retry once with a forced DNS re-resolution in case the cached IP became stale.
		if refreshed, resErr := r.resolveUpstream(true); resErr == nil && (!refreshed.IP.Equal(upstream.IP) || refreshed.Port != upstream.Port || refreshed.Zone != upstream.Zone) {
			conn, err = r.dialUpstream(refreshed)
		}
		if err != nil {
			return nil, err
		}
	}

	newSession := session.New(conn, key)

	r.mu.Lock()
	select {
	case <-r.stopCh:
		r.mu.Unlock()
		_ = conn.Close()
		return nil, net.ErrClosed
	default:
	}
	if existing = r.sessions[key]; existing != nil {
		r.mu.Unlock()
		_ = conn.Close()
		return existing, nil
	}
	r.sessions[key] = newSession
	r.mu.Unlock()

	r.wg.Add(1)
	go r.readUpstream(key, newSession)
	return newSession, nil
}

func (r *Relay) dialUpstream(upstream *net.UDPAddr) (net.Conn, error) {
	if r.socks != nil {
		return socks.DialUDP(r.socks, upstream)
	}
	conn, err := net.DialUDP("udp", nil, upstream)
	if err != nil {
		return nil, err
	}
	TuneUDPConn(conn)
	return conn, nil
}

func (r *Relay) readUpstream(key netip.AddrPort, sess *session.Session) {
	defer r.wg.Done()
	defer r.RemoveSession(key, sess)

	bufPtr := acquirePacketBuf()
	defer releasePacketBuf(bufPtr)
	buf := *bufPtr

	client := sess.ClientAddr()
	conn := sess.Conn()

	for {
		n, err := conn.Read(buf)
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return
			}
			if !errors.Is(err, net.ErrClosed) {
				log.Printf("failed read upstream response for %s (%v)", client, err)
			}
			return
		}
		sess.Touch()
		if _, err := r.listener.WriteToUDPAddrPort(buf[:n], client); err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("failed send response to %s (%v)", client, err)
		}
	}
}

func (r *Relay) sweepIdleSessions() {
	defer r.wg.Done()
	ticker := time.NewTicker(idleSweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.stopCh:
			return
		case now := <-ticker.C:
			cutoff := now.Add(-session.IdleTimeout)
			var expired []*session.Session

			r.mu.Lock()
			for key, sess := range r.sessions {
				if sess.LastActive().Before(cutoff) {
					delete(r.sessions, key)
					expired = append(expired, sess)
				}
			}
			r.mu.Unlock()

			for _, sess := range expired {
				sess.Close()
			}
		}
	}
}

func (r *Relay) RemoveSession(key netip.AddrPort, sess *session.Session) {
	key = session.NormalizeAddrPort(key)
	r.mu.Lock()
	if r.sessions[key] == sess {
		delete(r.sessions, key)
	}
	r.mu.Unlock()
	sess.Close()
}

func (r *Relay) CloseAll() {
		r.stopOnce.Do(func() {
		close(r.stopCh)
	})
	_ = r.listener.Close()

	r.mu.Lock()
	sessions := make([]*session.Session, 0, len(r.sessions))
	for key, sess := range r.sessions {
		delete(r.sessions, key)
		sessions = append(sessions, sess)
	}
	r.mu.Unlock()

	for _, sess := range sessions {
		sess.Close()
	}
	r.wg.Wait()
}

func upstreamString(addr *net.UDPAddr) string {
	if addr == nil {
		return ""
	}
	return addr.String()
}
