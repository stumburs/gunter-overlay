package updater

import "testing"

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"v1.0.0", "v1.0.0", 0},
		{"1.0.0", "v1.0.0", 0},
		{"v1.0.1", "v1.0.0", 1},
		{"v1.1.0", "v1.0.9", 1},
		{"v2.0.0", "v1.99.99", 1},
		{"v1.0.0", "v1.0.0-rc.1", 1},
		{"v1.0.0-alpha", "v1.0.0-alpha.1", -1},
		{"v1.0.0-alpha.1", "v1.0.0-alpha.beta", -1},
		{"v1.0.0-alpha.beta", "v1.0.0-beta", -1},
		{"v1.0.0-beta.2", "v1.0.0-beta.11", -1},
		{"v1.0.0-rc.1", "v1.0.0", -1},
		{"v1.0.0+build.1", "v1.0.0+build.2", 0},
		{"0.1.0-dev", "v0.1.0", -1},
	}
	for _, tc := range tests {
		got, err := compareSemver(tc.a, tc.b)
		if err != nil {
			t.Errorf("compareSemver(%q, %q) returned error: %v", tc.a, tc.b, err)
			continue
		}
		if got != tc.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseSemverInvalid(t *testing.T) {
	invalid := []string{"", "v", "1.2", "1.2.3.4", "v1.2.x", "01.2.3", "1.2.3-", "1.2.3+", "1.2.3-01", "1.2.3-rc..1"}
	for _, s := range invalid {
		if _, err := parseSemver(s); err == nil {
			t.Errorf("parseSemver(%q) succeeded, want error", s)
		}
	}
}
