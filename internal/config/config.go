// Package config loads BidWave's runtime configuration from environment
// variables (optionally seeded from a .env file in local development).
package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all tunables for the server.
type Config struct {
	Port              string
	DatabaseURL       string
	JWTSecret         []byte
	JWTTTL            time.Duration
	AntiSnipeWindow   time.Duration // if a bid lands within this long of the end, extend
	AntiSnipeExtend   time.Duration // how far the end time is pushed out
}

// Load reads configuration from the environment. It first tries to populate
// os.Environ from a .env file (if present) without overriding variables that
// are already set, then reads everything via os.Getenv.
func Load() Config {
	loadDotEnv(".env")

	return Config{
		Port:            getEnv("PORT", "8080"),
		DatabaseURL:     getEnv("DATABASE_URL", "postgres://bidwave:bidwave_pw_2026@localhost:5432/bidwave?sslmode=disable"),
		JWTSecret:       []byte(getEnv("JWT_SECRET", "dev-secret-change-me")),
		JWTTTL:          getDurationSeconds("JWT_TTL_SECONDS", 24*3600),
		AntiSnipeWindow: getDurationSeconds("ANTI_SNIPE_WINDOW_SECONDS", 30),
		AntiSnipeExtend: getDurationSeconds("ANTI_SNIPE_EXTEND_SECONDS", 30),
	}
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getDurationSeconds(key string, defSeconds int) time.Duration {
	v := getEnv(key, "")
	if v == "" {
		return time.Duration(defSeconds) * time.Second
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return time.Duration(defSeconds) * time.Second
	}
	return time.Duration(n) * time.Second
}

// loadDotEnv performs a minimal KEY=VALUE .env parse. Missing file is a no-op.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.Trim(strings.TrimSpace(parts[1]), `"'`)
		if _, exists := os.LookupEnv(key); !exists {
			os.Setenv(key, val)
		}
	}
}
