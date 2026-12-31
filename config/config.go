// Package config loads settings from the environment and an optional .env file.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds the runtime settings for the application.
type Config struct {
	TorrentRetryDelay    time.Duration
	WindscribeAuthHash   string
	WindscribeRetryDelay time.Duration
	WindscribeExtraDelay time.Duration
	CheckInterval        time.Duration
	RenewAt              *TimeOfDay

	DelugeURL      string
	DelugePassword string
	DelugeHostID   string

	QBittorrentURL    string
	QBittorrentAPIKey string

	TransmissionURL      string
	TransmissionUsername string
	TransmissionPassword string

	GluetunURL     string
	GluetunAPIKey  string
	GluetunRestart bool
}

// TimeOfDay is a wall clock time in the local time zone.
type TimeOfDay struct {
	Hour, Minute int
}

// HasDeluge reports whether Deluge is configured.
func (c *Config) HasDeluge() bool { return c.DelugeURL != "" }

// HasQBittorrent reports whether qBittorrent is configured.
func (c *Config) HasQBittorrent() bool { return c.QBittorrentURL != "" }

// HasTransmission reports whether Transmission is configured.
func (c *Config) HasTransmission() bool { return c.TransmissionURL != "" }

// HasGluetun reports whether Gluetun is configured.
func (c *Config) HasGluetun() bool { return c.GluetunURL != "" }

// Load reads any present .env file (existing environment variables win) and
// builds a Config, failing on missing required variables or invalid numbers.
func Load(path string) (*Config, error) {
	if err := loadDotEnv(path); err != nil {
		return nil, err
	}

	cfg := Config{
		WindscribeAuthHash:   os.Getenv("WINDSCRIBE_AUTH_HASH"),
		DelugeURL:            os.Getenv("DELUGE_URL"),
		DelugePassword:       os.Getenv("DELUGE_PASSWORD"),
		DelugeHostID:         os.Getenv("DELUGE_HOST_ID"),
		QBittorrentURL:       os.Getenv("QBITTORRENT_URL"),
		QBittorrentAPIKey:    os.Getenv("QBITTORRENT_API_KEY"),
		TransmissionURL:      os.Getenv("TRANSMISSION_URL"),
		TransmissionUsername: os.Getenv("TRANSMISSION_USERNAME"),
		TransmissionPassword: os.Getenv("TRANSMISSION_PASSWORD"),
		GluetunURL:           os.Getenv("GLUETUN_URL"),
		GluetunAPIKey:        os.Getenv("GLUETUN_API_KEY"),
	}

	if cfg.WindscribeAuthHash == "" {
		return nil, errors.New("missing environment variable WINDSCRIBE_AUTH_HASH")
	}
	if !cfg.HasDeluge() && !cfg.HasQBittorrent() && !cfg.HasTransmission() && !cfg.HasGluetun() {
		return nil, errors.New("at least one of DELUGE_URL, QBITTORRENT_URL, TRANSMISSION_URL or GLUETUN_URL must be set")
	}
	if cfg.HasDeluge() && cfg.DelugePassword == "" {
		return nil, errors.New("DELUGE_PASSWORD is required when DELUGE_URL is set")
	}
	if cfg.HasQBittorrent() && cfg.QBittorrentAPIKey == "" {
		return nil, errors.New("QBITTORRENT_API_KEY is required when QBITTORRENT_URL is set")
	}
	if cfg.HasTransmission() && (cfg.TransmissionUsername == "" || cfg.TransmissionPassword == "") {
		return nil, errors.New("TRANSMISSION_USERNAME and TRANSMISSION_PASSWORD are required when TRANSMISSION_URL is set")
	}
	if cfg.HasGluetun() && cfg.GluetunAPIKey == "" {
		return nil, errors.New("GLUETUN_API_KEY is required when GLUETUN_URL is set")
	}

	var err error
	if cfg.GluetunRestart, err = envBool("GLUETUN_RESTART", false); err != nil {
		return nil, err
	}
	if cfg.GluetunRestart && !cfg.HasGluetun() {
		return nil, errors.New("GLUETUN_RESTART requires GLUETUN_URL to be set")
	}
	if cfg.TorrentRetryDelay, err = envDurationMs("TORRENT_RETRY_DELAY", 5*60*1000); err != nil {
		return nil, err
	}
	if cfg.WindscribeRetryDelay, err = envDurationMs("WINDSCRIBE_RETRY_DELAY", 60*60*1000); err != nil {
		return nil, err
	}
	if cfg.WindscribeExtraDelay, err = envDurationMs("WINDSCRIBE_EXTRA_DELAY", 60*1000); err != nil {
		return nil, err
	}
	if cfg.TorrentRetryDelay < 10*time.Second {
		return nil, errors.New("TORRENT_RETRY_DELAY must be at least 10000 (10 seconds)")
	}
	if cfg.WindscribeRetryDelay < time.Minute {
		return nil, errors.New("WINDSCRIBE_RETRY_DELAY must be at least 60000 (1 minute)")
	}
	if cfg.WindscribeExtraDelay < 0 {
		return nil, errors.New("WINDSCRIBE_EXTRA_DELAY must not be negative")
	}
	if cfg.CheckInterval, err = envCheckInterval("CHECK_INTERVAL", 5*time.Minute); err != nil {
		return nil, err
	}
	if cfg.RenewAt, err = envTimeOfDay("RENEW_AT"); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// envCheckInterval reads a duration such as "5m" or "1h". 0 disables checks.
func envCheckInterval(name string, def time.Duration) (time.Duration, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("environment variable %s must be a duration such as 5m: %v", name, err)
	}
	if d != 0 && d < 10*time.Second {
		return 0, fmt.Errorf("environment variable %s must be 0 or at least 10s", name)
	}
	return d, nil
}

// envTimeOfDay reads a 24 hour HH:MM time, returning nil when it is not set.
func envTimeOfDay(name string) (*TimeOfDay, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse("15:04", raw)
	if err != nil {
		return nil, fmt.Errorf("environment variable %s must be a time such as 04:30: %v", name, err)
	}
	return &TimeOfDay{Hour: t.Hour(), Minute: t.Minute()}, nil
}

func envDurationMs(name string, def int64) (time.Duration, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return time.Duration(def) * time.Millisecond, nil
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("environment variable %s must be an integer number of milliseconds: %v", name, err)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func envBool(name string, def bool) (bool, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("environment variable %s must be a boolean: %v", name, err)
	}
	return v, nil
}

// loadDotEnv applies KEY=VALUE lines from path as environment variables
// without overriding values that are already set. Missing files are ignored.
func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %v", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if os.Getenv(key) == "" {
			os.Setenv(key, value)
		}
	}
	return scanner.Err()
}
