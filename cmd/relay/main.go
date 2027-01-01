package main

import (
	"context"
	"errors"
	"log"
	"math"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/sh1shd/docker-warp-relay/internal/config"
	"github.com/sh1shd/docker-warp-relay/internal/relay"
	"github.com/sh1shd/docker-warp-relay/internal/session"
	"github.com/sh1shd/docker-warp-relay/internal/socks"
)

func listenUDP(port int) (*net.UDPConn, error) {
	listener, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv6zero, Port: port})
	if err == nil {
		return listener, nil
	} else {
		log.Printf("failed listen on IPv6 dual-stack UDP port %d (%v), falling back to 0.0.0.0", port, err)
		return net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	}
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("[docker-warp-relay] ")

	port, err := config.EnvPort("PORT", "4500")
	if err != nil {
		log.Fatal(err)
	}
	host := strings.TrimSpace(config.Env("HOST", "engage.cloudflareclient.com"))
	if host == "" {
		log.Fatal("HOST must not be empty")
	}

	upstreamTarget := net.JoinHostPort(host, strconv.Itoa(port))
	upstream, err := net.ResolveUDPAddr("udp", upstreamTarget)
	if err != nil {
		log.Printf("failed initial resolve upstream %q (%v), will retry on demand", upstreamTarget, err)
	}
	var socksProxy *socks.Config
	if rawProxy := strings.TrimSpace(os.Getenv("SOCKS_PROXY")); rawProxy != "" {
		socksProxy, err = socks.ParseSocksProxy(rawProxy)
		if err != nil {
			log.Fatal(err)
		}
	}
	listener, err := listenUDP(port)
	if err != nil {
		log.Fatalf("failed listen on UDP port %d (%v)", port, err)
	}

	r := relay.New(listener, upstream, socksProxy)
	r.SetUpstreamTarget(upstreamTarget)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopListener := context.AfterFunc(ctx, func() {
		_ = listener.Close()
	})
	defer func() {
		stopListener()
		r.CloseAll()
	}()

	displayUpstream := upstreamTarget
	if upstream != nil {
		displayUpstream = upstream.String()
	}
	if socksProxy != nil {
		log.Printf("udp/%d => %s via proxy is set up", port, displayUpstream)
	} else {
		log.Printf("udp/%d => %s via direct is set up", port, displayUpstream)
	}
	buf := make([]byte, math.MaxUint16)
	for {
		n, client, err := listener.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() != nil {
				log.Print("stopping")
				return
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("failed receive client packet (%v)", err)
			continue
		}

		client = session.NormalizeAddrPort(client)
		sess, err := r.GetSession(client)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				log.Print("stopping")
				return
			}
			log.Printf("failed open upstream session for %s (%v)", client, err)
			continue
		}
		if err := sess.Send(buf[:n]); err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				log.Print("stopping")
				return
			}
			log.Printf("failed send packet for %s (%v)", client, err)
			r.RemoveSession(client, sess)
		}
	}
}
