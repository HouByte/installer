// Package cli implements the installer command-line interface.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/HouByte/installer/internal/ci"
	"github.com/HouByte/installer/internal/install"
	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
	"github.com/HouByte/installer/internal/release"
	"github.com/HouByte/installer/internal/semver"
	"github.com/HouByte/installer/internal/source"
)

type usageError struct{ message string }

func (e usageError) Error() string { return e.message }

// Run executes the CLI and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printRootUsage(stdout)
		return 0
	}
	var err error
	switch args[0] {
	case "validate":
		err = runValidate(args[1:], stdout)
	case "version":
		err = runVersion(args[1:], stdout)
	case "release":
		err = runRelease(args[1:], stdout, stderr)
	case "ci":
		err = runCI(args[1:], stdout, stderr)
	case "install":
		err = runInstall(args[1:], stdout, stderr)
	case "update":
		err = runUpdate(args[1:], stdout, stderr)
	case "repair":
		err = runRepair(args[1:], stdout, stderr)
	case "rollback":
		err = runRollback(args[1:], stdout, stderr)
	case "uninstall":
		err = runUninstall(args[1:], stdout, stderr)
	case "status":
		err = runStatus(args[1:], stdout, stderr)
	default:
		err = usageError{message: fmt.Sprintf("unknown command %q", args[0])}
	}
	if err == nil {
		return 0
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	var usage usageError
	if errors.As(err, &usage) {
		fmt.Fprintf(stderr, "error: %s\n", usage.message)
		return 2
	}
	fmt.Fprintf(stderr, "error: %v\n", err)
	return 1
}

func runValidate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	if err := parse(fs, args); err != nil {
		return err
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "valid: %s (%d targets, %d channels)\n", m.Product.ID, len(m.Targets), len(m.Channels))
	return nil
}

func runVersion(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	root := fs.String("root", ".", "product repository root")
	versionFlag := fs.String("version", "", "explicit product version")
	tag := fs.String("tag", "", "release tag name")
	tagPrefix := fs.String("tag-prefix", "", "override release tag prefix")
	githubOutput := fs.Bool("github-output", false, "print version=<value> for GITHUB_OUTPUT")
	if err := parse(fs, args); err != nil {
		return err
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	version, err := release.ResolveVersion(m, *root, release.VersionOptions{
		Version:   *versionFlag,
		Tag:       *tag,
		TagPrefix: *tagPrefix,
		Lookup:    os.Getenv,
	})
	if err != nil {
		return err
	}
	if *githubOutput {
		fmt.Fprintf(stdout, "version=%s\n", version)
		return nil
	}
	fmt.Fprintln(stdout, version)
	return nil
}

func runRelease(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, "usage: installer release <matrix|build|verify|seal|finalize> [flags]")
		return nil
	}
	switch args[0] {
	case "matrix":
		return runReleaseMatrix(args[1:], stdout)
	case "build":
		return runReleaseBuild(args[1:], stdout, stderr)
	case "verify":
		return runReleaseVerify(args[1:], stdout)
	case "seal":
		return runReleaseSeal(args[1:], stdout)
	case "finalize":
		return runReleaseFinalize(args[1:], stdout)
	default:
		return usageError{message: fmt.Sprintf("unknown release command %q", args[0])}
	}
}

func runCI(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, "usage: installer ci <areas> [flags]")
		return nil
	}
	switch args[0] {
	case "areas":
		return runCIAreas(args[1:], stdout, stderr)
	default:
		return usageError{message: fmt.Sprintf("unknown ci command %q", args[0])}
	}
}

