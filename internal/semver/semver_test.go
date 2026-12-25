package semver

import "testing"

func TestParseAndCompare(t *testing.T) {
	ordered := []string{
		"1.0.0-alpha",
		"1.0.0-alpha.1",
		"1.0.0-alpha.beta",
		"1.0.0-beta",
		"1.0.0-beta.2",
		"1.0.0-beta.11",
		"1.0.0-rc.1",
		"1.0.0",
		"1.0.1",
		"1.1.0",
		"2.0.0",
	}
	for i := 0; i < len(ordered); i++ {
		for j := i + 1; j < len(ordered); j++ {
			left, err := Parse(ordered[i])
			if err != nil {
				t.Fatalf("parse %s: %v", ordered[i], err)
			}
			right, err := Parse(ordered[j])
			if err != nil {
				t.Fatalf("parse %s: %v", ordered[j], err)
			}
			if compare := Compare(left, right); compare >= 0 {
				t.Fatalf("expected %s < %s, got %d", ordered[i], ordered[j], compare)
			}
		}
	}
	left, _ := Parse("1.0.0+build.1")
	right, _ := Parse("1.0.0+build.2")
	if Compare(left, right) != 0 {
		t.Fatal("build metadata must not affect precedence")
	}
}

func TestParseRejectsInvalidVersions(t *testing.T) {
	invalid := []string{"", "v1.0.0", "1.0", "01.2.3", "1.2.3-", "1.2.3-alpha..1", "1.2.3-01", "1.2.3+"}
	for _, input := range invalid {
		if _, err := Parse(input); err == nil {
			t.Fatalf("expected %q to be rejected", input)
		}
	}
}
