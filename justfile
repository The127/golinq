# List the recipes.
default:
    @{{just_executable()}} --list

# Run the tests with the race detector, and write their coverage to coverage/unit.out. The tests of the example need the precompiled queries, so golinq runs them.
test:
    mkdir -p coverage
    go run ./cmd/golinq test -race -count=1 -coverpkg=golinq/... -coverprofile=coverage/unit.out ./...

# Mutation-test the Go code committed since the branch split off from base, in a clean worktree, as .gremlins.yaml says.
mutate $base="origin/main":
    #!/usr/bin/env sh
    set -eu
    if git diff --quiet --merge-base "$base" HEAD -- '*.go'; then
        echo "The branch commits no Go code since it split off from $base."
        exit 0
    fi
    worktree=$(mktemp -d)
    trap 'git worktree remove --force "$worktree"' EXIT
    git worktree add --quiet --detach "$worktree" HEAD
    cd "$worktree"
    go tool gremlins unleash --diff "$base"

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

# Run every check CI runs, except mutate.
ci: secrets vet lint arch vuln test
