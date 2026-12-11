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

	"github.com/sh1shd/docker-warp-relay/relay"
	"github.com/sh1shd/docker-warp-relay/socks"
	"github.com/sh1shd/docker-warp-relay/utils"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("[docker-warp-relay] ")

	srcPort, err := utils.EnvPort("SRC_PORT", "4500")
	if err != nil {
		log.Fatal(err)
	}
	dstPort, err := utils.EnvPort("DST_PORT", "4500")
	if err != nil {
		log.Fatal(err)
	}
	dstHost := strings.TrimSpace(utils.Env("DST_HOST", "engage.cloudflareclient.com"))
	if dstHost == "" {
		log.Fatal("DST_HOST must not be empty")
	}
	bandwidthLimit, err := utils.EnvBandwidthLimit("BANDWIDTH_LIMIT")
	if err != nil {
		log.Fatal(err)
	}

	upstream, err := net.ResolveUDPAddr("udp", net.JoinHostPort(dstHost, strconv.Itoa(dstPort)))
	if err != nil {
		log.Fatalf("failed resolve upstream %q (%v)", dstHost, err)
	}
	var socksProxy *socks.Config
	if rawProxy := strings.TrimSpace(os.Getenv("SOCKS_PROXY")); rawProxy != "" {
		socksProxy, err = socks.ParseSocksProxy(rawProxy)
		if err != nil {
			log.Fatal(err)
		}
	}
	listener, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4zero, Port: srcPort})
	if err != nil {
		log.Fatalf("failed listen on UDP port %d (%v)", srcPort, err)
	}

	r := relay.New(listener, upstream, bandwidthLimit, socksProxy)
	defer r.CloseAll()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if socksProxy != nil {
		log.Printf("udp/%d => %s via proxy is set up", srcPort, upstream)
	} else {
		log.Printf("udp/%d => %s via direct is set up", srcPort, upstream)
	}

	if bandwidthLimit > 0 {
		log.Printf("aggregate bandwidth limit: %.3g Mbps", bandwidthLimit*8/1_000_000)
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
		if err := r.SendPacket(session, buf[:n]); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("failed send packet for %s (%v)", client, err)
			r.RemoveSession(client.String(), session)
		}
	}
}