func runCIAreas(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("ci areas", flag.ContinueOnError)
	configPath := fs.String("config", "", "path to the CI area config")
	root := fs.String("root", ".", "repository root")
	base := fs.String("base", "", "base revision to compare against")
	head := fs.String("head", "HEAD", "head revision to compare")
	githubOutput := fs.Bool("github-output", false, "print areas=<json>, changed=<bool>, unclassified=<json>, and area_<name>=<bool> for GITHUB_OUTPUT")
	asJSON := fs.Bool("json", false, "print the full report as JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*configPath) == "" {
		return usageError{message: "--config is required"}
	}
	cfg, err := ci.LoadConfig(*configPath)
	if err != nil {
		return err
	}
	report := ci.Report{Base: *base, Head: *head, Areas: map[string]bool{}}
	files, err := ci.ChangedFiles(*root, *base, *head)
	if err != nil {
		// Fail open: an unresolvable comparison must never silently skip validation.
		fmt.Fprintf(stderr, "warning: %v; enabling all areas\n", err)
		for name := range cfg.Areas {
			report.Areas[name] = true
		}
		report.Changed = true
	} else {
		result, err := ci.Classify(cfg, files)
		if err != nil {
			return err
		}
		report.Files = files
		report.Changed = len(files) > 0
		report.Areas = result.Areas
		report.Unclassified = result.Unclassified
		if len(result.Unclassified) > 0 {
			fmt.Fprintf(stderr, "warning: changed files match no area, enabling all areas: %s\n", strings.Join(result.Unclassified, ", "))
		}
	}
	if *githubOutput {
		data, err := json.Marshal(report.Areas)
		if err != nil {
			return fmt.Errorf("encode areas: %w", err)
		}
		unclassifiedList := report.Unclassified
		if unclassifiedList == nil {
			unclassifiedList = []string{}
		}
		unclassified, err := json.Marshal(unclassifiedList)
		if err != nil {
			return fmt.Errorf("encode unclassified: %w", err)
		}
		fmt.Fprintf(stdout, "areas=%s\n", data)
		fmt.Fprintf(stdout, "changed=%t\n", report.Changed)
		fmt.Fprintf(stdout, "unclassified=%s\n", unclassified)
		for _, name := range sortedAreaNames(report.Areas) {
			fmt.Fprintf(stdout, "area_%s=%t\n", name, report.Areas[name])
		}
		return nil
	}
	if *asJSON {
		return printJSON(stdout, report)
	}
	fmt.Fprintf(stdout, "changed: %t (%d files)\n", report.Changed, len(report.Files))
	for _, name := range sortedAreaNames(report.Areas) {
		fmt.Fprintf(stdout, "%s: %t\n", name, report.Areas[name])
	}
	if len(report.Unclassified) > 0 {
		fmt.Fprintf(stdout, "unclassified: %s\n", strings.Join(report.Unclassified, ", "))
	}
	return nil
}

