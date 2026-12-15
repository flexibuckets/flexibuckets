package config

import (
	"testing"
	"time"
)

func TestTrashRetention(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("ENCRYPTION_KEY", "k")
	for in, want := range map[string]time.Duration{
		"":    30 * 24 * time.Hour,
		"7d":  7 * 24 * time.Hour,
		"36h": 36 * time.Hour,
		"0":   0,
		"off": 0,
		"0d":  0,
	} {
		t.Setenv("TRASH_RETENTION", in)
		c, err := Load()
		if err != nil || c.TrashRetention != want {
			t.Errorf("TRASH_RETENTION=%q: %v, %v", in, c.TrashRetention, err)
		}
	}
	for _, bad := range []string{"10m", "-1d", "soon"} {
		t.Setenv("TRASH_RETENTION", bad)
		if _, err := Load(); err == nil {
			t.Errorf("TRASH_RETENTION=%q accepted", bad)
		}
	}
}
