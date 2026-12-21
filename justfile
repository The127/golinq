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

# Build the golinq command for every platform of a release into dist/, with the checksums. The version is a tag like v0.1.0.
release-build version:
    #!/usr/bin/env sh
    set -eu
    version="{{version}}"
    rm -rf dist
    mkdir dist
    for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do
        os=${target%/*}
        arch=${target#*/}
        name="golinq_${version#v}_${os}_${arch}"
        binary=golinq
        [ "$os" = windows ] && binary=golinq.exe
        stage=$(mktemp -d)
        mkdir "$stage/$name"
        CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$stage/$name/$binary" ./cmd/golinq
        cp LICENSE README.md "$stage/$name/"
        if [ "$os" = windows ]; then
            (cd "$stage" && zip -q -r "$OLDPWD/dist/$name.zip" "$name")
        else
            tar -C "$stage" -czf "dist/$name.tar.gz" "$name"
        fi
        rm -rf "$stage"
    done
    cd dist
    if command -v sha256sum > /dev/null; then sha256sum * > checksums.txt; else shasum -a 256 * > checksums.txt; fi

# Write the notes of a release from the commits between two tags, grouped by commit type. Without a first tag, it takes every commit. Run it as "just release-notes v0.1.0 v0.2.0".
release-notes tag previous="":
    #!/usr/bin/env sh
    set -eu
    range="{{tag}}"
    [ -n "{{previous}}" ] && range="{{previous}}..{{tag}}"
    subjects=$(mktemp)
    trap 'rm -f "$subjects"' EXIT
    git log --no-merges --format=%s "$range" > "$subjects"
    section() {
        title=$1
        pattern=$2
        lines=$(grep -E "$pattern" "$subjects" | sed -E 's/^[a-z]+(\(([^)]*)\))?!?: /\2: /; s/^: //; s/^/- /' || true)
        if [ -n "$lines" ]; then
            printf '## %s\n\n%s\n\n' "$title" "$lines"
        fi
    }
    section "Breaking changes" '^[a-z]+(\([^)]*\))?!: '
    section "Features" '^feat(\([^)]*\))?: '
    section "Fixes" '^fix(\([^)]*\))?: '
    section "Performance" '^perf(\([^)]*\))?: '
    section "Documentation" '^docs(\([^)]*\))?: '
    if [ -n "{{previous}}" ]; then
        printf 'Full changelog: https://github.com/The127/golinq/compare/%s...%s\n' "{{previous}}" "{{tag}}"
    fi

# Check that the release build works for every platform, without keeping what it builds.
release-check:
    just release-build v0.0.0-check
    rm -rf dist

# Run every check CI runs, except mutate.
ci: secrets vet lint arch vuln test reuse licenses release-check docs::build
