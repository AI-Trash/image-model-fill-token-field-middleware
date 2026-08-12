package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

const (
	defaultUpstreamBaseURL = "https://generativelanguage.googleapis.com"
	defaultListenAddr      = ":8080"
)

type Config struct {
	ListenAddr                    string
	UpstreamBaseURL               string
	UpstreamAPIKey                string
	MaxRequestBodyBytes           int64
	MaxResponseBodyBytes          int64
	MaxSSEEventBytes              int
	ReadHeaderTimeout             time.Duration
	IdleTimeout                   time.Duration
	UpstreamDialTimeout           time.Duration
	UpstreamResponseHeaderTimeout time.Duration
	ShutdownTimeout               time.Duration
	LogLevel                      string
}

func Default() Config {
	return Config{
		ListenAddr:                    defaultListenAddr,
		UpstreamBaseURL:               defaultUpstreamBaseURL,
		MaxRequestBodyBytes:           32 << 20,
		MaxResponseBodyBytes:          64 << 20,
		MaxSSEEventBytes:              64 << 20,
		ReadHeaderTimeout:             10 * time.Second,
		IdleTimeout:                   120 * time.Second,
		UpstreamDialTimeout:           10 * time.Second,
		UpstreamResponseHeaderTimeout: 30 * time.Second,
		ShutdownTimeout:               10 * time.Second,
		LogLevel:                      "info",
	}
}

func Load() (Config, error) {
	config := Default()
	config.ListenAddr = stringEnv("LISTEN_ADDR", config.ListenAddr)
	config.UpstreamBaseURL = stringEnv("UPSTREAM_BASE_URL", config.UpstreamBaseURL)
	config.UpstreamAPIKey = os.Getenv("UPSTREAM_API_KEY")
	config.LogLevel = stringEnv("LOG_LEVEL", config.LogLevel)

	var err error
	if config.MaxRequestBodyBytes, err = int64Env("MAX_REQUEST_BODY_BYTES", config.MaxRequestBodyBytes); err != nil {
		return Config{}, err
	}
	if config.MaxResponseBodyBytes, err = int64Env("MAX_RESPONSE_BODY_BYTES", config.MaxResponseBodyBytes); err != nil {
		return Config{}, err
	}
	if config.MaxSSEEventBytes, err = intEnv("MAX_SSE_EVENT_BYTES", config.MaxSSEEventBytes); err != nil {
		return Config{}, err
	}
	if config.ReadHeaderTimeout, err = durationEnv("READ_HEADER_TIMEOUT", config.ReadHeaderTimeout); err != nil {
		return Config{}, err
	}
	if config.IdleTimeout, err = durationEnv("IDLE_TIMEOUT", config.IdleTimeout); err != nil {
		return Config{}, err
	}
	if config.UpstreamDialTimeout, err = durationEnv("UPSTREAM_DIAL_TIMEOUT", config.UpstreamDialTimeout); err != nil {
		return Config{}, err
	}
	if config.UpstreamResponseHeaderTimeout, err = durationEnv(
		"UPSTREAM_RESPONSE_HEADER_TIMEOUT", config.UpstreamResponseHeaderTimeout,
	); err != nil {
		return Config{}, err
	}
	if config.ShutdownTimeout, err = durationEnv("SHUTDOWN_TIMEOUT", config.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	return config, nil
}

func stringEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}

func int64Env(key string, fallback int64) (int64, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return parsed, nil
}

func intEnv(key string, fallback int) (int, error) {
	value, err := int64Env(key, int64(fallback))
	if err != nil {
		return 0, err
	}
	if value > int64(^uint(0)>>1) {
		return 0, fmt.Errorf("%s exceeds the platform integer limit", key)
	}
	return int(value), nil
}

func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed < 1 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return parsed, nil
}
