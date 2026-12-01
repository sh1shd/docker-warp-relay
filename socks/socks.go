package socks

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const socksHandshakeTimeout = 10 * time.Second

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

	config := &Config{address: net.JoinHostPort(proxyURL.Hostname(), port)}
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
	control, err := net.DialTimeout("tcp", config.address, socksHandshakeTimeout)
	if err != nil {
		return nil, fmt.Errorf("connect to SOCKS proxy: %w", err)
	}
	fail := func(err error) (net.Conn, error) {
		_ = control.Close()
		return nil, err
	}
	if err := control.SetDeadline(time.Now().Add(socksHandshakeTimeout)); err != nil {
		return fail(fmt.Errorf("set SOCKS handshake deadline: %w", err))
	}
	if err := negotiateSocks(control, config); err != nil {
		return fail(err)
	}

	// UDP ASSOCIATE uses an unspecified client endpoint; the proxy learns the
	// actual UDP source address from the first datagram.
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return fail(fmt.Errorf("send SOCKS UDP ASSOCIATE request: %w", err))
	}
	reply := make([]byte, 4)
	if _, err := io.ReadFull(control, reply); err != nil {
		return fail(fmt.Errorf("read SOCKS UDP ASSOCIATE reply: %w", err))
	}
	if reply[0] != 5 {
		return fail(errors.New("SOCKS proxy returned an invalid version"))
	}
	if reply[1] != 0 {
		return fail(fmt.Errorf("SOCKS UDP ASSOCIATE failed with reply code %d", reply[1]))
	}
	relayHost, err := readSocksAddress(control, reply[3])
	if err != nil {
		return fail(fmt.Errorf("read SOCKS UDP relay address: %w", err))
	}
	var portBytes [2]byte
	if _, err := io.ReadFull(control, portBytes[:]); err != nil {
		return fail(fmt.Errorf("read SOCKS UDP relay port: %w", err))
	}
	relayPort := int(binary.BigEndian.Uint16(portBytes[:]))
	if relayHost == "" || net.ParseIP(relayHost) != nil && net.ParseIP(relayHost).IsUnspecified() {
		relayHost, _, err = net.SplitHostPort(config.address)
		if err != nil {
			return fail(fmt.Errorf("invalid SOCKS proxy address: %w", err))
		}
	}
	if relayPort == 0 {
		return fail(errors.New("SOCKS proxy returned an invalid UDP relay port"))
	}
	relayAddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(relayHost, strconv.Itoa(relayPort)))
	if err != nil {
		return fail(fmt.Errorf("resolve SOCKS UDP relay: %w", err))
	}
	udp, err := net.DialUDP("udp", nil, relayAddr)
	if err != nil {
		return fail(fmt.Errorf("open SOCKS UDP relay socket: %w", err))
	}
	if err := control.SetDeadline(time.Time{}); err != nil {
		_ = udp.Close()
		return fail(fmt.Errorf("clear SOCKS handshake deadline: %w", err))
	}

	return &socksUdpConn{udp: udp, control: control, destination: destination}, nil
}

func negotiateSocks(control net.Conn, config *Config) error {
	methods := []byte{5, 1, 0}
	if config.username != "" {
		methods = []byte{5, 1, 2}
	}
	if _, err := control.Write(methods); err != nil {
		return fmt.Errorf("negotiate SOCKS authentication: %w", err)
	}
	response := make([]byte, 2)
	if _, err := io.ReadFull(control, response); err != nil {
		return fmt.Errorf("read SOCKS authentication selection: %w", err)
	}
	if response[0] != 5 {
		return errors.New("SOCKS proxy returned an invalid authentication response")
	}
	switch response[1] {
	case 0:
		return nil
	case 2:
		if config.username == "" {
			return errors.New("SOCKS proxy requires credentials; set them in SOCKS_PROXY")
		}
		request := []byte{1, byte(len(config.username))}
		request = append(request, config.username...)
		request = append(request, byte(len(config.password)))
		request = append(request, config.password...)
		if _, err := control.Write(request); err != nil {
			return fmt.Errorf("send SOCKS credentials: %w", err)
		}
		if _, err := io.ReadFull(control, response); err != nil {
			return fmt.Errorf("read SOCKS authentication result: %w", err)
		}
		if response[0] != 1 || response[1] != 0 {
			return errors.New("SOCKS proxy rejected the supplied credentials")
		}
		return nil
	default:
		return fmt.Errorf("SOCKS proxy selected unsupported authentication method %d", response[1])
	}
}

