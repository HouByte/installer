package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
	"github.com/HouByte/installer/internal/semver"
)

// BuildOptions controls one target build.
type BuildOptions struct {
	ProductRoot string
	DistDir     string
	TargetID    string
	Version     string
	Commit      *protocol.CommitInfo
	Env         []string
	Stdout      io.Writer
	Stderr      io.Writer
}

// Build runs manifest steps, maps outputs into payload/ or consumes a native package source,
// runs optional signing/notarization hooks, packages the target, and writes metadata.
func Build(m *manifest.Manifest, opts BuildOptions) (*protocol.Release, error) {
	target, ok := m.Target(opts.TargetID)
	if !ok {
		return nil, fmt.Errorf("unknown target %q", opts.TargetID)
	}
	root, err := filepath.Abs(opts.ProductRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve product root: %w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve product root symlinks: %w", err)
	}
	distDir, err := filepath.Abs(opts.DistDir)
	if err != nil {
		return nil, fmt.Errorf("resolve dist directory: %w", err)
	}
	version := opts.Version
	if version == "" {
		version = os.Getenv("INSTALLER_VERSION")
	}
	if version == "" {
		lookup := envLookup(opts.Env)
		version, err = manifest.ResolveVersion(m, root, lookup)
		if err != nil {
			return nil, err
		}
	}
	if err := validateSemver(version); err != nil {
		return nil, err
	}
	commit := opts.Commit
	if commit == nil {
		info, err := gitInfo(root)
		if err != nil {
			return nil, err
		}
		commit = &info
	}
	if err := validateCommit(*commit); err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp("", "installer-release-work-")
	if err != nil {
		return nil, fmt.Errorf("create release work directory: %w", err)
	}
	defer os.RemoveAll(work)
	if err := os.Chmod(work, 0o700); err != nil {
		return nil, fmt.Errorf("secure release work directory: %w", err)
	}
	payloadDir := filepath.Join(work, "payload")
	if err := os.MkdirAll(payloadDir, 0o700); err != nil {
		return nil, fmt.Errorf("create payload directory: %w", err)
	}

	vars := manifest.TemplateVars(m, target, version)
	baseEnv := buildEnv(opts.Env, vars, work)

	restoreVersionFile, err := manifest.MaterializeVersion(m, root, version)
	if err != nil {
		return nil, fmt.Errorf("prepare version file: %w", err)
	}
	var buildErr error
	for _, step := range target.Build.Steps {
		if err := runCommand(step, root, baseEnv, vars, opts.Stdout, opts.Stderr); err != nil {
			buildErr = fmt.Errorf("build step %q: %w", step.Name, err)
			break
		}
	}
	if restoreErr := restoreVersionFile(); buildErr != nil || restoreErr != nil {
		if buildErr != nil && restoreErr != nil {
			return nil, errors.Join(buildErr, fmt.Errorf("restore version file: %w", restoreErr))
		}
		if buildErr != nil {
			return nil, buildErr
		}
		return nil, fmt.Errorf("restore version file: %w", restoreErr)
	}

	native := isNativeFormat(target.Package.Format)
	if !native {
		for _, output := range target.Build.Outputs {
			from, err := manifest.RenderTemplate(output.From, vars)
			if err != nil {
				return nil, fmt.Errorf("render build output from %q: %w", output.From, err)
			}
			to, err := manifest.RenderTemplate(output.To, vars)
			if err != nil {
				return nil, fmt.Errorf("render build output to %q: %w", output.To, err)
			}
			source, err := secureExistingJoin(root, filepath.FromSlash(from))
			if err != nil {
				return nil, fmt.Errorf("build output from %q: %w", from, err)
			}
			relativeTo := strings.TrimPrefix(to, "payload/")
			dest, err := secureJoin(payloadDir, filepath.FromSlash(relativeTo))
			if err != nil {
				return nil, fmt.Errorf("build output to %q: %w", to, err)
			}
			if _, err := os.Lstat(dest); err == nil {
				return nil, fmt.Errorf("build output %q collides with an existing payload entry", to)
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("inspect payload destination %s: %w", dest, err)
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
				return nil, fmt.Errorf("create payload output parent: %w", err)
			}
			if err := archive.CopyTree(source, dest); err != nil {
				return nil, fmt.Errorf("copy build output %s to payload: %w", source, err)
			}
		}

		entryPath, err := secureJoin(payloadDir, filepath.FromSlash(target.Package.Entry))
		if err != nil {
			return nil, fmt.Errorf("package entry: %w", err)
		}
		if _, err := os.Lstat(entryPath); err != nil {
			return nil, fmt.Errorf("package entry %q is missing from payload: %w", target.Package.Entry, err)
		}
	}

	artifactName, err := manifest.RenderTemplate(target.Package.Artifact, vars)
	if err != nil {
		return nil, fmt.Errorf("render artifact name: %w", err)
	}
	if artifactName == "" || strings.ContainsAny(artifactName, `/\`) {
		return nil, fmt.Errorf("artifact name %q must be a file name", artifactName)
	}

	if err := os.MkdirAll(distDir, 0o700); err != nil {
		return nil, fmt.Errorf("create dist directory: %w", err)
	}
	tmpTarget, err := os.MkdirTemp(distDir, "."+target.ID+"-")
	if err != nil {
		return nil, fmt.Errorf("create temporary target directory: %w", err)
	}
	defer os.RemoveAll(tmpTarget)
	if err := os.Chmod(tmpTarget, 0o700); err != nil {
		return nil, fmt.Errorf("secure temporary target directory: %w", err)
	}
	artifactPath := filepath.Join(tmpTarget, artifactName)

	signingActive := target.Signing != nil && (len(target.Signing.Commands) > 0 || len(target.Signing.PostCommands) > 0)
	if signingActive && len(target.Signing.RequiresEnv) > 0 {
		missing := missingEnvironment(target.Signing.RequiresEnv, baseEnv)
		if len(missing) > 0 {
			if target.Signing.Required {
				return nil, fmt.Errorf("target %s requires signing but missing environment: %s", target.ID, strings.Join(missing, ", "))
			}
			signingActive = false
		}
	}
	signingEnv := append([]string(nil), baseEnv...)
	if native {
		// Native packages are produced by product build steps; signing hooks operate on the staged artifact.
		sourcePath, err := manifest.RenderTemplate(target.Package.Source, vars)
		if err != nil {
			return nil, fmt.Errorf("render package source: %w", err)
		}
		source, err := secureExistingJoin(root, filepath.FromSlash(sourcePath))
		if err != nil {
			return nil, fmt.Errorf("package source %q: %w", sourcePath, err)
		}
		info, err := os.Lstat(source)
		if err != nil {
			return nil, fmt.Errorf("package source %q: %w", sourcePath, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("package source %q must be a regular file", sourcePath)
		}
		if err := archive.CopyTree(source, artifactPath); err != nil {
			return nil, fmt.Errorf("stage native package %s: %w", sourcePath, err)
		}
	}

	artifactEnv := append(append([]string(nil), signingEnv...), "INSTALLER_ARTIFACT="+artifactPath)
	if signingActive {
		phaseEnv := signingEnv
		if native {
			phaseEnv = artifactEnv
		}
		for _, step := range target.Signing.Commands {
			if err := runCommand(step, work, phaseEnv, nil, opts.Stdout, opts.Stderr); err != nil {
				return nil, fmt.Errorf("signing step %q: %w", step.Name, err)
			}
		}
	}

	if !native {
		if err := archive.PackDirectory(work, artifactPath, target.Package.Format); err != nil {
			return nil, fmt.Errorf("package %s: %w", target.ID, err)
		}
	}

	if signingActive {
		for _, step := range target.Signing.PostCommands {
			if err := runCommand(step, work, artifactEnv, nil, opts.Stdout, opts.Stderr); err != nil {
				return nil, fmt.Errorf("post-signing step %q: %w", step.Name, err)
			}
		}
	}
	signingVerified := signingActive
	if target.Signing != nil && target.Signing.Required && !signingVerified {
		return nil, fmt.Errorf("target %s requires signing but signing did not run", target.ID)
	}

	artifactHash, err := archive.HashFile(artifactPath)
	if err != nil {
		return nil, err
	}
	artifactInfo, err := os.Stat(artifactPath)
	if err != nil {
		return nil, fmt.Errorf("stat artifact %s: %w", artifactPath, err)
	}

	buildInfo := &protocol.BuildInfo{GoVersion: runtime.Version()}
	if nodeVersion, err := exec.Command("node", "--version").Output(); err == nil {
		buildInfo.NodeVersion = strings.TrimSpace(string(nodeVersion))
	}
	if buildInfo.NodeVersion == "" && buildInfo.GoVersion == "" {
		buildInfo = nil
	}

	entrypoint := "payload/" + target.Package.Entry
	if native {
		entrypoint = target.Package.Entry
	}
	release := &protocol.Release{
		SchemaVersion: protocol.SchemaVersion,
		ProductID:     m.Product.ID,
		TargetID:      target.ID,
		Component:     target.Component,
		Version:       version,
		OS:            target.OS,
		Arch:          target.Arch,
		Package: protocol.ReleasePackage{
			Name:   artifactName,
			Format: target.Package.Format,
			SHA256: artifactHash,
			Size:   artifactInfo.Size(),
		},
		Entrypoint: entrypoint,
		Commit:     *commit,
		BuiltAt:    time.Now().UTC().Format(time.RFC3339),
		Build:      buildInfo,
		Signing: protocol.SigningInfo{
			Required: target.Signing != nil && target.Signing.Required,
			Verified: signingVerified,
		},
	}
	if err := release.Validate(); err != nil {
		return nil, fmt.Errorf("generated release metadata is invalid: %w", err)
	}
	releasePath := filepath.Join(tmpTarget, "RELEASE.json")
	if err := writeJSON(releasePath, release); err != nil {
		return nil, err
	}
	releaseHash, err := archive.HashFile(releasePath)
	if err != nil {
		return nil, err
	}
	checksums := protocol.Checksums{
		artifactName:   artifactHash,
		"RELEASE.json": releaseHash,
	}
	if err := protocol.WriteChecksums(filepath.Join(tmpTarget, "SHA256SUMS"), checksums); err != nil {
		return nil, err
	}

	finalDir := filepath.Join(distDir, target.ID)
	if err := os.RemoveAll(finalDir); err != nil {
		return nil, fmt.Errorf("remove previous target directory %s: %w", finalDir, err)
	}
	if err := os.Rename(tmpTarget, finalDir); err != nil {
		return nil, fmt.Errorf("commit target directory %s: %w", finalDir, err)
	}
	return release, nil
}

func isNativeFormat(format string) bool {
	return format == "dmg" || format == "msi"
}

func missingEnvironment(names []string, env []string) []string {
	values := make(map[string]string, len(env))
	for _, entry := range env {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	var missing []string
	for _, name := range names {
		if strings.TrimSpace(values[name]) == "" {
			missing = append(missing, name)
		}
	}
	return missing
}

func runCommand(step manifest.Command, baseDir string, baseEnv []string, vars map[string]string, stdout, stderr io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	if len(step.Command) == 0 {
		return fmt.Errorf("command is empty")
	}
	args := append([]string(nil), step.Command...)
	if vars != nil {
		for i, arg := range args {
			rendered, err := manifest.RenderTemplate(arg, vars)
			if err != nil {
				return fmt.Errorf("argument %d: %w", i, err)
			}
			args[i] = rendered
		}
	}
	command := exec.CommandContext(ctx, args[0], args[1:]...)
	workDir := baseDir
	if step.WorkingDirectory != "" {
		joined, err := secureExistingJoin(baseDir, filepath.FromSlash(step.WorkingDirectory))
		if err != nil {
			return fmt.Errorf("working_directory: %w", err)
		}
		workDir = joined
	}
	command.Dir = workDir
	env := append([]string(nil), baseEnv...)
	for key, value := range step.Env {
		env = append(env, key+"="+value)
	}
	command.Env = env
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("timed out: %w", err)
		}
		return err
	}
	return nil
}

func buildEnv(extra []string, vars map[string]string, workDir string) []string {
	env := append([]string(nil), os.Environ()...)
	env = append(env, extra...)
	env = append(env,
		"INSTALLER_PRODUCT_ID="+vars["product_id"],
		"INSTALLER_COMPONENT="+vars["component"],
		"INSTALLER_TARGET_ID="+vars["target_id"],
		"INSTALLER_TARGET_OS="+vars["os"],
		"INSTALLER_TARGET_ARCH="+vars["arch"],
		"INSTALLER_VERSION="+vars["version"],
		"INSTALLER_WORK_DIR="+workDir,
		"INSTALLER_PAYLOAD_DIR="+filepath.Join(workDir, "payload"),
	)
	return env
}

func envLookup(extra []string) func(string) string {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	for _, entry := range extra {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	return func(key string) string { return values[key] }
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func validateSemver(version string) error {
	if strings.TrimSpace(version) == "" {
		return fmt.Errorf("version is required")
	}
	if _, err := semver.Parse(version); err != nil {
		return err
	}
	return nil
}

func validateCommit(commit protocol.CommitInfo) error {
	if len(commit.SHA) != 40 || len(commit.Short) != 12 || !strings.HasPrefix(commit.SHA, commit.Short) {
		return fmt.Errorf("commit info must contain a 40-character sha and its 12-character prefix")
	}
	if strings.TrimSpace(commit.Date) == "" {
		return fmt.Errorf("commit date is required")
	}
	return nil
}
