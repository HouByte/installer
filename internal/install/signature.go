package install

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"github.com/HouByte/installer/internal/manifest"
)

// verifyCachedPayloadSignature checks the extracted payload when the manifest opts into verification.
func (e *Engine) verifyCachedPayloadSignature(ctx context.Context, target *manifest.Target, payloadDir string) error {
	if target.Signing == nil || target.Signing.Verify == "" {
		return nil
	}
	subject, err := joinUnder(payloadDir, target.Package.Entry)
	if err != nil {
		return fmt.Errorf("verify signature: %w", err)
	}
	return e.verifySignature(ctx, target, subject)
}

func (e *Engine) verifySignature(ctx context.Context, target *manifest.Target, subject string) error {
	if err := e.verifySignatureValue(ctx, target, subject); err != nil {
		return withCode(ErrorSignatureFailed, err)
	}
	return nil
}

func (e *Engine) verifySignatureValue(ctx context.Context, target *manifest.Target, subject string) error {
	if target.Signing == nil || target.Signing.Verify == "" {
		return nil
	}
	if _, err := os.Lstat(subject); err != nil {
		return fmt.Errorf("verify signature: %w", err)
	}
	switch target.Signing.Verify {
	case "codesign", "notarized":
		if e.Exec == nil && runtime.GOOS != "darwin" {
			return fmt.Errorf("signature verification %q requires macOS", target.Signing.Verify)
		}
		code, err := e.runTool(ctx, "", nil, "codesign", "--verify", "--deep", "--strict", "--verbose=2", subject)
		if err != nil {
			return fmt.Errorf("codesign verification: %w", err)
		}
		if code != 0 {
			return fmt.Errorf("signature verification failed for %s: codesign exited with code %d", target.Package.Entry, code)
		}
		if target.Signing.Verify == "notarized" && target.Package.Format != "dmg" {
			// For dmg packages the notarization ticket is validated on the disk image during extraction.
			code, err = e.runTool(ctx, "", nil, "xcrun", "stapler", "validate", subject)
			if err != nil {
				return fmt.Errorf("notarization verification: %w", err)
			}
			if code != 0 {
				return fmt.Errorf("notarization verification failed for %s: stapler exited with code %d", target.Package.Entry, code)
			}
		}
		return nil
	case "authenticode":
		if e.Exec == nil && runtime.GOOS != "windows" {
			return fmt.Errorf("signature verification %q requires Windows", target.Signing.Verify)
		}
		env := append(os.Environ(), "INSTALLER_VERIFY_PATH="+subject)
		script := `$s = (Get-AuthenticodeSignature -LiteralPath $env:INSTALLER_VERIFY_PATH).Status; if ($s -ne 'Valid') { exit 1 }`
		code, err := e.runTool(ctx, "", env, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
		if err != nil {
			return fmt.Errorf("authenticode verification: %w", err)
		}
		if code != 0 {
			return fmt.Errorf("signature verification failed for %s: authenticode exited with code %d", target.Package.Entry, code)
		}
		return nil
	default:
		return fmt.Errorf("unsupported signature verification mode %q", target.Signing.Verify)
	}
}
