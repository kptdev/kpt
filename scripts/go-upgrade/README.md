# Go Upgrade Utility

Upgrades Go and golangci-lint in krm-functions-sdk, kpt, krm-functions-catalog and porch, and opens a draft PR in each repo.

## Before you start

1. Fork the four repos to your GitHub account.
2. Install bash 4.3 or newer (macOS ships 3.2: `brew install bash`), `go`, `jq`, `curl` and `gh`, and check that `git clone` works over SSH.
3. Set your GitHub user (or org) for this shell:

   ```bash
   export FORK_OWNER=myuser
   ```

## Upgrade a repo

1. Set the new versions in `config.env`:

   ```bash
   TARGET_GO_VERSION="1.27.5"
   TARGET_GOLANGCI_LINT_VERSION="2.16.0"
   ```

2. Run the upgrade for one repo:

   ```bash
   ./upgrade.sh go-version --repo=kpt
   ```

   If your `go` is a different version, add `GOTOOLCHAIN=go1.27.5` in front of the command.

3. Look at the changes:

   ```bash
   git -C workspace/kpt diff
   ```

4. If they look right, run it again with `--push` to open a draft PR:

   ```bash
   ./upgrade.sh go-version --repo=kpt --push
   ```

Repeat for each repo. The script never pushes to `kptdev` directly. It pushes to your fork and opens the PR from there.

`workspace/` holds the script's own clones and is reset on every run. If you change `FORK_OWNER`, delete `workspace/` first.

## Other commands

| Command | Upgrades |
|---|---|
| `go-version` | Go and golangci-lint |
| `lint-version` | golangci-lint only |
| `cross-deps` | Dependencies on the other three repos |
| `all` | All of the above |

Add `--continue` to keep going after a failure.

## Tell the tool about your repo: `.go-upgrade.conf`

Each repo has a `.go-upgrade.conf` file at its root. It lists the places outside `go.mod` that contain a Go version, so the tool can update them. If you add or change one of those files, update `.go-upgrade.conf` in the same PR.

```
# File that sets GOLANGCI_LINT_VERSION
lint-makefile   make/go.mk
# Keep this module's Go version (for libraries other projects use)
pin-go          api
# Skip this module
exclude-module  third_party/*

# ref FILE|full or minor|COUNT|LINE|IMAGE
ref  Makefile|full|1|export GOLANG_BOOKWORM_VERSION \?= {VER}-bookworm|golang:{VER}-bookworm

# audit-ignore FILE|TEXT|REASON
audit-ignore  docs/config.toml|*|needs a manual decision
```

Comments go on their own line, starting with `#`.

A `ref` line says: in `FILE`, exactly `COUNT` lines look like `LINE`, and `{VER}` is the Go version. `full` means `1.27.5` and `minor` means `1.27`. If you give an `IMAGE`, the tool checks that it exists before changing the line.

`LINE` is a regular expression for the whole line, so put `\` before `.`, `+`, `?` and `*` when you mean the character itself. `(`, `)` and `|` aren't allowed.

## If something fails

If anything fails, nothing is pushed. Fix the problem and run the command again.

| You see | Do this |
|---|---|
| `no .go-upgrade.conf in the repo` | Add one to the repo (copy the example above) |
| `unmanaged stale Go version: FILE:LINE: TEXT` | Add a `ref` for that line to `.go-upgrade.conf`, or an `audit-ignore` with `TEXT` |
| `expected N line(s) matching ..., found M` | The file changed. Update its `ref` |
| `image tag not found` | The image isn't published yet. Try again later |
| `HTTP 429` | Docker Hub is rate limiting you. Try again later, or check the tag yourself and add `GO_VERSION_SKIP_IMAGE_CHECK=true` in front of the command |
| `refusing to downgrade` | That file is already newer than `config.env`. Raise the version in `config.env` |
| `vet:` or `build:` | The repo's code needs a fix. Fix it and run again |

To try a `.go-upgrade.conf` change before it's merged, save it as `<dir>/<repo>.conf` (for example `/tmp/confs/porch.conf`) and add `GO_UPGRADE_CONF_DIR=<dir>` in front of the command.

## Do by hand

- kpt `make/info.mk`: set `GOLANG_VERSION` to the newest `goreleaser-cross` tag.
- porch `docs/config.toml`: update the `version_go*` values.
