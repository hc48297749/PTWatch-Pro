package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Config is resolved in the required order: environment, config file, defaults.
// DatabaseDriver is intentionally explicit so PostgreSQL/MySQL can be added
// without changing the user-facing configuration contract.
type Config struct {
	DataDir              string `json:"data_dir"`
	Listen               string `json:"listen"`
	DatabaseDriver       string `json:"database_driver"`
	DatabaseDSN          string `json:"database_dsn"`
	Timezone             string `json:"timezone"`
	CollectionMinutes    int    `json:"collection_minutes"`
	HistoryRetentionDays int    `json:"history_retention_days"`
	LogLevel             string `json:"log_level"`
	LogMaxMB             int64  `json:"log_max_mb"`
	TrustProxy           bool   `json:"trust_proxy"`
	BasePath             string `json:"base_path"`
	OpenBrowser          bool   `json:"open_browser"`
}

func defaults() Config {
	data := "./data"
	if runtime.GOOS == "windows" {
		if root := strings.TrimSpace(os.Getenv("PROGRAMDATA")); root != "" {
			data = filepath.Join(root, "PTWatchPro")
		}
	}
	return Config{DataDir: data, Listen: ":8000", DatabaseDriver: "sqlite", Timezone: "Asia/Shanghai", CollectionMinutes: 60, HistoryRetentionDays: 365, LogLevel: "info", LogMaxMB: 20}
}

func Load() (Config, error) {
	c := defaults()
	if v := strings.TrimSpace(os.Getenv("PTWATCH_DATA")); v != "" {
		c.DataDir = v
	}
	configPath := strings.TrimSpace(os.Getenv("PTWATCH_CONFIG"))
	if configPath == "" {
		configPath = filepath.Join(c.DataDir, "config.json")
	}
	if b, err := os.ReadFile(configPath); err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("read config: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, err
	}

	setString := func(name string, dst *string) {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			*dst = v
		}
	}
	setInt := func(name string, dst *int) {
		if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && v > 0 {
			*dst = v
		}
	}
	setInt64 := func(name string, dst *int64) {
		if v, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(name)), 10, 64); err == nil && v > 0 {
			*dst = v
		}
	}
	setBool := func(name string, dst *bool) {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			if b, err := strconv.ParseBool(v); err == nil {
				*dst = b
			}
		}
	}
	setString("PTWATCH_DATA", &c.DataDir)
	setString("PTWATCH_LISTEN", &c.Listen)
	setString("PTWATCH_DATABASE_DRIVER", &c.DatabaseDriver)
	setString("PTWATCH_DATABASE_URL", &c.DatabaseDSN)
	setString("TZ", &c.Timezone)
	setString("PTWATCH_LOG_LEVEL", &c.LogLevel)
	setString("PTWATCH_BASE_PATH", &c.BasePath)
	setInt("PTWATCH_COLLECTION_MINUTES", &c.CollectionMinutes)
	setInt("PTWATCH_HISTORY_RETENTION_DAYS", &c.HistoryRetentionDays)
	setInt64("PTWATCH_LOG_MAX_MB", &c.LogMaxMB)
	setBool("PTWATCH_TRUST_PROXY", &c.TrustProxy)
	setBool("PTWATCH_OPEN_BROWSER", &c.OpenBrowser)

	c.DataDir = filepath.Clean(c.DataDir)
	c.BasePath = normalizeBasePath(c.BasePath)
	if c.DatabaseDriver == "" {
		c.DatabaseDriver = "sqlite"
	}
	if c.DatabaseDSN == "" && c.DatabaseDriver == "sqlite" {
		c.DatabaseDSN = filepath.Join(c.DataDir, "ptwatch.db")
	}
	if c.DatabaseDriver != "sqlite" {
		return c, fmt.Errorf("database driver %q is reserved but not included in the single-user build; use sqlite", c.DatabaseDriver)
	}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return c, fmt.Errorf("invalid timezone %q: %w", c.Timezone, err)
	}
	time.Local = loc
	return c, nil
}

func normalizeBasePath(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "/" {
		return ""
	}
	if !strings.HasPrefix(v, "/") {
		v = "/" + v
	}
	return strings.TrimRight(v, "/")
}

func (c Config) PublicURL() string {
	host := c.Listen
	if strings.HasPrefix(host, ":") {
		host = "127.0.0.1" + host
	}
	if strings.HasPrefix(host, "0.0.0.0:") {
		host = "127.0.0.1:" + strings.TrimPrefix(host, "0.0.0.0:")
	}
	return "http://" + host + c.BasePath + "/"
}