func sortedAreaNames(areas map[string]bool) []string {
	names := make([]string, 0, len(areas))
	for name := range areas {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func runReleaseMatrix(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("release matrix", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	root := fs.String("root", ".", "product repository root")
	version := fs.String("version", "", "override product version")
	githubOutput := fs.Bool("github-output", false, "print matrix=<json> for GITHUB_OUTPUT")
	if err := parse(fs, args); err != nil {
		return err
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	resolved := *version
	if resolved == "" {
		resolved, err = release.ResolveVersion(m, *root, release.VersionOptions{Lookup: os.Getenv})
		if err != nil {
			return err
		}
	}
	entries, err := release.Matrix(m, resolved)
	if err != nil {
		return err
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if *githubOutput {
		fmt.Fprintf(stdout, "matrix=%s\n", data)
		return nil
	}
	return printJSON(stdout, entries)
}

func runReleaseBuild(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("release build", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	root := fs.String("root", ".", "product repository root")
	dist := fs.String("dist", "dist", "release output directory")
	target := fs.String("target", "", "target id")
	version := fs.String("version", "", "override product version")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *target == "" {
		return usageError{message: "--target is required"}
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	result, err := release.Build(m, release.BuildOptions{
		ProductRoot: *root,
		DistDir:     *dist,
		TargetID:    *target,
		Version:     *version,
		Stdout:      stdout,
		Stderr:      stderr,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "built %s %s: %s/%s/%s\n", result.ProductID, result.Version, *dist, *target, result.Package.Name)
	return nil
}

func runReleaseVerify(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("release verify", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	dist := fs.String("dist", "dist", "release output directory")
	requireRoot := fs.Bool("require-root", false, "require root SHA256SUMS")
	if err := parse(fs, args); err != nil {
		return err
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	report, err := release.Verify(m, *dist, *requireRoot)
	if err != nil {
		return err
	}
	return printJSON(stdout, report)
}

func runReleaseSeal(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("release seal", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	dist := fs.String("dist", "dist", "release output directory")
	if err := parse(fs, args); err != nil {
		return err
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	report, err := release.Seal(m, *dist)
	if err != nil {
		return err
	}
	return printJSON(stdout, report)
}

func runReleaseFinalize(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("release finalize", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	dist := fs.String("dist", "dist", "release output directory")
	channel := fs.String("channel", "", "update channel (defaults to manifest default)")
	baseURL := fs.String("base-url", "", "https base URL, may contain ${version}")
	minInstaller := fs.String("min-installer-version", "", "minimum installer version advertised in feed")
	expectedVersion := fs.String("version", "", "expected product version for all targets")
	if err := parse(fs, args); err != nil {
		return err
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	feed, report, sealed, err := release.FinalizeOrSeal(m, release.FinalizeOptions{
		DistDir:             *dist,
		Channel:             *channel,
		BaseURL:             *baseURL,
		MinInstallerVersion: *minInstaller,
		ExpectedVersion:     *expectedVersion,
	})
	if err != nil {
		return err
	}
	if sealed {
		fmt.Fprintf(stdout, "sealed %s: %d targets, %d files\n", m.Product.ID, report.Targets, report.Files)
		return nil
	}
	fmt.Fprintf(stdout, "finalized %s channel %s: %d releases\n", feed.ProductID, feed.Channel, len(feed.Releases))
	return nil
}

func runInstall(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	stateDir := fs.String("state-dir", "", "override installer state directory")
	target := fs.String("target", "", "target id (defaults to host match)")
	version := fs.String("version", "", "version being installed")
	archivePath := fs.String("archive", "", "local archive path or https URL")
	sha := fs.String("sha256", "", "expected archive sha256")
	releasePath := fs.String("release", "", "path to RELEASE.json; derives target, version, archive, and sha256")
	latest := fs.Bool("latest", false, "resolve the latest release from manifest release_source")
	channel := fs.String("channel", "", "update channel for --latest")
	if err := parse(fs, args); err != nil {
		return err
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	engine, err := install.NewEngine(m, install.EngineOptions{StateRoot: *stateDir, Stderr: stderr})
	if err != nil {
		return err
	}
	var targetID, resolvedVersion, resolvedArchive, resolvedSHA string
	if *latest {
		if *releasePath != "" || *version != "" || *archivePath != "" || *sha != "" {
			return usageError{message: "--latest cannot be combined with --release, --version, --archive, or --sha256"}
		}
		targetID, resolvedVersion, resolvedArchive, resolvedSHA, err = resolveLatestInputs(context.Background(), engine, m, *target, *channel, false)
	} else {
		if *releasePath == "" && (*version == "" || *archivePath == "" || *sha == "") {
			return usageError{message: "provide --release, --latest, or all of --version, --archive, and --sha256"}
		}
		targetID, resolvedVersion, resolvedArchive, resolvedSHA, err = resolveInstallInputs(m, *releasePath, *target, *version, *archivePath, *sha)
	}
	if err != nil {
		return err
	}
	state, err := engine.Install(context.Background(), install.InstallOptions{
		TargetID: targetID,
		Version:  resolvedVersion,
		Archive:  resolvedArchive,
		SHA256:   resolvedSHA,
	})
	if err != nil {
		return err
	}
	return printJSON(stdout, state)
}

func runUpdate(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	stateDir := fs.String("state-dir", "", "override installer state directory")
	target := fs.String("target", "", "target id")
	version := fs.String("version", "", "version being installed")
	archivePath := fs.String("archive", "", "local archive path or https URL")
	sha := fs.String("sha256", "", "expected archive sha256")
	releasePath := fs.String("release", "", "path to RELEASE.json; derives target, version, archive, and sha256")
	latest := fs.Bool("latest", false, "resolve the latest release from manifest release_source")
	channel := fs.String("channel", "", "update channel for --latest")
	if err := parse(fs, args); err != nil {
		return err
	}
	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	engine, err := install.NewEngine(m, install.EngineOptions{StateRoot: *stateDir, Stderr: stderr})
	if err != nil {
		return err
	}
	var targetID, resolvedVersion, resolvedArchive, resolvedSHA string
	if *latest {
		if *releasePath != "" || *version != "" || *archivePath != "" || *sha != "" {
			return usageError{message: "--latest cannot be combined with --release, --version, --archive, or --sha256"}
		}
		targetID, resolvedVersion, resolvedArchive, resolvedSHA, err = resolveLatestInputs(context.Background(), engine, m, *target, *channel, true)
	} else {
		if *releasePath == "" && (*version == "" || *archivePath == "" || *sha == "") {
			return usageError{message: "provide --release, --latest, or all of --version, --archive, and --sha256"}
		}
		targetID, resolvedVersion, resolvedArchive, resolvedSHA, err = resolveInstallInputs(m, *releasePath, *target, *version, *archivePath, *sha)
	}
	if err != nil {
		return err
	}
	state, err := engine.Update(context.Background(), install.UpdateOptions{
		TargetID: targetID,
		Version:  resolvedVersion,
		Archive:  resolvedArchive,
		SHA256:   resolvedSHA,
	})
	if err != nil {
		return err
	}
	return printJSON(stdout, state)
}

func runRepair(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("repair", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	stateDir := fs.String("state-dir", "", "override installer state directory")
	target := fs.String("target", "", "target id")
	if err := parse(fs, args); err != nil {
		return err
	}
	engine, err := newEngine(*manifestPath, *stateDir, stderr)
	if err != nil {
		return err
	}
	state, err := engine.Repair(install.RepairOptions{TargetID: *target})
	if err != nil {
		return err
	}
	return printJSON(stdout, state)
}

func runRollback(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	stateDir := fs.String("state-dir", "", "override installer state directory")
	target := fs.String("target", "", "target id")
	if err := parse(fs, args); err != nil {
		return err
	}
	engine, err := newEngine(*manifestPath, *stateDir, stderr)
	if err != nil {
		return err
	}
	state, err := engine.Rollback(install.RollbackOptions{TargetID: *target})
	if err != nil {
		return err
	}
	return printJSON(stdout, state)
}

func runUninstall(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	stateDir := fs.String("state-dir", "", "override installer state directory")
	target := fs.String("target", "", "target id")
	purgeData := fs.Bool("purge-data", false, "also delete the declared product data directory")
	if err := parse(fs, args); err != nil {
		return err
	}
	engine, err := newEngine(*manifestPath, *stateDir, stderr)
	if err != nil {
		return err
	}
	if err := engine.Uninstall(install.UninstallOptions{TargetID: *target, PurgeData: *purgeData}); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "uninstalled")
	return nil
}

func runStatus(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "", "path to product.yaml")
	stateDir := fs.String("state-dir", "", "override installer state directory")
	target := fs.String("target", "", "target id")
	if err := parse(fs, args); err != nil {
		return err
	}
	engine, err := newEngine(*manifestPath, *stateDir, stderr)
	if err != nil {
		return err
	}
	state, err := engine.Status()
	if err != nil {
		if errors.Is(err, install.ErrNotInstalled) {
			return printJSON(stdout, map[string]any{"installed": false})
		}
		return err
	}
	if *target != "" && *target != state.TargetID {
		return fmt.Errorf("target %q does not match installed target %q", *target, state.TargetID)
	}
	return printJSON(stdout, state)
}

func resolveLatestInputs(ctx context.Context, engine *install.Engine, m *manifest.Manifest, explicitTarget, channelID string, preferInstalled bool) (string, string, string, string, error) {
	if m.ReleaseSource == nil {
		return "", "", "", "", fmt.Errorf("manifest %s has no release_source for --latest", m.Product.ID)
	}
	if preferInstalled {
		state, err := engine.Status()
		if err == nil {
			if explicitTarget != "" && explicitTarget != state.TargetID {
				return "", "", "", "", fmt.Errorf("--target %q does not match installed target %q", explicitTarget, state.TargetID)
			}
			explicitTarget = state.TargetID
		} else if !errors.Is(err, install.ErrNotInstalled) {
			return "", "", "", "", err
		}
	}
	targetID, err := engine.ResolveTargetID(explicitTarget)
	if err != nil {
		return "", "", "", "", err
	}
	target, _ := m.Target(targetID)
	if channelID == "" {
		channelID = m.DefaultChannel()
	}
	channel, ok := m.Channel(channelID)
	if !ok {
		return "", "", "", "", fmt.Errorf("unknown channel %q", channelID)
	}
	if !supportsChannel(target, channelID) {
		return "", "", "", "", fmt.Errorf("target %s does not participate in channel %s", targetID, channelID)
	}
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		token = os.Getenv("GH_TOKEN")
	}
	feed, err := source.DefaultRegistry().LatestFeed(ctx, engine.HTTPClient, token, m.Product.ID, *m.ReleaseSource, channelID, channel.Prerelease)
	if err != nil {
		return "", "", "", "", err
	}
	var bestVersion semver.Version
	var bestRelease *protocol.FeedRelease
	var bestTarget *protocol.FeedTarget
	for i := range feed.Releases {
		candidateRelease := &feed.Releases[i]
		version, err := semver.Parse(candidateRelease.Version)
		if err != nil {
			return "", "", "", "", fmt.Errorf("feed release %s: %w", candidateRelease.Version, err)
		}
		for j := range candidateRelease.Targets {
			candidateTarget := &candidateRelease.Targets[j]
			if candidateTarget.TargetID != targetID {
				continue
			}
			if candidateTarget.OS != target.OS || candidateTarget.Arch != target.Arch {
				continue
			}
			if bestTarget == nil || semver.Compare(version, bestVersion) > 0 {
				bestVersion = version
				bestRelease = candidateRelease
				bestTarget = candidateTarget
			}
		}
	}
	if bestTarget == nil || bestRelease == nil {
		return "", "", "", "", fmt.Errorf("no release in channel %s contains target %s", channelID, targetID)
	}
	return targetID, bestRelease.Version, bestTarget.URL, bestTarget.SHA256, nil
}

func supportsChannel(target *manifest.Target, channel string) bool {
	for _, candidate := range target.Channels {
		if candidate == channel {
			return true
		}
	}
	return false
}

func resolveInstallInputs(m *manifest.Manifest, releasePath, targetID, version, archivePath, sha string) (string, string, string, string, error) {
	if releasePath == "" {
		return targetID, version, archivePath, sha, nil
	}
	metadata, err := release.ReadRelease(releasePath)
	if err != nil {
		return "", "", "", "", err
	}
	if err := metadata.Validate(); err != nil {
		return "", "", "", "", fmt.Errorf("release metadata %s: %w", releasePath, err)
	}
	if targetID != "" && targetID != metadata.TargetID {
		return "", "", "", "", fmt.Errorf("--target %q does not match RELEASE.json target_id %q", targetID, metadata.TargetID)
	}
	target, ok := m.Target(metadata.TargetID)
	if !ok {
		return "", "", "", "", fmt.Errorf("RELEASE.json target_id %q is not in manifest %s", metadata.TargetID, m.Product.ID)
	}
	if err := release.ValidateForTarget(m, target, metadata); err != nil {
		return "", "", "", "", fmt.Errorf("RELEASE.json %s: %w", releasePath, err)
	}
	if version != "" && version != metadata.Version {
		return "", "", "", "", fmt.Errorf("--version %q does not match RELEASE.json version %q", version, metadata.Version)
	}
	if sha != "" && sha != metadata.Package.SHA256 {
		return "", "", "", "", fmt.Errorf("--sha256 does not match RELEASE.json")
	}
	if archivePath == "" {
		archivePath = filepath.Join(filepath.Dir(releasePath), metadata.Package.Name)
	} else if !strings.Contains(archivePath, "://") && filepath.Base(archivePath) != metadata.Package.Name {
		return "", "", "", "", fmt.Errorf("--archive %q does not match RELEASE.json package %q", archivePath, metadata.Package.Name)
	}
	return metadata.TargetID, metadata.Version, archivePath, metadata.Package.SHA256, nil
}

func newEngine(manifestPath, stateDir string, stderr io.Writer) (*install.Engine, error) {
	m, err := loadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	return install.NewEngine(m, install.EngineOptions{StateRoot: stateDir, Stderr: stderr})
}

func loadManifest(path string) (*manifest.Manifest, error) {
	if strings.TrimSpace(path) == "" {
		return nil, usageError{message: "--manifest is required"}
	}
	return manifest.Load(path)
}

func parse(fs *flag.FlagSet, args []string) error {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(os.Stdout)
			fs.Usage()
			return flag.ErrHelp
		}
		return usageError{message: err.Error()}
	}
	if fs.NArg() != 0 {
		return usageError{message: fmt.Sprintf("unexpected arguments: %s", strings.Join(fs.Args(), " "))}
	}
	return nil
}

func printJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("encode output: %w", err)
	}
	return nil
}

func printRootUsage(w io.Writer) {
	fmt.Fprintln(w, `usage: installer <command> [flags]

commands:
  validate     validate a product manifest
  version      resolve the product version
  release      matrix, build, verify, seal, or finalize release artifacts
  ci           classify changed files into build areas for CI gating
  install      install a verified package
  update       upgrade to a newer verified version
  repair       reinstall the current version from cache
  rollback     swap to the previous cached version
  uninstall    remove the installation (preserves data by default)
  status       show committed installation state`)
}
