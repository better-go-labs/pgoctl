package config

import (
	"fmt"
	"os"
	"strconv"
)

// Config holds all runtime configuration for the face-gallery service.
// Loaded once at startup; the process exits on any missing or malformed value.
type Config struct {
	// --- face engine ---
	FaceEngineAddr  string  // FACEENGINE_ADDR (default "127.0.0.1:9000")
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

// Default thresholds come from the measured DC-2 spike (LFW, 1:N retrieval).
// They are a conservative starting point, NOT final; re-validate on the real,
// consented event sample before locking. See spikes/dc2-face-threshold/SPIKE.md.
const (
	defaultStrictThreshold = 0.82
	defaultBorderline      = 0.37
	defaultVectorSearchK   = 500
)

// Load reads configuration from environment variables and fails closed:
// any missing required value or malformed tunable causes a non-zero return.
func Load() (*Config, error) {
	c := &Config{
		FaceEngineAddr: envOr("FACEENGINE_ADDR", "127.0.0.1:9000"),
	}

	var err error
	if c.StrictThreshold, err = envFloat("STRICT_THRESHOLD", defaultStrictThreshold); err != nil {
		return nil, err
	}
	if c.Borderline, err = envFloat("BORDERLINE", defaultBorderline); err != nil {
		return nil, err
	}
	if c.VectorSearchK, err = envInt("VECTOR_SEARCH_K", defaultVectorSearchK); err != nil {
		return nil, err
	}

	// Fail closed before parsing further: a bad threshold must never silently
	// fall back to a default, because the defaults govern a privacy decision.
	if err := validateThresholds(c); err != nil {
		return nil, err
	}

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

	return c, nil
}

func validateThresholds(c *Config) error {
	if c.Borderline <= 0 || c.Borderline >= 1 {
		return fmt.Errorf("config: BORDERLINE (%.4f) must be in (0,1)", c.Borderline)
	}
	if c.StrictThreshold <= 0 || c.StrictThreshold >= 1 {
		return fmt.Errorf("config: STRICT_THRESHOLD (%.4f) must be in (0,1)", c.StrictThreshold)
	}
	if c.StrictThreshold <= c.Borderline {
		return fmt.Errorf("config: STRICT_THRESHOLD (%.4f) must be > BORDERLINE (%.4f)",
			c.StrictThreshold, c.Borderline)
	}
	if c.VectorSearchK < 1 {
		return fmt.Errorf("config: VECTOR_SEARCH_K (%d) must be >= 1", c.VectorSearchK)
	}
	return nil
}

// MaxCosineDist is the loosest distance still queried from pgvector, derived
// from BORDERLINE: dist = 1 - similarity. Rows beyond this are never surfaced.
func (c *Config) MaxCosineDist() float64 {
	return 1.0 - c.Borderline
}

// StrictCosineDist is the distance boundary for the auto-match (no-confirm) zone.
func (c *Config) StrictCosineDist() float64 {
	return 1.0 - c.StrictThreshold
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envFloat(key string, def float64) (float64, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("config: %s=%q is not a number", key, v)
	}
	return f, nil
}

func envInt(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("config: %s=%q is not an integer", key, v)
	}
	return n, nil
}
