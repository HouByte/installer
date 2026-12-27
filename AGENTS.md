# Installer Collaboration Guide

This repository contains the shared installer runtime, release protocol, reusable CI, and generic product templates/fixtures for HouByte desktop and service products.

## Product boundary

- The installer is written in Go so it can ship as a small cross-platform binary. Go is an implementation choice, not a constraint on target products.
- Target products may use any language, build system, desktop shell, or service runtime.
- Flanker is the first reference product; its product manifest and release workflow live in the Flanker repository. Do not copy Flanker business logic into shared packages.
- Shared code owns manifests, release metadata, transactions, verification, and lifecycle semantics.
- Product repositories own source, build commands, migrations, smoke tests, signing credentials, notarization credentials, and release permissions.

## Source of truth

1. `AGENTS.md` defines repository rules and boundaries.
2. `schemas/` defines the machine-readable product and release contracts.
3. Each product repository's `release/product.yaml` is the only per-product configuration source; this repository owns schemas, shared engines, templates, and test fixtures.
4. `docs/` contains stable design and operating documentation.
5. `docs/drafts/` is a local, ignored scratch area. Never commit drafts, prototypes, or notes from that directory.

When behavior and documentation disagree, fix the implementation and contract together. Do not add hidden per-product branches in generic code.

## Layout

- `cmd/installer/`: CLI entry point.
- `internal/manifest/`: strict product manifest loading and validation.
- `internal/protocol/`: `RELEASE.json`, update feed, checksum, and semver models.
- `internal/archive/`: safe archive extraction and deterministic packaging.
- `internal/install/`: install/update/repair/rollback/uninstall engine and state.
- `internal/release/`: manifest-driven build matrix, build, finalize, and verification.
- `internal/ci/`: changed-file classification that lets CI skip unchanged work.
- `internal/platform/`: OS path resolution and process environment helpers.
- `schemas/`: JSON Schemas for product manifests, release metadata, and update feeds.
- `tests/fixtures/`: generic product fixtures used by repository CI.
- `templates/`: copyable product starter templates that consume the same schemas and workflows.
- `.github/workflows/`: repository CI and reusable release workflow.
- `.skills/`: the single physical skill directory. `.agents/skills` and `.claude/skills` are symlinks to it.

## Architecture invariants

- A product manifest is data, not executable shell. Commands are argv arrays; never concatenate untrusted strings into a shell command.
- Every downloadable package must be verified by SHA-256 before extraction. Production update feeds must also be transport-authenticated (HTTPS) and may carry platform signatures.
- Archives are extracted into a temporary directory with path traversal, symlink, and special-file checks.
- Installs use staged replacement and a journal. A failed update must leave the previous installation runnable or recover it on the next invocation.
- User data is preserved by default. Only explicit `uninstall --purge-data` may remove the declared data directory.
- The installer never stores signing keys, notarization credentials, API tokens, or release publishing credentials.
- Shared CI may build, package, verify, and test generic lifecycle behavior. Product credentials stay in the product repository or a product-scoped environment.
- Build version extraction and published-release discovery are separate concerns. GitHub Releases is the only built-in release source; additional sources implement the provider boundary without changing lifecycle code.
- Release metadata uses the schema in `schemas/release.schema.json`; checksums use lowercase SHA-256 hex and standard `SHA256SUMS` lines.
- Native package adapters (DMG/PKG/MSI/NSIS) may be added later, but they must implement the same transaction and verification interfaces.
- Flanker's current `scripts/package-release.sh` and built-in installer are migration inputs, not canonical shared implementations. Replace them with the shared release workflow and installer instead of copying them into new products.
- Templates must remain schema-valid, contain no product credentials or business logic, and call the shared workflow rather than duplicating it.

## Language policy

- Go source comments: English, concise, and only for non-obvious intent or constraints.
- Error messages and log fields: English.
- Identifiers, package names, JSON/YAML keys, and commit messages: English.
- `AGENTS.md`, skills, and repository automation text: English.
- User-facing documentation in `README.md` and `docs/*.md`: Chinese unless a document is explicitly English-only.
- Commit messages use Conventional Commits in imperative English, at most 72 characters, with no trailing period.

## Engineering discipline

- Verify repository facts with files or commands before changing them.
- Prefer the standard library. Add a dependency only when it materially reduces security or correctness risk.
- Validate inputs at every external boundary: manifest, archive, checksum file, release metadata, and CLI arguments.
- Fail closed on checksum, signature, extraction, transaction, and cleanup errors that affect installation integrity.
- Keep generic packages independent from Flanker names, paths, bundle IDs, or workflow tokens.
- Tests must use temporary directories and must never touch a real user installation or application data directory.
- Do not commit generated output (`dist/`, build caches, logs, local state, or `docs/drafts/`).

## Common commands

```sh
make check
make test
make validate
make build
make repo-check
```

## Git workflow

- Create a topic branch from `main` for each logical change: `<type>/<slug>`.
- Keep commits focused and linear. Use rebase, not merge commits.
- Do not force-push or rewrite shared history.
- Do not commit or push unrelated work. Before pushing, inspect `git status`, `git log`, and the remote state.
