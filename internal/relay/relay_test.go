package relay

import (
	"bytes"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestRelayForwardAndRemoveOnError(t *testing.T) {
	upstreamConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer upstreamConn.Close()

	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := upstreamConn.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			_, _ = upstreamConn.WriteToUDPAddrPort(buf[:n], addr)
		}
	}()

	listenerConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}

	r := New(listenerConn, upstreamConn.LocalAddr().(*net.UDPAddr))
	defer r.CloseAll()

	clientConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer clientConn.Close()

	clientAddr := clientConn.LocalAddr().(*net.UDPAddr).AddrPort()
	sess, err := r.GetSession(clientAddr)
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte("warp-ping")
	if err := sess.Send(payload); err != nil {
		t.Fatal(err)
	}

	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, _, err := clientConn.ReadFromUDPAddrPort(buf)
	if err != nil {
		t.Fatalf("expected echoed packet, got error: %v", err)
	}
	if !bytes.Equal(buf[:n], payload) {
		t.Fatalf("got %q, want %q", buf[:n], payload)
	}

	// Closing underlying connection should cause readUpstream to remove the session from the map.
	_ = sess.Conn().Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.RLock()
		_, exists := r.sessions[clientAddr]
		r.mu.RUnlock()
		if !exists {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session was not removed after upstream read error")
}

func TestGetSessionIPv4MappedCanonicalKeyAndConcurrency(t *testing.T) {
	upstreamConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer upstreamConn.Close()

	listenerConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}

	r := New(listenerConn, upstreamConn.LocalAddr().(*net.UDPAddr))
	defer r.CloseAll()

	v4 := netip.MustParseAddrPort("127.0.0.1:40000")
	vc := netip.MustParseAddrPort("[::ffff:127.0.0.1]:40000")

	var wg sync.WaitGroup
	results := make(chan any, 16)
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			s, err := r.GetSession(v4)
			if err != nil {
				results <- err
				return
			}
			results <- s
		}()
		go func() {
			defer wg.Done()
			s, err := r.GetSession(vc)
			if err != nil {
				results <- err
				return
			}
			results <- s
		}()
	}
	wg.Wait()
	close(results)

	var first any
	for res := range results {
		if err, ok := res.(error); ok {
			t.Fatalf("GetSession error: %v", err)
		}
		if first == nil {
			first = res
		} else if res != first {
			t.Fatal("expected single canonical session for IPv4 and IPv4-mapped IPv6 addresses")
		}
	}

	r.mu.RLock()
	count := len(r.sessions)
		r.mu.RUnlock()
		if count != 1 {
			t.Fatalf("expected 1 session in map, got %d", count)
		}
}
