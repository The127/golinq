mod docs

# List the recipes.
default:
    @{{just_executable()}} --list --list-submodules

# Run the tests with the race detector, and write their coverage to coverage/unit.out. The tests of the example need the precompiled queries, so golinq runs them.
test:
    mkdir -p coverage
    go run ./cmd/golinq test -race -count=1 -coverpkg=github.com/The127/golinq/... -coverprofile=coverage/unit.out ./...

# Mutation-test the Go code committed since the branch split off from base, in a clean worktree, as .gremlins.yaml says. Gremlins runs go test itself, so it gets the precompiled sources through GOFLAGS.
mutate $base="origin/main":
    #!/usr/bin/env sh
    set -eu
    if git diff --quiet --merge-base "$base" HEAD -- '*.go'; then
        echo "The branch commits no Go code since it split off from $base."
        exit 0
    fi
    # The real paths, because the overlay names files by path and macOS temp directories are symlinks.
    worktree=$(cd "$(mktemp -d)" && pwd -P)
    tools=$(cd "$(mktemp -d)" && pwd -P)
    trap 'git worktree remove --force "$worktree"; rm -rf "$tools"' EXIT
    git worktree add --quiet --detach "$worktree" HEAD
    cd "$worktree"
    go build -o "$tools/golinq" ./cmd/golinq
    go build -o "$tools/gremlins" github.com/go-gremlins/gremlins/cmd/gremlins
    GOFLAGS=$("$tools/golinq" overlay "$tools/overlay") "$tools/gremlins" unleash --diff "$base"

# Build and vet the Go code.
vet:
    go build ./...
    go vet ./...

# Check the GitHub workflows for mistakes.
workflows:
    actionlint

# Lint the Go code, as .golangci.yml says, and the GitHub workflows.
lint: workflows
    golangci-lint run ./...

# Format the Go code in place.
fmt:
    golangci-lint fmt ./...

# Check the dependencies of the Go code and the Go tools for known vulnerabilities.
vuln:
    govulncheck ./...
    govulncheck github.com/arch-go/arch-go/v2/...
    govulncheck github.com/go-gremlins/gremlins/...

# Check every commit for secrets, like private keys.
secrets:
    gitleaks git --redact --no-banner --log-opts=HEAD

# Check which packages may import which, as arch-go.yml says.
arch:
    go tool arch-go

# Check that every file has a license and a copyright notice, as REUSE.toml says.
reuse:
    reuse lint

# Check that every Go module in the golinq binary uses a license .grant.yaml allows, and that every license file syft can't identify is in .licenses-reviewed.
licenses:
    #!/usr/bin/env sh
    set -eu
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    mkdir "$work/bin"
    go build -o "$work/bin/" ./cmd/...
    syft scan "dir:$work/bin" --config .syft.yaml -q -o "syft-json=$work/sbom.json"
    if ! jq -e 'any(.artifacts[]; .type == "go-module")' "$work/sbom.json" > /dev/null; then
        echo "syft found no Go modules in the binary" >&2
        exit 1
    fi
    unreviewed=$(jq -r '.artifacts[] | .name as $module | .licenses[]? | select(.value | startswith("sha256:")) | "\($module) \(.value) \(.urls[0] // "")"' "$work/sbom.json" \
        | awk 'FILENAME == ARGV[1] { if (NF) reviewed[$1 " " $2] = 1; next } !reviewed[$1 " " $2]' .licenses-reviewed - | sort -u)
    if [ -n "$unreviewed" ]; then
        echo "syft can't identify these license files. Read them and add them to .licenses-reviewed:" >&2
        echo "$unreviewed" >&2
        exit 1
    fi
    grant check --config .grant.yaml "$work/sbom.json"

# Check the release config, and build the archives of a release into dist/ without publishing or signing them. The version is the last tag, or 0.0.0.
release-check:
    goreleaser check
    goreleaser release --snapshot --clean --skip=sign
    rm -rf dist

# Run every check CI runs, except mutate.
ci: secrets vet lint arch vuln test reuse licenses release-check docs::build
