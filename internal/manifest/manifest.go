// Package manifest loads and validates declarative product manifests.
package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"

	"github.com/HouByte/installer/internal/semver"
	"github.com/HouByte/installer/schemas"
)

// Manifest is the single configuration source for a product's build and lifecycle.
type Manifest struct {
	SchemaVersion int            `yaml:"schema_version" json:"schema_version"`
	Product       Product        `yaml:"product" json:"product"`
	Version       VersionSource  `yaml:"version" json:"version"`
	Channels      []Channel      `yaml:"channels" json:"channels"`
	ReleaseSource *ReleaseSource `yaml:"release_source,omitempty" json:"release_source,omitempty"`
	Targets       []Target       `yaml:"targets" json:"targets"`
}

// ReleaseSource identifies where published versions and artifacts are discovered.
type ReleaseSource struct {
	Type       string `yaml:"type" json:"type"`
	Repository string `yaml:"repository,omitempty" json:"repository,omitempty"`
	TagPrefix  string `yaml:"tag_prefix,omitempty" json:"tag_prefix,omitempty"`
}

type Product struct {
	ID        string `yaml:"id" json:"id"`
	Name      string `yaml:"name" json:"name"`
	Publisher string `yaml:"publisher" json:"publisher"`
	BundleID  string `yaml:"bundle_id,omitempty" json:"bundle_id,omitempty"`
	Homepage  string `yaml:"homepage,omitempty" json:"homepage,omitempty"`
}

type VersionSource struct {
	File string `yaml:"file,omitempty" json:"file,omitempty"`
	Path string `yaml:"path,omitempty" json:"path,omitempty"`
	Env  string `yaml:"env,omitempty" json:"env,omitempty"`
}

type Channel struct {
	ID         string `yaml:"id" json:"id"`
	Default    bool   `yaml:"default,omitempty" json:"default,omitempty"`
	Prerelease bool   `yaml:"prerelease,omitempty" json:"prerelease,omitempty"`
}

type Target struct {
	ID        string       `yaml:"id" json:"id"`
	OS        string       `yaml:"os" json:"os"`
	Arch      string       `yaml:"arch" json:"arch"`
	Component string       `yaml:"component" json:"component"`
	Channels  []string     `yaml:"channels" json:"channels"`
	Build     BuildSpec    `yaml:"build" json:"build"`
	Package   PackageSpec  `yaml:"package" json:"package"`
	Install   InstallSpec  `yaml:"install" json:"install"`
	Signing   *SigningSpec `yaml:"signing,omitempty" json:"signing,omitempty"`
}

type BuildSpec struct {
	Runner     string    `yaml:"runner" json:"runner"`
	Toolchains []string  `yaml:"toolchains,omitempty" json:"toolchains,omitempty"`
	Steps      []Command `yaml:"steps" json:"steps"`
	Outputs    []Output  `yaml:"outputs" json:"outputs"`
}

type Command struct {
	Name             string            `yaml:"name" json:"name"`
	Command          []string          `yaml:"command" json:"command"`
	WorkingDirectory string            `yaml:"working_directory,omitempty" json:"working_directory,omitempty"`
	Env              map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
}

type Output struct {
	From string `yaml:"from" json:"from"`
	To   string `yaml:"to" json:"to"`
}

type PackageSpec struct {
	Format   string `yaml:"format" json:"format"`
	Entry    string `yaml:"entry" json:"entry"`
	Artifact string `yaml:"artifact" json:"artifact"`
	Source   string `yaml:"source,omitempty" json:"source,omitempty"`
}

type InstallSpec struct {
	Root           string `yaml:"root" json:"root"`
	Entry          string `yaml:"entry" json:"entry"`
	DataDir        string `yaml:"data_dir" json:"data_dir"`
	MSIDirProperty string `yaml:"msi_dir_property,omitempty" json:"msi_dir_property,omitempty"`
}

type SigningSpec struct {
	Required     bool      `yaml:"required" json:"required"`
	RequiresEnv  []string  `yaml:"requires_env,omitempty" json:"requires_env,omitempty"`
	Verify       string    `yaml:"verify,omitempty" json:"verify,omitempty"`
	Commands     []Command `yaml:"commands,omitempty" json:"commands,omitempty"`
	PostCommands []Command `yaml:"post_commands,omitempty" json:"post_commands,omitempty"`
}

