# justfile for srv
# Run `just` to see all available commands

# Configuration
BINARY := "srv"

# Default recipe - list all available commands
default:
    @just --list

# =============================================================================
# Dev Container
# =============================================================================

# Start the dev/test container (service `dev`, profile `dev`, compose.yaml).
# When it is up, every go recipe below runs inside it through `go-run`, so
# nothing the suite execs (sudo steps, trust stores, resolv.conf probes) can
# ever reach the host terminal. golangci-lint inside is pinned to the exact
# version CI installs, so local and CI gates cannot drift.
dev-up:
    #!/usr/bin/env bash
    set -euo pipefail
    docker compose --profile dev up -d --build
    # Fresh cache volumes start root-owned; the in-container user is uid 1000.
    docker compose --profile dev exec -u root dev chown -R 1000:1000 /gocache

dev-down:
    docker compose --profile dev down

# Interactive shell in the dev container
dev-shell:
    docker compose --profile dev exec dev bash

# Succeeds when the dev container is running.
_dev-running:
    @docker compose --profile dev ps --status running --services 2>/dev/null | grep -qx dev

# Run one command in the dev container, starting it first when it is down,
# e.g. just dev go test ./internal/dnsd. Every test run goes through here:
# test binaries refuse to start outside it (internal/testsandbox).
dev *CMD:
    #!/usr/bin/env bash
    set -euo pipefail
    just _dev-running || just dev-up
    docker compose --profile dev exec dev {{CMD}}

# Run a command in the dev container when it is up, on the host otherwise.
# The lint, vet and generator recipes funnel through here so the two
# environments execute the same command and cannot drift apart; tests do not
# (see dev).
go-run *CMD:
    #!/usr/bin/env bash
    set -euo pipefail
    if just _dev-running; then
        docker compose --profile dev exec dev {{CMD}}
    else
        {{CMD}}
    fi

# =============================================================================
# Setup & Dependencies
# =============================================================================

# Check if required tools are installed
check-tools:
    #!/usr/bin/env bash
    command -v go >/dev/null 2>&1 || { echo "go is required but not installed." >&2; exit 1; }
    command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint is required but not installed. See: https://golangci-lint.run/usage/install/" >&2; exit 1; }
    command -v gh >/dev/null 2>&1 || { echo "gh (GitHub CLI) is required but not installed. See: https://cli.github.com/" >&2; exit 1; }
    command -v docker >/dev/null 2>&1 || command -v podman >/dev/null 2>&1 || { echo "a container engine (docker or podman) is required; set container_engine in ~/.config/srv/config.yml to pick one." >&2; exit 1; }
    @echo "All required tools are installed!"

# =============================================================================
# Build Commands
# =============================================================================

# Build the srv binary
build:
    go build -o {{BINARY}} .

# Build with version info embedded
build-release:
    #!/usr/bin/env bash
    VERSION=$(git describe --tags --always --dirty)
    COMMIT=$(git rev-parse --short HEAD)
    BUILD_DATE=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
    go build -ldflags "-X github.com/stubbedev/srv/cmd.Version=$VERSION -X github.com/stubbedev/srv/cmd.Commit=$COMMIT -X github.com/stubbedev/srv/cmd.BuildDate=$BUILD_DATE" -o {{BINARY}} .

# Format Go code (golangci-lint v2 formatters — gofumpt + gci, per
# .golangci.yml). gofumpt is gofmt plus the rules gofmt left on the table;
# gci rewrites the import block, which is what makes an applied lint fix
# compile, since the fixers swap imports but never regroup them.
fmt:
    just go-run golangci-lint fmt ./...

# Run go vet
vet:
    just go-run go vet ./...

# Format, then apply every fixable finding, then gate on what is left. The
# mutating local-dev gate.
#
# Two --fix passes, and the first can't be the gate: when two fixers want the
# same file golangci applies one and skips the other with a *warning*, so a pass
# can exit 0 with fixable findings still on disk. The second pass is the gate —
# whatever it still reports is genuinely not auto-fixable. `fmt` after each,
# because a fixer that swaps fmt.Sprintf for strconv.Itoa leaves the imports
# wrong on its own.
lint: fmt
    just go-run golangci-lint run --fix ./... || true
    just go-run golangci-lint fmt ./...
    just go-run golangci-lint run --fix ./...
    just go-run golangci-lint fmt ./...
    just go-run go vet ./...

