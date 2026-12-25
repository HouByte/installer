// Package source resolves published release asset locations from manifest providers.
package source

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
)

// Resolver handles one release source type.
type Resolver interface {
	Type() string
	Validate(spec manifest.ReleaseSource) error
	AssetURL(spec manifest.ReleaseSource, version, asset string) (string, error)
	LatestFeed(ctx context.Context, client *http.Client, token, productID string, spec manifest.ReleaseSource, channel string, allowPrerelease bool) (*protocol.UpdateFeed, error)
}

// Registry maps manifest release source types to resolvers.
type Registry struct {
	resolvers map[string]Resolver
}

// NewRegistry creates a registry containing the supplied resolvers.
func NewRegistry(resolvers ...Resolver) *Registry {
	registry := &Registry{resolvers: make(map[string]Resolver, len(resolvers))}
	for _, resolver := range resolvers {
		registry.Register(resolver)
	}
	return registry
}

// DefaultRegistry returns the built-in providers. GitHub Releases is the only built-in source today.
func DefaultRegistry() *Registry {
	return NewRegistry(githubResolver{})
}

// Register adds or replaces a provider by its manifest type.
func (r *Registry) Register(resolver Resolver) {
	if resolver == nil {
		return
	}
	if r.resolvers == nil {
		r.resolvers = make(map[string]Resolver)
	}
	r.resolvers[resolver.Type()] = resolver
}

// Resolve builds an asset URL using the provider named by the manifest.
func (r *Registry) Resolve(spec manifest.ReleaseSource, version, asset string) (string, error) {
	resolver, ok := r.resolvers[spec.Type]
	if !ok {
		return "", fmt.Errorf("unsupported release_source type %q", spec.Type)
	}
	if err := resolver.Validate(spec); err != nil {
		return "", fmt.Errorf("release_source %s: %w", spec.Type, err)
	}
	return resolver.AssetURL(spec, version, asset)
}

// LatestFeed resolves the newest channel feed through the configured provider.
func (r *Registry) LatestFeed(ctx context.Context, client *http.Client, token, productID string, spec manifest.ReleaseSource, channel string, allowPrerelease bool) (*protocol.UpdateFeed, error) {
	resolver, ok := r.resolvers[spec.Type]
	if !ok {
		return nil, fmt.Errorf("unsupported release_source type %q", spec.Type)
	}
	if err := resolver.Validate(spec); err != nil {
		return nil, fmt.Errorf("release_source %s: %w", spec.Type, err)
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return resolver.LatestFeed(ctx, client, token, productID, spec, channel, allowPrerelease)
}