func readSocksAddress(reader io.Reader, atyp byte) (string, error) {
	switch atyp {
	case 1:
		address := make([]byte, net.IPv4len)
		if _, err := io.ReadFull(reader, address); err != nil {
			return "", err
		}
		return net.IP(address).String(), nil
	case 3:
		length := []byte{0}
		if _, err := io.ReadFull(reader, length); err != nil {
			return "", err
		}
		address := make([]byte, int(length[0]))
		if _, err := io.ReadFull(reader, address); err != nil {
			return "", err
		}
		return string(address), nil
	case 4:
		address := make([]byte, net.IPv6len)
		if _, err := io.ReadFull(reader, address); err != nil {
			return "", err
		}
		return net.IP(address).String(), nil
	default:
		return "", fmt.Errorf("unsupported SOCKS address type %d", atyp)
	}
}

type socksUdpConn struct {
	udp         *net.UDPConn
	control     net.Conn
	destination *net.UDPAddr
	closeOnce   sync.Once
}

func (c *socksUdpConn) Read(packet []byte) (int, error) {
	buffer := make([]byte, math.MaxUint16)
	n, err := c.udp.Read(buffer)
	if err != nil {
		return 0, err
	}
	payloadOffset, err := socksUdpPayloadOffset(buffer[:n])
	if err != nil {
		return 0, err
	}
	return copy(packet, buffer[payloadOffset:n]), nil
}

func (c *socksUdpConn) Write(packet []byte) (int, error) {
	if c.destination == nil || c.destination.Port < 1 || c.destination.Port > math.MaxUint16 {
		return 0, errors.New("invalid SOCKS UDP destination")
	}
	frame := make([]byte, 0, len(packet)+22)
	frame = append(frame, 0, 0, 0) // RSV and FRAG
	ip := c.destination.IP
	if ipv4 := ip.To4(); ipv4 != nil {
		frame = append(frame, 1)
		frame = append(frame, ipv4...)
	} else if ipv6 := ip.To16(); ipv6 != nil {
		frame = append(frame, 4)
		frame = append(frame, ipv6...)
	} else {
		return 0, errors.New("SOCKS UDP destination must have an IP address")
	}
	frame = binary.BigEndian.AppendUint16(frame, uint16(c.destination.Port))
	frame = append(frame, packet...)
	n, err := c.udp.Write(frame)
	if err != nil {
		return 0, err
	}
	if n != len(frame) {
		return 0, io.ErrShortWrite
	}
	return len(packet), nil
}

func socksUdpPayloadOffset(packet []byte) (int, error) {
	if len(packet) < 4 || packet[0] != 0 || packet[1] != 0 {
		return 0, errors.New("invalid SOCKS UDP packet header")
	}
	if packet[2] != 0 {
		return 0, errors.New("fragmented SOCKS UDP packets are not supported")
	}
	offset := 4
	switch packet[3] {
	case 1:
		offset += net.IPv4len
	case 3:
		if len(packet) <= offset {
			return 0, io.ErrUnexpectedEOF
		}
		offset += 1 + int(packet[offset])
	case 4:
		offset += net.IPv6len
	default:
		return 0, fmt.Errorf("unsupported SOCKS UDP address type %d", packet[3])
	}
	offset += 2 // destination port
	if len(packet) < offset {
		return 0, io.ErrUnexpectedEOF
	}
	return offset, nil
}

func (c *socksUdpConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.udp.Close()
		_ = c.control.Close()
	})
	return err
}

func (c *socksUdpConn) LocalAddr() net.Addr                { return c.udp.LocalAddr() }
func (c *socksUdpConn) RemoteAddr() net.Addr               { return c.udp.RemoteAddr() }
func (c *socksUdpConn) SetDeadline(t time.Time) error      { return c.udp.SetDeadline(t) }
func (c *socksUdpConn) SetReadDeadline(t time.Time) error  { return c.udp.SetReadDeadline(t) }
func (c *socksUdpConn) SetWriteDeadline(t time.Time) error { return c.udp.SetWriteDeadline(t) }