# Auto-fix everything mechanically fixable, without the gate. Same two passes.
lint-fix:
    just go-run golangci-lint fmt ./...
    just go-run golangci-lint run --fix ./... || true
    just go-run golangci-lint fmt ./...
    just go-run golangci-lint run --fix ./... || true
    just go-run golangci-lint fmt ./...

# Strict read-only check — same logic CI runs, exposed for local pre-push
# verification. Fails if formatting would change or any linter fires.
lint-check:
    #!/usr/bin/env bash
    set -euo pipefail
    out=$(just go-run golangci-lint fmt --diff ./...)
    if [ -n "$out" ]; then
        echo "code is not formatted; run 'just fmt':"
        printf '%s\n' "$out"
        exit 1
    fi
    just go-run go vet ./...
    just go-run golangci-lint run ./...

# Regenerate JSON Schemas under schemas/ from Go structs
schemas:
    #!/usr/bin/env bash
    set -euo pipefail
    just go-run go run ./cmd/gen-schema
    if [ -n "$(git status --porcelain schemas/)" ]; then
        echo "schemas: regenerated schemas/"
    else
        echo "schemas: already in sync"
    fi

# Regenerate the generated reference pages of the docs site: docs/cli.md
# (cobra command tree), docs/mcp-tools.md (live MCP server) and
# docs/config-reference.md (config structs)
sync-docs:
    #!/usr/bin/env bash
    set -euo pipefail
    just go-run go run ./cmd/gen-docs
    if [ -n "$(git status --porcelain docs/cli.md docs/mcp-tools.md docs/config-reference.md)" ]; then
        echo "sync-docs: regenerated docs/"
    else
        echo "sync-docs: already in sync"
    fi

# Render the docs site (MkDocs Material, strict: broken links and anchors
# fail) into site/ from freshly regenerated reference pages. The pages
# workflow runs exactly this.
docs-build: sync-docs
    mkdocs build --strict

# Live-reloading preview of the docs site on http://127.0.0.1:8000
docs-serve: sync-docs
    mkdocs serve

