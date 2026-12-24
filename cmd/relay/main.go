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
	"time"

	"github.com/sh1shd/docker-warp-relay/internal/config"
	"github.com/sh1shd/docker-warp-relay/internal/relay"
	"github.com/sh1shd/docker-warp-relay/internal/socks"
)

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

	upstream, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		log.Fatalf("failed resolve upstream %q (%v)", host, err)
	}
	var socksProxy *socks.Config
	if rawProxy := strings.TrimSpace(os.Getenv("SOCKS_PROXY")); rawProxy != "" {
		socksProxy, err = socks.ParseSocksProxy(rawProxy)
		if err != nil {
			log.Fatal(err)
		}
	}
	listener, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv6zero, Port: port})
	if err != nil {
		log.Fatalf("failed listen on UDP port %d (%v)", port, err)
	}

	r := relay.New(listener, upstream, socksProxy)
	defer r.CloseAll()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if socksProxy != nil {
		log.Printf("udp/%d => %s via proxy is set up", port, upstream)
	} else {
		log.Printf("udp/%d => %s via direct is set up", port, upstream)
	}
	buf := make([]byte, math.MaxUint16)
	for {
		_ = listener.SetReadDeadline(time.Now().Add(time.Second))
		n, client, err := listener.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				select {
				case <-ctx.Done():
					log.Print("stopping")
					return
				default:
					continue
				}
			}
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("failed receive client packet (%v)", err)
			continue
		}

		session, err := r.GetSession(client)
		if err != nil {
			log.Printf("failed open upstream session for %s (%v)", client, err)
			continue
		}
		if err := session.Send(buf[:n]); err != nil {
			log.Printf("failed send packet for %s (%v)", client, err)
			r.RemoveSession(client.String(), session)
		}
	}
}
