package relay

import (
	"context"
	"errors"
	"log"
	"math"
	"net"
	"sync"
	"time"

	"github.com/sh1shd/docker-warp-relay/session"
	"github.com/sh1shd/docker-warp-relay/socks"
)

type Relay struct {
	listener *net.UDPConn
	upstream *net.UDPAddr
	socks    *socks.Config
	ctx      context.Context
	cancel   context.CancelFunc
	limiter  *bandwidthLimiter
	mu       sync.Mutex
	sessions map[string]*session.Session
}

func New(listener *net.UDPConn, upstream *net.UDPAddr, bytesPerSecond float64, socksConfig ...*socks.Config) *Relay {
	var proxy *socks.Config

	if len(socksConfig) > 0 {
		proxy = socksConfig[0]
	}
	ctx, cancel := context.WithCancel(context.Background())

	return &Relay{
		listener: listener,
		upstream: upstream,
		socks:    proxy,
		ctx:      ctx,
		cancel:   cancel,
		limiter:  newBandwidthLimiter(bytesPerSecond),
		sessions: make(map[string]*session.Session),
	}
}

// SendPacket applies the shared bandwidth limit before sending a client packet upstream.
func (r *Relay) SendPacket(session *session.Session, packet []byte) error {
	if err := r.limiter.Wait(r.ctx, len(packet)); err != nil {
		return err
	}
	return session.Send(packet)
}

func (r *Relay) GetSession(client *net.UDPAddr) (*session.Session, error) {
	key := client.String()
	r.mu.Lock()
	defer r.mu.Unlock()
	if session := r.sessions[key]; session != nil {
		return session, nil
	}

	var conn net.Conn
	var err error
	if r.socks != nil {
		conn, err = socks.DialUDP(r.socks, r.upstream)
	} else {
		conn, err = net.DialUDP("udp", nil, r.upstream)
	}
	if err != nil {
		return nil, err
	}
	session := session.New(conn, client)
	r.sessions[key] = session
	go r.ReadUpstream(key, session)
	return session, nil
}

func (r *Relay) ReadUpstream(key string, session *session.Session) {
	defer session.Close()
	buf := make([]byte, math.MaxUint16)
	for {
		n, err := session.Conn().Read(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				r.RemoveSession(key, session)
				return
			}
			if !errors.Is(err, net.ErrClosed) {
				log.Printf("failed read upstream response for %s (%v)", session.ClientAddr(), err)
			}
			return
		}
		_ = session.Conn().SetReadDeadline(time.Now().Add(2 * time.Minute))
		if err := r.limiter.Wait(r.ctx, n); err != nil {
			return
		}
		if _, err := r.listener.WriteToUDP(buf[:n], session.ClientAddr()); err != nil {
			log.Printf("failed send response to %s (%v)", session.ClientAddr(), err)
		}
	}
}

func (r *Relay) RemoveSession(key string, session *session.Session) {
	r.mu.Lock()
	if r.sessions[key] == session {
		delete(r.sessions, key)
	}
	r.mu.Unlock()
	session.Close()
}

func (r *Relay) CloseAll() {
	r.cancel()
	_ = r.listener.Close()
	r.mu.Lock()
	sessions := make([]*session.Session, 0, len(r.sessions))
	for key, session := range r.sessions {
		delete(r.sessions, key)
		sessions = append(sessions, session)
	}
	r.mu.Unlock()
	for _, session := range sessions {
		session.Close()
	}
}
