package utils

import (
	"fmt"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
)

func CloneUDPAddr(addr *net.UDPAddr) *net.UDPAddr {
	return &net.UDPAddr{IP: append(net.IP(nil), addr.IP...), Port: addr.Port, Zone: addr.Zone}
}

func Env(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func EnvPort(key, fallback string) (int, error) {
	value := Env(key, fallback)
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > math.MaxUint16 {
		return 0, fmt.Errorf("%s is invalid port", key)
	}
	return port, nil
}

// EnvBandwidthLimit returns the configured bandwidth limit in bytes per second.
// An unset or zero value disables limiting. Unit suffixes are decimal bits per
// second (bps, kbps, Mbps, Gbps); a value without a suffix is bytes per second.
func EnvBandwidthLimit(key string) (float64, error) {
	envRawValue, exists := os.LookupEnv(key)
	if !exists {
		return 0, nil
	}
	value := strings.TrimSpace(envRawValue)
	if value == "" {
		return 0, nil
	}

	i := 0
	for i < len(value) && (value[i] >= '0' && value[i] <= '9' || value[i] == '.') {
		i++
	}
	if i == 0 {
		return 0, fmt.Errorf("%s is invalid bandwidth limit", key)
	}
	amount, err := strconv.ParseFloat(value[:i], 64)
	if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
		return 0, fmt.Errorf("%s is invalid bandwidth limit", key)
	}

	multiplier := 1.0 // Bare values are bytes per second.
	switch strings.ToLower(strings.TrimSpace(value[i:])) {
	case "":
	case "bps":
		multiplier = 1.0 / 8
	case "kbps":
		multiplier = 1_000.0 / 8
	case "mbps":
		multiplier = 1_000_000.0 / 8
	case "gbps":
		multiplier = 1_000_000_000.0 / 8
	default:
		return 0, fmt.Errorf("%s has unsupported bandwidth unit", key)
	}

	limit := amount * multiplier
	if math.IsInf(limit, 0) {
		return 0, fmt.Errorf("%s is invalid bandwidth limit", key)
	}
	return limit, nil
}
