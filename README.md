# git-branch-prune

Small Go CLI that **deletes local git branches** that are **not** listed in a YAML allowlist. It uses **only the Go standard library** and shells out to `git`.

## Requirements

- Go **1.26.2+** (for `go build` / `go install`)
- `git` on `PATH`

## Build

```bash
cd ~/projects/git-branch-prune
go build -o git-branch-prune .
```

Install into `$GOBIN` or `$GOPATH/bin`:

```bash
cd ~/projects/git-branch-prune
go install .
```

## Configuration (YAML)

The config file answers one question: **which local branch names must never be deleted?**
Every other **local** branch (not in that list) is a candidate for pruning.

Only a **small subset** of YAML is supported (stdlib parser); stick to the patterns below.

### Format 1 — `keep:` key (recommended)

The file is a mapping with a single key `keep` whose value is a **sequence of strings** (one branch name per line).

**Minimal example** (`branches.yaml`):

```yaml
keep:
  - main
```

**Typical multi-branch repo:**

```yaml
keep:
  - main
  - develop
  - staging

  # long-lived release lines
  - release/1.x
  - release/2.x
```

**With comments and blank lines** (both are ignored):

```yaml
# Production integration branch — always keep
keep:
  - main

  # team integration
  - develop
```

**Slashes and special-looking names** — use a plain list entry; quote if you prefer:

```yaml
keep:
  - main
  - feature/oauth-2024          # unquoted is fine
  - 'legacy/weird branch name'   # optional quotes for readability
```

**Document start marker** (optional, ignored by the tool):

```yaml
---
keep:
  - main
  - develop
...
```

### Format 2 — root-level list (no `keep:` key)

The **entire file** is a YAML list of branch strings. Same semantics as `keep:`, different layout.

```yaml
- main
- develop

# comments still ok
- hotfix/ci
```

This is equivalent to:

```yaml
keep:
  - main
  - develop
  - hotfix/ci
```

### What is *not* supported

Examples that **will not work** as intended:

```yaml
# NOT SUPPORTED — flow style / inline list
keep: [main, develop]

# NOT SUPPORTED — extra mapping keys (only `keep` + list is parsed in format 1)
keep:
  - main
other_key: true
```

### Rules summary

| Rule | Detail |
|------|--------|
| Branch names | Must match **exactly** the output of `git branch` (no `refs/heads/` prefix). |
| Comments | Lines starting with `#`; inline ` # comment` on a list line is stripped. |
| Markers | `---` and `...` lines are ignored. |
| Quoting | Single or double quotes around a branch name are optional unless you want spaces in the name. |

If the parser cannot find a non-empty list of names, the tool exits with an error (it will not delete all branches by mistake).

## Flags

| Flag | Default | Meaning |
|------|---------|--------|
| `-config` | `branches.yaml` | Path to the YAML allowlist |
| `-repo` | `.` | Git working tree to operate on |
| `-dry-run` | `true` | Only print branches that would be deleted |
| `-apply` | `false` | Actually delete local branches |
| `-force` | `false` | Always use `git branch -D` (never try `-d` first) |

**Dry-run:**

- With defaults, the tool **does not delete** anything; it prints `would delete …` for each branch.
- **`-apply`** performs deletions. If you pass **`-apply`**, it deletes even when **`-dry-run` is still `true`**.
- **`-dry-run=false`** without **`-apply`** is invalid and exits with status **2**.

## Examples

Preview what would be removed (run from your repo, or pass `-repo`):

```bash
git-branch-prune -config branches.yaml
# or explicitly:
git-branch-prune -repo /path/to/repo -config /path/to/branches.yaml
```

Run from the tool source tree without installing:

```bash
cd ~/projects/git-branch-prune
go run . -repo /path/to/repo -config /path/to/branches.yaml
```

Use a config path and repository path:

```bash
git-branch-prune -config ~/cfg/branches.yaml -repo ~/src/myproject
```

Delete branches listed for pruning (**default:** try `git branch -d` first; if Git says the branch is **not fully merged**, it **retries with `git branch -D`** and prints a short note on stderr):

```bash
git-branch-prune -config branches.yaml -apply
```

Always use **`git branch -D`** only (no `-d` attempt—useful if you want one predictable command):

```bash
git-branch-prune -config branches.yaml -apply -force
```

## Behaviour notes

- The **current branch** must appear in the keep list (or you must switch to a kept branch); otherwise the tool exits with an error.
- Only **local** branches under `refs/heads/` are considered (no remote-only branches).
- If every local branch is in the keep list, it prints `nothing to delete`.
- **Merge check:** Without **`-force`**, deletion uses **`-d`** first. Unmerged branches are still removed via an automatic **`-D`** retry when Git reports *not fully merged* other errors from **`-d`** are not retried.

## License

Use and modify as you like for your own workflows.
