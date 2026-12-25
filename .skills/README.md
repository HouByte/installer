# Skills

`.skills/` is the single physical directory for repository-local skills. `.agents/skills` and `.claude/skills` are symlinks to it, so Codex, Claude, and compatible agents see the same files without duplicates.

| Skill | Purpose |
|---|---|
| `installer-platform` | Architecture, safety invariants, manifest/release boundaries, and verification workflow for this repository. |

Run `./scripts/sync-skills.sh` after cloning on a platform where symlinks were not preserved. Run `./scripts/sync-skills.sh --list` to list installed skills.