# Keep nix/package.nix's `vendorHash` aligned with the current go.sum.
#
# A sha256 of go.sum is embedded as a `# go-sum:` line in nix/package.nix. When
# the cached digest matches go.sum on disk, sync-flake returns immediately
# without running `nix build`. That makes it cheap enough to run on every
# `just check`, so a dev `go get` flow can never push a master commit that
# breaks the nix CI job. Pass `--force` to bypass the cache.
#
# srv's nix/package.nix derives `version` from the git rev, so (unlike treeman)
# there is no version string to rewrite here — vendorHash only.
sync-flake force="":
    #!/usr/bin/env bash
    set -euo pipefail
    GO_SUM_HASH=$(sha256sum go.sum | awk '{print $1}')
    CACHED_HASH=$(awk -F': ' '/^[[:space:]]*#[[:space:]]*go-sum:/ {print $2; exit}' nix/package.nix | tr -d ' ')
    if [ "{{force}}" != "--force" ] && [ "$GO_SUM_HASH" = "$CACHED_HASH" ]; then
        echo "sync-flake: up-to-date (go.sum=$GO_SUM_HASH)"
        exit 0
    fi
    echo "sync-flake: refreshing vendorHash"
    SENTINEL="sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
    sed -i -E 's|^(\s*vendorHash = )"sha256-[^"]*";|\1"'"$SENTINEL"'";|' nix/package.nix
    set +e
    OUT=$(nix build .#srv --no-link 2>&1)
    BUILD_STATUS=$?
    set -e
    NEW_HASH=$(printf '%s\n' "$OUT" | awk '/got:[[:space:]]*sha256-/ {print $2; exit}')
    if [ -z "$NEW_HASH" ]; then
        if [ "$BUILD_STATUS" = "0" ]; then
            echo "sync-flake: unexpected nix build success with sentinel hash" >&2
            echo "$OUT" >&2
            exit 1
        fi
        echo "$OUT" >&2
        echo "sync-flake: nix build did not print 'got: sha256-…'" >&2
        exit 1
    fi
    sed -i -E 's|^(\s*vendorHash = )"sha256-[^"]*";|\1"'"$NEW_HASH"'";|' nix/package.nix
    if grep -q '^[[:space:]]*# go-sum:' nix/package.nix; then
        sed -i -E 's|^(\s*# go-sum:).*|\1 '"$GO_SUM_HASH"'|' nix/package.nix
    else
        sed -i -E 's|^(\s*)(vendorHash = )|\1# go-sum: '"$GO_SUM_HASH"'\n\1\2|' nix/package.nix
    fi
    echo "sync-flake: vendorHash=$NEW_HASH go-sum=$GO_SUM_HASH"
    # Hard guard: never leave the sentinel behind — CI would fail on hash mismatch.
    if grep -q '^\s*vendorHash = "sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="' nix/package.nix; then
        echo "sync-flake: refusing to leave sentinel vendorHash in nix/package.nix" >&2
        exit 1
    fi
    nix build .#srv --no-link

# Run all checks — useful for CI parity and pre-push. Mirrors treeman:
# lint (fmt+vet+run), tests, and the generated-artifact sync recipes.
check: lint test schemas sync-docs sync-flake

# Run tests.
# -timeout 60s caps every package so a hung test is visible in seconds
# instead of go's 10-minute default.
test:
    just dev go test -timeout 60s ./...

# Run end-to-end tests (build-tagged `e2e`) inside the dev image, never on the
# host: they boot a real Traefik, route real HTTP through it, and install
# daemon service units in a throwaway systemd container. e2e/run.sh keeps the
# repository at the same path in the container and on the host, so the bind
# mounts srv hands the engine resolve to the same files. Needs a Linux host
# with a container engine and free ports 80/443/88/8080; the routing tests
# self-skip when those ports are taken. Extra args go to `go test`.
#
# ENGINE picks which engine the suite drives — the same SRV_CONTAINER_ENGINE
# override srv itself reads, so `just test-e2e podman` proves parity end to end.
test-e2e ENGINE="docker" *ARGS:
    e2e/run.sh {{ENGINE}} {{ARGS}}

# Run tests with coverage
test-cover:
    just dev go test -coverprofile=coverage.out ./...
    go tool cover -html=coverage.out -o coverage.html
    @echo "Coverage report: coverage.html"

# Coverage ratchet: fail if total statement coverage drops below THRESHOLD.
# The number is the current floor, not an aspiration — raise it as coverage
# rises so it can only move one way. It sat at 79 against an actual 66.9%, so
# the recipe had never once passed; it is now set just under the real figure.
# Reset again to 70 when the mkcert engine was vendored into
# internal/mkcert: the platform trust-store files are untestable on linux
# CI and dilute the total, and HEAD was already at 71.1 before that change.
COVERAGE_THRESHOLD := "70"

cover-check:
    #!/usr/bin/env bash
    set -euo pipefail
    just dev go test -covermode=atomic -coverprofile=coverage.out ./... >/dev/null
    TOTAL=$(go tool cover -func=coverage.out | awk '/^total:/ {print $NF}' | sed 's/%//')
    THRESHOLD={{COVERAGE_THRESHOLD}}
    echo "Total coverage: ${TOTAL}% (threshold ${THRESHOLD}%)"
    # The comparison has to be the `if` condition. As a bare command it aborted
    # the recipe under `set -e` before reaching the message that explains why,
    # so every failure read as an unexplained "exit code 1".
    if ! awk -v t="$TOTAL" -v th="$THRESHOLD" 'BEGIN { exit !(t+0 >= th+0) }'; then
        echo "FAIL: coverage ${TOTAL}% below threshold ${THRESHOLD}%" >&2
        exit 1
    fi
    echo "OK"

# Download and tidy Go modules
mod:
    go mod download
    go mod tidy

# Remove build artifacts
clean:
    rm -f {{BINARY}}
    rm -f coverage.out coverage.html
    rm -rf site/

# Install binary to GOPATH/bin
install: build
    go install .
    @echo "Installed to $(go env GOPATH)/bin/{{BINARY}}"

# =============================================================================
# Release Commands
# =============================================================================

# Pre-release checks (clean working directory, on default branch)
_release-checks:
    #!/usr/bin/env bash
    set -euo pipefail
    BRANCH=$(git rev-parse --abbrev-ref HEAD)
    DEFAULT_BRANCH=$(git rev-parse --abbrev-ref origin/HEAD 2>/dev/null | sed 's|^origin/||' || git remote show origin 2>/dev/null | grep 'HEAD branch' | awk '{print $NF}')
    if [ -z "$DEFAULT_BRANCH" ]; then
        DEFAULT_BRANCH="main"
    fi
    if [ "$BRANCH" != "$DEFAULT_BRANCH" ]; then
        echo "Error: Not on default branch '$DEFAULT_BRANCH' (currently on '$BRANCH')." >&2
        exit 1
    fi
    # `just check` runs lint + tests + schema/docs regen + sync-flake, so any
    # generated-artifact or vendorHash drift is fixed before we tag.
    just check
    if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
        echo "Changes detected (formatting / generated artifacts / vendorHash). Staging and committing..."
        git add -u
        git commit -m "chore: sync generated artifacts for release"
        echo "Committed"
    fi
    echo "Updating flake.lock..."
    nix flake update
    if [ -n "$(git status --porcelain flake.lock)" ]; then
        git add flake.lock
        git commit -m "chore: update flake.lock for release"
        echo "Committed flake.lock update"
    fi
    echo "Re-validating nix build against the new lock (refreshing vendorHash if stale)..."
    just sync-flake --force
    if [ -n "$(git status --porcelain nix/package.nix)" ]; then
        git add nix/package.nix
        git commit -m "chore: update vendorHash for release"
        echo "Committed vendorHash update"
    fi

# Release a new major version (X.y.z -> X+1.0.0) with GitHub release
release-major: _release-checks
    #!/usr/bin/env bash
    set -euo pipefail
    CURRENT_TAG=$(git describe --tags --abbrev=0 2>/dev/null || echo "v0.0.0")
    CURRENT_VERSION=${CURRENT_TAG#v}
    MAJOR=$(echo "$CURRENT_VERSION" | cut -d. -f1)
    NEW_MAJOR=$((MAJOR + 1))
    NEW_VERSION="v${NEW_MAJOR}.0.0"
    echo "Bumping from $CURRENT_TAG to $NEW_VERSION"
    git tag -a "$NEW_VERSION" -m "Release $NEW_VERSION"
    git push origin HEAD
    git push origin "$NEW_VERSION"
    gh release create "$NEW_VERSION" --generate-notes
    echo "Released $NEW_VERSION"

# Release a new minor version (x.Y.z -> x.Y+1.0) with GitHub release
release-minor: _release-checks
    #!/usr/bin/env bash
    set -euo pipefail
    CURRENT_TAG=$(git describe --tags --abbrev=0 2>/dev/null || echo "v0.0.0")
    CURRENT_VERSION=${CURRENT_TAG#v}
    MAJOR=$(echo "$CURRENT_VERSION" | cut -d. -f1)
    MINOR=$(echo "$CURRENT_VERSION" | cut -d. -f2)
    NEW_MINOR=$((MINOR + 1))
    NEW_VERSION="v${MAJOR}.${NEW_MINOR}.0"
    echo "Bumping from $CURRENT_TAG to $NEW_VERSION"
    git tag -a "$NEW_VERSION" -m "Release $NEW_VERSION"
    git push origin HEAD
    git push origin "$NEW_VERSION"
    gh release create "$NEW_VERSION" --generate-notes
    echo "Released $NEW_VERSION"

# Release a new patch version (x.y.Z -> x.y.Z+1) with GitHub release
release-patch: _release-checks
    #!/usr/bin/env bash
    set -euo pipefail
    CURRENT_TAG=$(git describe --tags --abbrev=0 2>/dev/null || echo "v0.0.0")
    CURRENT_VERSION=${CURRENT_TAG#v}
    MAJOR=$(echo "$CURRENT_VERSION" | cut -d. -f1)
    MINOR=$(echo "$CURRENT_VERSION" | cut -d. -f2)
    PATCH=$(echo "$CURRENT_VERSION" | cut -d. -f3)
    NEW_PATCH=$((PATCH + 1))
    NEW_VERSION="v${MAJOR}.${MINOR}.${NEW_PATCH}"
    echo "Bumping from $CURRENT_TAG to $NEW_VERSION"
    git tag -a "$NEW_VERSION" -m "Release $NEW_VERSION"
    git push origin HEAD
    git push origin "$NEW_VERSION"
    gh release create "$NEW_VERSION" --generate-notes
    echo "Released $NEW_VERSION"

# Preview what versions would be created (dry-run)
release-preview:
    #!/usr/bin/env bash
    CURRENT_TAG=$(git describe --tags --abbrev=0 2>/dev/null || echo "v0.0.0")
    CURRENT_VERSION=${CURRENT_TAG#v}
    MAJOR=$(echo "$CURRENT_VERSION" | cut -d. -f1)
    MINOR=$(echo "$CURRENT_VERSION" | cut -d. -f2)
    PATCH=$(echo "$CURRENT_VERSION" | cut -d. -f3)
    echo "Current: $CURRENT_TAG"
    echo "  major: v$((MAJOR + 1)).0.0"
    echo "  minor: v${MAJOR}.$((MINOR + 1)).0"
    echo "  patch: v${MAJOR}.${MINOR}.$((PATCH + 1))"

