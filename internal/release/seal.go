package release

import "github.com/HouByte/installer/internal/manifest"

// Seal verifies target artifacts, writes root SHA256SUMS, and verifies the sealed tree.
func Seal(m *manifest.Manifest, distDir string) (VerifyReport, error) {
	if _, err := verifyTargets(m, distDir); err != nil {
		return VerifyReport{}, err
	}
	if _, err := WriteRootChecksums(distDir); err != nil {
		return VerifyReport{}, err
	}
	return Verify(m, distDir, true)
}
