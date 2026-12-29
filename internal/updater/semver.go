package updater

import (
	"fmt"
	"strconv"
	"strings"
)

type semver struct {
	major      uint64
	minor      uint64
	patch      uint64
	prerelease []string
}

func parseSemver(raw string) (semver, error) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
		s = s[1:]
	}
	if s == "" {
		return semver{}, fmt.Errorf("invalid semver %q", raw)
	}

	// Build metadata is ignored for precedence.
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		build := s[idx+1:]
		if !validDotSeparatedIdentifiers(build, false) {
			return semver{}, fmt.Errorf("invalid semver %q", raw)
		}
		s = s[:idx]
	}

	var pre []string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		preStr := s[idx+1:]
		if !validDotSeparatedIdentifiers(preStr, true) {
			return semver{}, fmt.Errorf("invalid semver %q", raw)
		}
		pre = strings.Split(preStr, ".")
		s = s[:idx]
	}

	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, fmt.Errorf("invalid semver %q", raw)
	}

	var nums [3]uint64
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return semver{}, fmt.Errorf("invalid semver %q", raw)
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return semver{}, fmt.Errorf("invalid semver %q", raw)
			}
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return semver{}, fmt.Errorf("invalid semver %q", raw)
		}
		nums[i] = n
	}

	return semver{
		major:      nums[0],
		minor:      nums[1],
		patch:      nums[2],
		prerelease: pre,
	}, nil
}

func validDotSeparatedIdentifiers(s string, rejectNumericLeadingZeros bool) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		numeric := true
		for _, r := range id {
			switch {
			case r >= '0' && r <= '9':
			case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-':
				numeric = false
			default:
				return false
			}
		}
		if rejectNumericLeadingZeros && numeric && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

func compareSemver(aRaw, bRaw string) (int, error) {
	a, err := parseSemver(aRaw)
	if err != nil {
		return 0, err
	}
	b, err := parseSemver(bRaw)
	if err != nil {
		return 0, err
	}
	return a.compare(b), nil
}

func (a semver) compare(b semver) int {
	if c := compareUint64(a.major, b.major); c != 0 {
		return c
	}
	if c := compareUint64(a.minor, b.minor); c != 0 {
		return c
	}
	if c := compareUint64(a.patch, b.patch); c != 0 {
		return c
	}

	// A version without prerelease has higher precedence than one with it.
	if len(a.prerelease) == 0 && len(b.prerelease) == 0 {
		return 0
	}
	if len(a.prerelease) == 0 {
		return 1
	}
	if len(b.prerelease) == 0 {
		return -1
	}

	for i := 0; i < len(a.prerelease) && i < len(b.prerelease); i++ {
		if c := comparePrereleaseID(a.prerelease[i], b.prerelease[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a.prerelease) < len(b.prerelease):
		return -1
	case len(a.prerelease) > len(b.prerelease):
		return 1
	default:
		return 0
	}
}

func comparePrereleaseID(a, b string) int {
	if a == b {
		return 0
	}
	an, aErr := strconv.ParseUint(a, 10, 64)
	bn, bErr := strconv.ParseUint(b, 10, 64)
	switch {
	case aErr == nil && bErr == nil:
		return compareUint64(an, bn)
	case aErr == nil:
		return -1 // numeric identifiers have lower precedence
	case bErr == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func compareUint64(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
