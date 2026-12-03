// Package config reads settings from environment variables, each with a working default.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTPPort        int           // HTTP_PORT
	DBName          string        // DB_NAME: name of the in-memory database
	DBFile          string        // DB_FILE: store the database in this file instead of memory; empty = memory
	RequestTimeout  time.Duration // REQUEST_TIMEOUT: deadline of each HTTP request
	ShutdownTimeout time.Duration // SHUTDOWN_TIMEOUT: how long in-flight requests may finish on stop
	Retention       time.Duration // RETENTION: finished orders older than this are deleted
	JanitorInterval time.Duration // JANITOR_INTERVAL: how often the retention sweep runs
	SeedFile        string        // SEED_FILE: restaurant definition loaded at start; empty = none
}

func Load() (*Config, error) {
	c := &Config{}
	var err error
	if c.HTTPPort, err = intEnv("HTTP_PORT", 8080); err != nil {
		return nil, err
	}
	c.DBName = strEnv("DB_NAME", "moonwalk")
	c.DBFile = strEnv("DB_FILE", "")
	if c.RequestTimeout, err = durEnv("REQUEST_TIMEOUT", 5*time.Second); err != nil {
		return nil, err
	}
	if c.ShutdownTimeout, err = durEnv("SHUTDOWN_TIMEOUT", 10*time.Second); err != nil {
		return nil, err
	}
	if c.Retention, err = durEnv("RETENTION", 24*time.Hour); err != nil {
		return nil, err
	}
	if c.JanitorInterval, err = durEnv("JANITOR_INTERVAL", 10*time.Minute); err != nil {
		return nil, err
	}
	c.SeedFile = strEnv("SEED_FILE", "configs/moonwalk.json")

	if c.RequestTimeout <= 0 || c.ShutdownTimeout <= 0 || c.Retention <= 0 || c.JanitorInterval <= 0 {
		return nil, fmt.Errorf("REQUEST_TIMEOUT, SHUTDOWN_TIMEOUT, RETENTION and JANITOR_INTERVAL must be positive")
	}
	return c, nil
}

func strEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func intEnv(key string, def int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return n, nil
}

func durEnv(key string, def time.Duration) (time.Duration, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return d, nil
}
