package relay

import (
	"errors"
	"log"
	"math"
	"net"
	"sync"
	"time"

	"github.com/sh1shd/docker-warp-relay/internal/session"
	"github.com/sh1shd/docker-warp-relay/internal/socks"
)

type Relay struct {
	listener *net.UDPConn
	upstream *net.UDPAddr
	socks    *socks.Config
	mu       sync.Mutex
	sessions map[string]*session.Session
}

func New(listener *net.UDPConn, upstream *net.UDPAddr, socksConfig ...*socks.Config) *Relay {
	var proxy *socks.Config

	if len(socksConfig) > 0 {
		proxy = socksConfig[0]
	}

	return &Relay{
		listener: listener,
		upstream: upstream,
		socks:    proxy,
		sessions: make(map[string]*session.Session),
	}
}

func (r *Relay) GetSession(client *net.UDPAddr) (*session.Session, error) {
	key := client.String()

	r.mu.Lock()
	if session := r.sessions[key]; session != nil {
		r.mu.Unlock()
		return session, nil
	}
	r.mu.Unlock()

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
	newSession := session.New(conn, client)

	r.mu.Lock()
	if existing := r.sessions[key]; existing != nil {
		r.mu.Unlock()
		_ = conn.Close()
		return existing, nil
	}
	r.sessions[key] = newSession
	r.mu.Unlock()

	go r.readUpstream(key, newSession)
	return newSession, nil
}

func (r *Relay) readUpstream(key string, session *session.Session) {
	// Remove the session from the map on every exit path (idle timeout,
	// read error, explicit close). Otherwise a closed session stays in the
	// map and the next packet from this client is dropped instead of
	// dialing a new upstream connection.
	defer r.RemoveSession(key, session)

	buf := make([]byte, math.MaxUint16)
	client := session.ClientAddr()

	for {
		n, err := session.Conn().Read(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return
			}
			if !errors.Is(err, net.ErrClosed) {
				log.Printf("failed read upstream response for %s (%v)", client, err)
			}
			return
		}
		_ = session.Conn().SetReadDeadline(time.Now().Add(2 * time.Minute))
		if _, err := r.listener.WriteToUDP(buf[:n], client); err != nil {
			log.Printf("failed send response to %s (%v)", client, err)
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
