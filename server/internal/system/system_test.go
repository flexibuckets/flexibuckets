package system

import "testing"

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.2.10", "1.2.9", true}, {"v2.0.0", "1.9.9", true}, {"1.2.9", "1.2.10", false}, {"1.0.0", "1.0.0", false},
		{"2.0.0", "2.0.0-rc.1", true}, {"2.0.0-rc.2", "2.0.0-rc.1", true}, {"2.0.0-rc.1", "2.0.0", false},
		{"2.0.0-rc.10", "2.0.0-rc.9", true}, {"2.0.0-beta", "2.0.0-alpha", true}, {"2.0.0-dev", "2.0.0", false},
		{"v2.0.01", "2.0.0", true}, {"2.0.01", "2.0.01", false}, {"2.0.1", "2.0.01", false}, {"2.0.02", "2.0.01", true},
		{"2.1", "2.0.5", true}, {"latest", "1.0.0", false}, {"1.0.0", "garbage", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
