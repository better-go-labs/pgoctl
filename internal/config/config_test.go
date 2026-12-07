package config

import (
	"testing"
)

func setSecrets(t *testing.T) {
	t.Helper()
	t.Setenv("R2_ACCOUNT_ID", "x")
	t.Setenv("R2_ACCESS_KEY", "x")
	t.Setenv("R2_SECRET", "x")
	t.Setenv("R2_BUCKET", "x")
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("JWT_SECRET", "s3cret")
}

func clearTunables(t *testing.T) {
	t.Helper()
	t.Setenv("STRICT_THRESHOLD", "")
	t.Setenv("BORDERLINE", "")
	t.Setenv("VECTOR_SEARCH_K", "")
}

func TestLoad_DefaultThresholds(t *testing.T) {
	setSecrets(t)
	clearTunables(t)

	c, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if c.StrictThreshold != 0.82 {
		t.Errorf("StrictThreshold: got %v, want 0.82", c.StrictThreshold)
	}
	if c.Borderline != 0.37 {
		t.Errorf("Borderline: got %v, want 0.37", c.Borderline)
	}
	if c.VectorSearchK != 500 {
		t.Errorf("VectorSearchK: got %v, want 500", c.VectorSearchK)
	}
}

func TestLoad_ThresholdOverride(t *testing.T) {
	setSecrets(t)
	t.Setenv("STRICT_THRESHOLD", "0.85")
	t.Setenv("BORDERLINE", "0.40")
	t.Setenv("VECTOR_SEARCH_K", "1000")

	c, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if c.StrictThreshold != 0.85 {
		t.Errorf("StrictThreshold override: got %v, want 0.85", c.StrictThreshold)
	}
	if c.Borderline != 0.40 {
		t.Errorf("Borderline override: got %v, want 0.40", c.Borderline)
	}
	if c.VectorSearchK != 1000 {
		t.Errorf("VectorSearchK override: got %v, want 1000", c.VectorSearchK)
	}
}

func TestLoad_FailsClosed_MissingSecrets(t *testing.T) {
	clearTunables(t)
	_, err := Load()
	if err == nil {
		t.Fatal("expected error for missing secrets, got nil")
	}
}

func TestLoad_FailsClosed_InvalidThresholdOrder(t *testing.T) {
	setSecrets(t)
	t.Setenv("STRICT_THRESHOLD", "0.50")
	t.Setenv("BORDERLINE", "0.60")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error when STRICT <= BORDERLINE, got nil")
	}
}

func TestLoad_FailsClosed_UnparsableTunable(t *testing.T) {
	setSecrets(t)
	t.Setenv("STRICT_THRESHOLD", "high")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for non-numeric STRICT_THRESHOLD, got nil")
	}
}

func TestLoad_FailsClosed_OutOfRange(t *testing.T) {
	setSecrets(t)
	t.Setenv("STRICT_THRESHOLD", "1.5")
	t.Setenv("BORDERLINE", "0.37")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for STRICT_THRESHOLD out of (0,1), got nil")
	}
}

func TestMaxCosineDist(t *testing.T) {
	c := &Config{StrictThreshold: 0.82, Borderline: 0.37}
	wantStrict := 0.18
	wantBorderline := 0.63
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