var (
	productIDPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}$`)
	targetIDPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	channelPattern    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	componentPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	sourcePattern     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	envNamePattern    = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
)

// Load reads, schema-validates, and semantically validates a product manifest.
func Load(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read product manifest %s: %w", path, err)
	}
	return LoadBytes(data)
}

// LoadBytes schema-validates and semantically validates manifest bytes.
func LoadBytes(data []byte) (*Manifest, error) {
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("decode product manifest: %w", err)
	}
	var doc any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("decode product manifest for schema validation: %w", err)
	}
	doc = normalizeYAML(doc)
	if err := validateSchema(doc); err != nil {
		return nil, err
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func validateSchema(doc any) error {
	data, err := schemas.FS.ReadFile("product.schema.json")
	if err != nil {
		return fmt.Errorf("read embedded product schema: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	const schemaURL = "mem://product.schema.json"
	if err := compiler.AddResource(schemaURL, bytes.NewReader(data)); err != nil {
		return fmt.Errorf("load product schema: %w", err)
	}
	schema, err := compiler.Compile(schemaURL)
	if err != nil {
		return fmt.Errorf("compile product schema: %w", err)
	}
	if err := schema.Validate(doc); err != nil {
		return fmt.Errorf("product manifest violates schema: %w", err)
	}
	return nil
}

func normalizeYAML(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[key] = normalizeYAML(child)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[fmt.Sprint(key)] = normalizeYAML(child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = normalizeYAML(child)
		}
		return out
	default:
		return value
	}
}

// Validate performs semantic checks that JSON Schema cannot express cleanly.
func (m *Manifest) Validate() error {
	if m.SchemaVersion != 1 {
		return fmt.Errorf("unsupported manifest schema_version %d", m.SchemaVersion)
	}
	if !productIDPattern.MatchString(m.Product.ID) {
		return fmt.Errorf("invalid product.id %q", m.Product.ID)
	}
	if strings.TrimSpace(m.Product.Name) == "" || strings.TrimSpace(m.Product.Publisher) == "" {
		return fmt.Errorf("product.name and product.publisher are required")
	}
	if m.Version.Env == "" && (m.Version.File == "" || m.Version.Path == "") {
		return fmt.Errorf("version must define env or file plus path")
	}
	if (m.Version.File == "") != (m.Version.Path == "") {
		return fmt.Errorf("version file and path must be defined together")
	}

	channels := make(map[string]struct{}, len(m.Channels))
	defaultChannels := 0
	for _, channel := range m.Channels {
		if !channelPattern.MatchString(channel.ID) {
			return fmt.Errorf("invalid channel id %q", channel.ID)
		}
		if _, exists := channels[channel.ID]; exists {
			return fmt.Errorf("duplicate channel id %q", channel.ID)
		}
		channels[channel.ID] = struct{}{}
		if channel.Default {
			defaultChannels++
		}
		if channel.ID == "stable" && channel.Prerelease {
			return fmt.Errorf("stable channel cannot be marked prerelease")
		}
	}
	if defaultChannels != 1 {
		return fmt.Errorf("exactly one default channel is required, got %d", defaultChannels)
	}
	if m.ReleaseSource != nil {
		if !sourcePattern.MatchString(m.ReleaseSource.Type) {
			return fmt.Errorf("release_source.type %q is invalid", m.ReleaseSource.Type)
		}
		switch m.ReleaseSource.Type {
		case "github":
			if !repositoryPattern.MatchString(m.ReleaseSource.Repository) {
				return fmt.Errorf("release_source.repository must be owner/repository for github")
			}
		}
	}

	targetIDs := make(map[string]struct{}, len(m.Targets))
	artifacts := make(map[string]struct{}, len(m.Targets))
	for i := range m.Targets {
		target := &m.Targets[i]
		if !targetIDPattern.MatchString(target.ID) {
			return fmt.Errorf("invalid target id %q", target.ID)
		}
		if _, exists := targetIDs[target.ID]; exists {
			return fmt.Errorf("duplicate target id %q", target.ID)
		}
		targetIDs[target.ID] = struct{}{}
		if !componentPattern.MatchString(target.Component) {
			return fmt.Errorf("target %s has invalid component %q", target.ID, target.Component)
		}
		if err := validatePlatform(target); err != nil {
			return err
		}
		for _, channel := range target.Channels {
			if _, ok := channels[channel]; !ok {
				return fmt.Errorf("target %s references unknown channel %q", target.ID, channel)
			}
		}
		if strings.TrimSpace(target.Build.Runner) == "" {
			return fmt.Errorf("target %s build.runner is required", target.ID)
		}
		vars := TemplateVars(m, target, "0.0.0")
		for _, step := range target.Build.Steps {
			if err := validateCommand(step); err != nil {
				return fmt.Errorf("target %s: %w", target.ID, err)
			}
			for _, arg := range step.Command {
				if _, err := RenderTemplate(arg, vars); err != nil {
					return fmt.Errorf("target %s build step %q: %w", target.ID, step.Name, err)
				}
			}
		}
		for _, step := range signingCommands(target) {
			if err := validateCommand(step); err != nil {
				return fmt.Errorf("target %s: %w", target.ID, err)
			}
		}
		if err := validateSigning(target); err != nil {
			return err
		}
		for _, output := range target.Build.Outputs {
			if err := validateOutput(target.ID, output); err != nil {
				return err
			}
		}
		if err := validatePackage(target); err != nil {
			return err
		}
		if err := validateInstall(target); err != nil {
			return err
		}
		artifact, err := RenderTemplate(target.Package.Artifact, vars)
		if err != nil {
			return fmt.Errorf("target %s artifact: %w", target.ID, err)
		}
		if _, exists := artifacts[artifact]; exists {
			return fmt.Errorf("duplicate release artifact %q", artifact)
		}
		artifacts[artifact] = struct{}{}
	}
	return nil
}

func signingCommands(target *Target) []Command {
	if target.Signing == nil {
		return nil
	}
	commands := make([]Command, 0, len(target.Signing.Commands)+len(target.Signing.PostCommands))
	commands = append(commands, target.Signing.Commands...)
	commands = append(commands, target.Signing.PostCommands...)
	return commands
}

func validateSigning(target *Target) error {
	signing := target.Signing
	if signing == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(signing.RequiresEnv))
	for _, name := range signing.RequiresEnv {
		if !envNamePattern.MatchString(name) {
			return fmt.Errorf("target %s signing.requires_env contains invalid name %q", target.ID, name)
		}
		if _, exists := seen[name]; exists {
			return fmt.Errorf("target %s signing.requires_env duplicates %q", target.ID, name)
		}
		seen[name] = struct{}{}
	}
	switch signing.Verify {
	case "":
	case "codesign", "notarized":
		if target.OS != "darwin" {
			return fmt.Errorf("target %s signing.verify %q requires darwin", target.ID, signing.Verify)
		}
	case "authenticode":
		if target.OS != "windows" {
			return fmt.Errorf("target %s signing.verify %q requires windows", target.ID, signing.Verify)
		}
	default:
		return fmt.Errorf("target %s signing.verify %q is unsupported", target.ID, signing.Verify)
	}
	if signing.Required && len(signing.Commands) == 0 && len(signing.PostCommands) == 0 {
		return fmt.Errorf("target %s requires signing but declares no signing commands", target.ID)
	}
	return nil
}

func validatePlatform(target *Target) error {
	switch target.OS {
	case "darwin", "windows", "linux":
	default:
		return fmt.Errorf("target %s has unsupported os %q", target.ID, target.OS)
	}
	switch target.Arch {
	case "amd64", "arm64", "universal":
	default:
		return fmt.Errorf("target %s has unsupported arch %q", target.ID, target.Arch)
	}
	if target.Arch == "universal" && target.OS != "darwin" {
		return fmt.Errorf("target %s uses universal arch outside darwin", target.ID)
	}
	return nil
}

func validateCommand(step Command) error {
	if strings.TrimSpace(step.Name) == "" || len(step.Command) == 0 || strings.TrimSpace(step.Command[0]) == "" {
		return fmt.Errorf("build command must have a name and non-empty argv")
	}
	for _, arg := range step.Command {
		if strings.ContainsRune(arg, '\x00') {
			return fmt.Errorf("command %q contains a NUL byte", step.Name)
		}
	}
	if step.WorkingDirectory != "" {
		if err := validateRelativePath(step.WorkingDirectory, "working_directory"); err != nil {
			return fmt.Errorf("command %q: %w", step.Name, err)
		}
	}
	for key := range step.Env {
		if strings.HasPrefix(key, "INSTALLER_") {
			return fmt.Errorf("command %q cannot override reserved INSTALLER_ environment variables", step.Name)
		}
	}
	return nil
}

func validateOutput(targetID string, output Output) error {
	if err := validateRelativePath(output.From, "build output from"); err != nil {
		return fmt.Errorf("target %s: %w", targetID, err)
	}
	if !strings.HasPrefix(output.To, "payload/") {
		return fmt.Errorf("target %s output %q must name an entry under payload/", targetID, output.To)
	}
	rel := strings.TrimPrefix(output.To, "payload/")
	if rel == "" {
		return fmt.Errorf("target %s output to must name a payload entry", targetID)
	}
	if err := validateRelativePath(rel, "build output to"); err != nil {
		return fmt.Errorf("target %s: %w", targetID, err)
	}
	return nil
}

func validatePackage(target *Target) error {
	switch target.Package.Format {
	case "zip", "tar.gz":
		if len(target.Build.Outputs) == 0 {
			return fmt.Errorf("target %s payload package requires at least one build output", target.ID)
		}
		if target.Package.Source != "" {
			return fmt.Errorf("target %s package.source is only valid for native package formats", target.ID)
		}
	case "dmg":
		if target.OS != "darwin" {
			return fmt.Errorf("target %s dmg package requires darwin", target.ID)
		}
		if strings.TrimSpace(target.Package.Source) == "" {
			return fmt.Errorf("target %s dmg package requires package.source", target.ID)
		}
		if len(target.Build.Outputs) > 0 {
			return fmt.Errorf("target %s native package source cannot use build.outputs", target.ID)
		}
	case "msi":
		if target.OS != "windows" {
			return fmt.Errorf("target %s msi package requires windows", target.ID)
		}
		if strings.TrimSpace(target.Package.Source) == "" {
			return fmt.Errorf("target %s msi package requires package.source", target.ID)
		}
		if len(target.Build.Outputs) > 0 {
			return fmt.Errorf("target %s native package source cannot use build.outputs", target.ID)
		}
	default:
		return fmt.Errorf("target %s has unsupported package format %q", target.ID, target.Package.Format)
	}
	if !strings.Contains(target.Package.Artifact, "${version}") {
		return fmt.Errorf("target %s artifact %q must contain ${version}", target.ID, target.Package.Artifact)
	}
	if err := validateRelativePath(target.Package.Entry, "package entry"); err != nil {
		return fmt.Errorf("target %s: %w", target.ID, err)
	}
	if target.Package.Source != "" {
		if err := validateRelativePath(target.Package.Source, "package source"); err != nil {
			return fmt.Errorf("target %s: %w", target.ID, err)
		}
	}
	if strings.ContainsAny(target.Package.Artifact, `/\`) {
		return fmt.Errorf("target %s artifact must be a file name without path separators", target.ID)
	}
	return nil
}

func validateInstall(target *Target) error {
	if strings.TrimSpace(target.Install.Root) == "" || strings.TrimSpace(target.Install.DataDir) == "" {
		return fmt.Errorf("target %s install.root and install.data_dir are required", target.ID)
	}
	if strings.ContainsRune(target.Install.Root, '\x00') || strings.ContainsRune(target.Install.DataDir, '\x00') {
		return fmt.Errorf("target %s install paths contain a NUL byte", target.ID)
	}
	if err := validateRelativePath(target.Install.Entry, "install entry"); err != nil {
		return fmt.Errorf("target %s: %w", target.ID, err)
	}
	if target.Install.MSIDirProperty != "" {
		if target.Package.Format != "msi" {
			return fmt.Errorf("target %s install.msi_dir_property is only valid for msi packages", target.ID)
		}
		if !envNamePattern.MatchString(target.Install.MSIDirProperty) {
			return fmt.Errorf("target %s install.msi_dir_property %q is invalid", target.ID, target.Install.MSIDirProperty)
		}
	}
	return nil
}

func validateRelativePath(value, label string) error {
	if value == "" {
		return fmt.Errorf("%s is empty", label)
	}
	if strings.ContainsRune(value, '\x00') {
		return fmt.Errorf("%s contains a NUL byte", label)
	}
	if strings.Contains(value, `\`) {
		return fmt.Errorf("%s %q must use forward slashes", label, value)
	}
	if filepath.IsAbs(value) || strings.HasPrefix(value, "/") {
		return fmt.Errorf("%s %q must be relative", label, value)
	}
	clean := filepath.ToSlash(filepath.Clean(value))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("%s %q escapes its root", label, value)
	}
	return nil
}

// Target returns the target with the given id.
func (m *Manifest) Target(id string) (*Target, bool) {
	for i := range m.Targets {
		if m.Targets[i].ID == id {
			return &m.Targets[i], true
		}
	}
	return nil, false
}

// DefaultChannel returns the id of the default channel.
func (m *Manifest) DefaultChannel() string {
	for _, channel := range m.Channels {
		if channel.Default {
			return channel.ID
		}
	}
	return ""
}

// Channel returns the channel with the given id.
func (m *Manifest) Channel(id string) (Channel, bool) {
	for _, channel := range m.Channels {
		if channel.ID == id {
			return channel, true
		}
	}
	return Channel{}, false
}

// TemplateVars returns the supported build template variables for a target.
func TemplateVars(m *Manifest, target *Target, version string) map[string]string {
	return map[string]string{
		"version":    version,
		"product_id": m.Product.ID,
		"component":  target.Component,
		"target_id":  target.ID,
		"os":         target.OS,
		"arch":       target.Arch,
	}
}

var templatePattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// RenderTemplate replaces known ${name} markers and rejects unknown or malformed markers.
func RenderTemplate(input string, vars map[string]string) (string, error) {
	var renderErr error
	rendered := templatePattern.ReplaceAllStringFunc(input, func(match string) string {
		name := templatePattern.FindStringSubmatch(match)[1]
		value, ok := vars[name]
		if !ok {
			renderErr = fmt.Errorf("unknown template variable %q", name)
			return match
		}
		return value
	})
	if renderErr != nil {
		return "", renderErr
	}
	if strings.Contains(rendered, "${") {
		return "", fmt.Errorf("malformed template expression in %q", input)
	}
	return rendered, nil
}

// ResolveVersion reads and validates the product version from its declared source.
func ResolveVersion(m *Manifest, productRoot string, lookup func(string) string) (string, error) {
	if lookup == nil {
		lookup = os.Getenv
	}
	var version string
	switch {
	case m.Version.Env != "":
		version = lookup(m.Version.Env)
		if version == "" {
			return "", fmt.Errorf("version environment variable %s is empty", m.Version.Env)
		}
	case m.Version.File != "":
		if err := validateRelativePath(m.Version.File, "version file"); err != nil {
			return "", err
		}
		filePath := filepath.Join(productRoot, filepath.FromSlash(m.Version.File))
		data, err := os.ReadFile(filePath)
		if err != nil {
			return "", fmt.Errorf("read version file %s: %w", filePath, err)
		}
		doc, err := parseVersionDocument(data)
		if err != nil {
			return "", fmt.Errorf("parse version file %s: %w", filePath, err)
		}
		value, err := lookupDotPath(doc, m.Version.Path)
		if err != nil {
			return "", fmt.Errorf("version path %s in %s: %w", m.Version.Path, filePath, err)
		}
		version = value
	default:
		return "", fmt.Errorf("manifest has no version source")
	}
	if _, err := semver.Parse(version); err != nil {
		return "", fmt.Errorf("product version is invalid: %w", err)
	}
	return version, nil
}

// MaterializeVersion temporarily writes version to the manifest's version file for a build.
// The returned restore function must be called after build steps finish.
func MaterializeVersion(m *Manifest, productRoot, version string) (func() error, error) {
	noop := func() error { return nil }
	if m.Version.File == "" {
		return noop, nil
	}
	if _, err := semver.Parse(version); err != nil {
		return nil, fmt.Errorf("invalid version: %w", err)
	}
	if err := validateRelativePath(m.Version.File, "version file"); err != nil {
		return nil, err
	}
	filePath := filepath.Join(productRoot, filepath.FromSlash(m.Version.File))
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, fmt.Errorf("stat version file %s: %w", filePath, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("version file %s is not a regular file", filePath)
	}
	original, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read version file %s: %w", filePath, err)
	}
	doc, err := parseVersionDocument(original)
	if err != nil {
		return nil, fmt.Errorf("parse version file %s: %w", filePath, err)
	}
	current, err := lookupDotPath(doc, m.Version.Path)
	if err != nil {
		return nil, fmt.Errorf("version path %s in %s: %w", m.Version.Path, filePath, err)
	}
	if current == version {
		return noop, nil
	}
	var rendered []byte
	if json.Valid(original) {
		if err := setDotPath(doc, m.Version.Path, version); err != nil {
			return nil, fmt.Errorf("version path %s in %s: %w", m.Version.Path, filePath, err)
		}
		var buf bytes.Buffer
		encoder := json.NewEncoder(&buf)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(doc); err != nil {
			return nil, fmt.Errorf("encode version file %s: %w", filePath, err)
		}
		rendered = buf.Bytes()
	} else {
		var node yaml.Node
		if err := yaml.Unmarshal(original, &node); err != nil {
			return nil, fmt.Errorf("parse version file %s: %w", filePath, err)
		}
		if err := setYAMLNodePath(&node, m.Version.Path, version); err != nil {
			return nil, fmt.Errorf("version path %s in %s: %w", m.Version.Path, filePath, err)
		}
		var buf bytes.Buffer
		encoder := yaml.NewEncoder(&buf)
		encoder.SetIndent(2)
		if err := encoder.Encode(&node); err != nil {
			return nil, fmt.Errorf("encode version file %s: %w", filePath, err)
		}
		if err := encoder.Close(); err != nil {
			return nil, fmt.Errorf("encode version file %s: %w", filePath, err)
		}
		rendered = buf.Bytes()
	}
	mode := info.Mode().Perm()
	if err := os.WriteFile(filePath, rendered, mode); err != nil {
		return nil, fmt.Errorf("write version file %s: %w", filePath, err)
	}
	restored := false
	return func() error {
		if restored {
			return nil
		}
		restored = true
		if err := os.WriteFile(filePath, original, mode); err != nil {
			return fmt.Errorf("restore version file %s: %w", filePath, err)
		}
		return nil
	}, nil
}

func parseVersionDocument(data []byte) (any, error) {
	if json.Valid(data) {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		var doc any
		if err := decoder.Decode(&doc); err != nil {
			return nil, err
		}
		return doc, nil
	}
	var doc any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return normalizeYAML(doc), nil
}

func setDotPath(doc any, path, value string) error {
	if path == "" {
		return fmt.Errorf("path is empty")
	}
	segments := strings.Split(path, ".")
	current := doc
	for index, segment := range segments {
		object, ok := current.(map[string]any)
		if !ok {
			return fmt.Errorf("segment %q does not refer to an object", segment)
		}
		next, ok := object[segment]
		if !ok {
			return fmt.Errorf("segment %q was not found", segment)
		}
		if index == len(segments)-1 {
			if _, ok := next.(string); !ok {
				return fmt.Errorf("value is %T, expected string", next)
			}
			object[segment] = value
			return nil
		}
		current = next
	}
	return nil
}

func setYAMLNodePath(doc *yaml.Node, path, value string) error {
	if path == "" {
		return fmt.Errorf("path is empty")
	}
	node := doc
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) != 1 {
			return fmt.Errorf("document is empty")
		}
		node = node.Content[0]
	}
	segments := strings.Split(path, ".")
	for index, segment := range segments {
		if node.Kind != yaml.MappingNode {
			return fmt.Errorf("segment %q does not refer to an object", segment)
		}
		found := false
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Value != segment {
				continue
			}
			found = true
			child := node.Content[i+1]
			if index == len(segments)-1 {
				if child.Kind != yaml.ScalarNode {
					return fmt.Errorf("value is not a scalar")
				}
				child.Tag = "!!str"
				child.Value = value
				return nil
			}
			node = child
			break
		}
		if !found {
			return fmt.Errorf("segment %q was not found", segment)
		}
	}
	return nil
}

func lookupDotPath(doc any, path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}
	current := doc
	for _, segment := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return "", fmt.Errorf("segment %q does not refer to an object", segment)
		}
		next, ok := object[segment]
		if !ok {
			return "", fmt.Errorf("segment %q was not found", segment)
		}
		current = next
	}
	value, ok := current.(string)
	if !ok {
		return "", fmt.Errorf("value is %T, expected string", current)
	}
	return value, nil
}
