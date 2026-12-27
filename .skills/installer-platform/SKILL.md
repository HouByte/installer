---
name: installer-platform
description: Design, implement, review, or extend the shared installer and release platform in this repository. Use for product manifests, release protocol changes, lifecycle transactions, CI workflows, or Flanker onboarding.
---

# Installer Platform

## Start here

Read `AGENTS.md`, then the relevant contract in `schemas/` and the closest implementation package under `internal/`.

CI scheduling questions (skipping unchanged build or packaging work) belong to `internal/ci/`, `docs/ci.md`, and `.github/workflows/reusable-changed-areas.yml`.

## Non-negotiable boundaries

1. Generic code must not contain product IDs, product paths, bundle IDs, signing identities, or Flanker-only branches.
2. Product manifests are declarative data. Commands are argv arrays executed without a shell; do not introduce string-concatenated shell commands.
3. Verify every package against an expected SHA-256 before extraction. Fail closed on mismatch, parse error, unsafe path, symlink, or special file.
4. Install and update must stage beside the install root, journal the switch, and recover the old installation if any step fails.
5. Preserve user data unless the caller explicitly requests `uninstall --purge-data`.
6. Keep credentials out of the repository: no signing keys, notarization profiles, tokens, passwords, or release permissions.
7. Keep build version extraction separate from published-release discovery. GitHub Releases is the built-in release source; add future sources behind the provider boundary.
8. Flanker's legacy release script and built-in installer are migration inputs, not patterns to copy into new products. Prefer manifest build steps, the shared workflow, and the shared installer.
9. Templates under `templates/` must consume the same schemas, protocols, and workflows; do not fork shared logic into a template.
10. `docs/drafts/` is ignored scratch space. Stable contracts belong in `schemas/` and `docs/`.

## Change workflow

- Read `schemas/product.schema.json`, `schemas/release.schema.json`, and the affected docs before changing manifest fields or protocol fields.
- Update schema, Go structs, validation, fixtures, and documentation together.
- Add tests for every security or transaction boundary using `t.TempDir()`.
- Run `make check` before considering the change complete.
- For release or workflow changes, also run `make validate` and `go run ./cmd/installer release verify --manifest products/flanker/product.yaml --dist <fixture>`.

## When adding a product

Start from `templates/product/` when the product fits the standard model, then add only `products/<id>/product.yaml` and product-specific onboarding notes. Do not copy Flanker's transitional scripts. Do not add a new build script unless the manifest cannot express the step cleanly; improve the generic engine instead.
