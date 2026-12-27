package socks

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/txthinking/socks5"
)

const (
	socksTcpTimeout = 10
	socksUdpTimeout = 0
)

// Config contains the endpoint and optional credentials for a SOCKS5 proxy.
type Config struct {
	address  string
	username string
	password string
}

// ParseSocksProxy parses a socks5://[user:password@]host:port URL.
func ParseSocksProxy(raw string) (*Config, error) {
	proxyURL, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid SOCKS_PROXY URL: %w", err)
	}
	if proxyURL.Scheme != "socks5" && proxyURL.Scheme != "socks5h" {
		return nil, errors.New("SOCKS_PROXY must use the socks5:// or socks5h:// scheme")
	}
	if proxyURL.Hostname() == "" || proxyURL.Path != "" && proxyURL.Path != "/" || proxyURL.RawQuery != "" || proxyURL.Fragment != "" {
		return nil, errors.New("SOCKS_PROXY must contain only a proxy host, port, and optional credentials")
	}

	port := proxyURL.Port()
	if port == "" {
		port = "1080"
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > math.MaxUint16 {
		return nil, errors.New("SOCKS_PROXY port is invalid")
	}

	config := &Config{address: net.JoinHostPort(proxyURL.Hostname(), strconv.Itoa(portNumber))}
	if proxyURL.User != nil {
		config.username = proxyURL.User.Username()
		config.password, _ = proxyURL.User.Password()
		if config.username == "" || len(config.username) > 255 || len(config.password) > 255 {
			return nil, errors.New("SOCKS_PROXY credentials must have a username and be at most 255 bytes each")
		}
	}
	return config, nil
}

// DialUDP establishes a SOCKS5 UDP association and returns a packet connection
// that sends to and receives from destination.
func DialUDP(config *Config, destination *net.UDPAddr) (net.Conn, error) {
	if config == nil {
		return nil, errors.New("SOCKS proxy config is nil")
	}
	if destination == nil || destination.Port < 1 || destination.Port > math.MaxUint16 {
		return nil, errors.New("invalid SOCKS UDP destination")
	}

	client, err := socks5.NewClient(
		config.address,
		config.username,
		config.password,
		socksTcpTimeout,
		socksUdpTimeout,
	)
	if err != nil {
		return nil, fmt.Errorf("create SOCKS proxy client: %w", err)
	}

	conn, err := client.Dial("udp", destination.String())
	if err != nil {
		return nil, fmt.Errorf("dial UDP through SOCKS proxy: %w", err)
	}
	return conn, nil
}
