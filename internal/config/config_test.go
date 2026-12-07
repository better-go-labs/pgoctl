package config

import (
	"testing"
)

func TestLoad_DefaultThresholds(t *testing.T) {
	// set required secrets to avoid missing-var failure
	t.Setenv("R2_ACCOUNT_ID", "x")
	t.Setenv("R2_ACCESS_KEY", "x")
	t.Setenv("R2_SECRET", "x")
	t.Setenv("R2_BUCKET", "x")
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("JWT_SECRET", "s3cret")

	c, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if c.StrictThreshold != 0.68 {
		t.Errorf("StrictThreshold: got %v, want 0.68", c.StrictThreshold)
	}
	if c.Borderline != 0.52 {
		t.Errorf("Borderline: got %v, want 0.52", c.Borderline)
	}
	if c.VectorSearchK != 500 {
		t.Errorf("VectorSearchK: got %v, want 500", c.VectorSearchK)
	}
}

func TestLoad_ThresholdOverride(t *testing.T) {
	t.Setenv("R2_ACCOUNT_ID", "x")
	t.Setenv("R2_ACCESS_KEY", "x")
	t.Setenv("R2_SECRET", "x")
	t.Setenv("R2_BUCKET", "x")
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("JWT_SECRET", "s3cret")
	t.Setenv("STRICT_THRESHOLD", "0.72")
	t.Setenv("BORDERLINE", "0.55")
	t.Setenv("VECTOR_SEARCH_K", "1000")

	c, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if c.StrictThreshold != 0.72 {
		t.Errorf("StrictThreshold override: got %v, want 0.72", c.StrictThreshold)
	}
	if c.Borderline != 0.55 {
		t.Errorf("Borderline override: got %v, want 0.55", c.Borderline)
	}
	if c.VectorSearchK != 1000 {
		t.Errorf("VectorSearchK override: got %v, want 1000", c.VectorSearchK)
	}
}

func TestLoad_FailsClosed_MissingSecrets(t *testing.T) {
	// no env vars set
	_, err := Load()
	if err == nil {
		t.Fatal("expected error for missing secrets, got nil")
	}
}

func TestLoad_FailsClosed_InvalidThresholdOrder(t *testing.T) {
	t.Setenv("R2_ACCOUNT_ID", "x")
	t.Setenv("R2_ACCESS_KEY", "x")
	t.Setenv("R2_SECRET", "x")
	t.Setenv("R2_BUCKET", "x")
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("JWT_SECRET", "s3cret")
	// STRICT must be > BORDERLINE
	t.Setenv("STRICT_THRESHOLD", "0.50")
	t.Setenv("BORDERLINE", "0.60")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error when STRICT <= BORDERLINE, got nil")
	}
}

func TestMaxCosineDist(t *testing.T) {
	c := &Config{StrictThreshold: 0.68, Borderline: 0.52}
	wantStrict := 0.32
	wantBorderline := 0.48
	if got := c.StrictCosineDist(); abs(got-wantStrict) > 1e-9 {
		t.Errorf("StrictCosineDist: got %v, want %v", got, wantStrict)
	}
	if got := c.MaxCosineDist(); abs(got-wantBorderline) > 1e-9 {
		t.Errorf("MaxCosineDist: got %v, want %v", got, wantBorderline)
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
