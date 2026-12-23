package config

import (
	"fmt"
	"math"
	"os"
	"strconv"
)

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
