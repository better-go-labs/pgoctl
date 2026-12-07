package config

import (
	"fmt"
	"os"
	"strconv"
)

// Config holds all runtime configuration for the face-gallery service.
// Loaded once at startup; the process exits on any missing required value.
type Config struct {
	// --- face engine ---
	FaceEngineAddr string  // FACEENGINE_ADDR (default "127.0.0.1:9000")
	StrictThreshold float64 // STRICT_THRESHOLD: cosine similarity for auto-match
	Borderline      float64 // BORDERLINE: lower bound of the one-tap confirm zone
	VectorSearchK   int     // VECTOR_SEARCH_K: pgvector candidate limit per query

	// --- object store (R2) ---
	R2AccountID string
	R2AccessKey string
	R2Secret    string
	R2Bucket    string

	// --- database ---
	DatabaseURL string

	// --- auth ---
	JWTSecret string
}

// Load reads configuration from environment variables and fails closed:
// any missing required value causes an immediate non-zero exit.
func Load() (*Config, error) {
	c := &Config{
		// defaults for non-secret tunables (from P0 spike)
		FaceEngineAddr:  envOr("FACEENGINE_ADDR", "127.0.0.1:9000"),
		StrictThreshold: envFloat("STRICT_THRESHOLD", 0.68),
		Borderline:      envFloat("BORDERLINE", 0.52),
		VectorSearchK:   envInt("VECTOR_SEARCH_K", 500),
	}

	// required secrets
	var missing []string
	for _, kv := range []struct {
		key string
		dst *string
	}{
		{"R2_ACCOUNT_ID", &c.R2AccountID},
		{"R2_ACCESS_KEY", &c.R2AccessKey},
		{"R2_SECRET", &c.R2Secret},
		{"R2_BUCKET", &c.R2Bucket},
		{"DATABASE_URL", &c.DatabaseURL},
		{"JWT_SECRET", &c.JWTSecret},
	} {
		v := os.Getenv(kv.key)
		if v == "" {
			missing = append(missing, kv.key)
			continue
		}
		*kv.dst = v
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("config: missing required env vars: %v", missing)
	}

	if c.StrictThreshold <= c.Borderline {
		return nil, fmt.Errorf("config: STRICT_THRESHOLD (%.4f) must be > BORDERLINE (%.4f)",
			c.StrictThreshold, c.Borderline)
	}

	return c, nil
}

// MaxCosineDist converts a cosine-similarity threshold to the cosine distance
// value used by pgvector's <=> operator: dist = 1 - similarity.
func (c *Config) MaxCosineDist() float64 {
	return 1.0 - c.Borderline
}

// StrictCosineDist is the distance boundary for the auto-match zone.
func (c *Config) StrictCosineDist() float64 {
	return 1.0 - c.StrictThreshold
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envFloat(key string, def float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def
	}
	return f
}

func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
