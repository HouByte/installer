// Package semver implements the subset of SemVer 2.0.0 needed by the installer.
package semver

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Version is a parsed semantic version. Build metadata is retained but ignored for precedence.
type Version struct {
	Raw        string
	Major      uint64
	Minor      uint64
	Patch      uint64
	Prerelease []string
	Build      []string
}

// Parse parses a strict SemVer 2.0.0 version string.
func Parse(input string) (Version, error) {
	if input == "" {
		return Version{}, fmt.Errorf("version is empty")
	}
	if strings.HasPrefix(input, "v") {
		return Version{}, fmt.Errorf("version %q must not use a v prefix", input)
	}
	mainAndPre, build, hasBuild := strings.Cut(input, "+")
	if hasBuild {
		if build == "" {
			return Version{}, fmt.Errorf("version %q has empty build metadata", input)
		}
	}
	main, pre, hasPre := strings.Cut(mainAndPre, "-")
	parts := strings.Split(main, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("version %q must contain major.minor.patch", input)
	}
	core := make([]uint64, 3)
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return Version{}, fmt.Errorf("version %q has invalid numeric component %q", input, part)
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return Version{}, fmt.Errorf("version %q has non-numeric component %q", input, part)
			}
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return Version{}, fmt.Errorf("version %q overflows uint64: %w", input, err)
		}
		core[i] = n
	}
	v := Version{Raw: input, Major: core[0], Minor: core[1], Patch: core[2]}
	if hasPre {
		if pre == "" {
			return Version{}, fmt.Errorf("version %q has empty prerelease", input)
		}
		v.Prerelease = strings.Split(pre, ".")
		for _, id := range v.Prerelease {
			if err := validateIdentifier(id, input, true); err != nil {
				return Version{}, err
			}
		}
	}
	if hasBuild {
		v.Build = strings.Split(build, ".")
		for _, id := range v.Build {
			if err := validateIdentifier(id, input, false); err != nil {
				return Version{}, err
			}
		}
	}
	return v, nil
}

func validateIdentifier(id, version string, prerelease bool) error {
	if id == "" {
		return fmt.Errorf("version %q contains an empty identifier", version)
	}
	for _, r := range id {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '-' {
			continue
		}
		return fmt.Errorf("version %q contains invalid identifier %q", version, id)
	}
	if prerelease && isNumeric(id) && len(id) > 1 && id[0] == '0' {
		return fmt.Errorf("version %q has a prerelease numeric identifier with leading zero", version)
	}
	return nil
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// IsValid reports whether input is a strict SemVer 2.0.0 version.
func IsValid(input string) bool {
	_, err := Parse(input)
	return err == nil
}

// Compare returns -1, 0, or 1 according to SemVer precedence.
func Compare(a, b Version) int {
	if c := compareUint(a.Major, b.Major); c != 0 {
		return c
	}
	if c := compareUint(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := compareUint(a.Patch, b.Patch); c != 0 {
		return c
	}
	if len(a.Prerelease) == 0 && len(b.Prerelease) == 0 {
		return 0
	}
	if len(a.Prerelease) == 0 {
		return 1
	}
	if len(b.Prerelease) == 0 {
		return -1
	}
	for i := 0; i < len(a.Prerelease) && i < len(b.Prerelease); i++ {
		left, right := a.Prerelease[i], b.Prerelease[i]
		leftNum, rightNum := isNumeric(left), isNumeric(right)
		switch {
		case leftNum && rightNum:
			if c := compareNumericString(left, right); c != 0 {
				return c
			}
		case leftNum:
			return -1
		case rightNum:
			return 1
		default:
			if left < right {
				return -1
			}
			if left > right {
				return 1
			}
		}
	}
	switch {
	case len(a.Prerelease) < len(b.Prerelease):
		return -1
	case len(a.Prerelease) > len(b.Prerelease):
		return 1
	default:
		return 0
	}
}

func compareUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func compareNumericString(a, b string) int {
	left := new(big.Int)
	right := new(big.Int)
	left.SetString(a, 10)
	right.SetString(b, 10)
	return left.Cmp(right)
}
