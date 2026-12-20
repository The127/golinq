# Development

This page is for people who work on golinq. It explains how to set up, which checks run and how to test a change.

## Set up

First, install [Nix](https://nixos.org/download) with flakes turned on. Then run `nix develop`, or `direnv allow` if you use direnv. The shell has Go, `just` and the tools of the checks, and it installs a pre-commit hook.

The hook runs `just test`, `just lint`, `just arch`, `reuse lint` and gitleaks. If it rejects a commit, fix the cause and don't bypass it with `--no-verify`.

Run `just` to list the recipes.

## The checks

Run `just ci` before you open a pull request. It runs every check that CI runs, except `just mutate`.

| Recipe | What it checks |
|---|---|
| `just vet` | The code builds and passes `go vet` |
| `just lint` | golangci-lint, as `.golangci.yml` says, and the GitHub workflows |
| `just arch` | Which packages may import which, as `arch-go.yml` says |
| `just test` | The tests with the race detector, and their coverage |
| `just vuln` | Known vulnerabilities in the dependencies and the Go tools |
| `just secrets` | Secrets in the history, with gitleaks |
| `just reuse` | A license and a copyright notice on every file |
| `just licenses` | The licenses of the dependencies in the `golinq` binary |
| `just mutate` | Changes of your branch that no test catches |

`just fmt` formats the Go code.

## Tests

The tests of `example` use queries, so they need the precompiled sources. `just test` runs them through `golinq`. Plain `go test ./...` fails in `example` and `example/shop`.

The SQL tests need no database. Tests against a database are skipped unless you name one:

```sh
docker run -d -e POSTGRES_PASSWORD=pg -e POSTGRES_DB=golinq -p 54329:5432 postgres:18.1
docker run -d -e MYSQL_ROOT_PASSWORD=pw -e MYSQL_DATABASE=golinq -p 33069:3306 mysql:8.4
export GOLINQ_PG='postgres://postgres:pg@localhost:54329/golinq?sslmode=disable'
export GOLINQ_MYSQL='root:pw@tcp(localhost:33069)/golinq?parseTime=true'
just test
```

A change in behavior needs a test. Keep a test small and about one thing, so you can tell from a failure whether the test or the code is wrong.

## Imports

`arch-go.yml` says which packages may import which:

- `migrate` imports no other package of golinq
- `linq` imports only `migrate`
- the dialects import only `linq` and `migrate`
- `internal/precompile` imports no other package of golinq

If you add a package, add its rule in the same commit. A package without a rule fails `just arch`.

## Documentation

These pages are in `docs/content/`. To read them while you write, run:

```sh
just docs::serve
```

Open the address it prints. The page reloads when you change a file. `just docs::build` builds the site, and it fails on a broken link. CI builds it on every pull request, and a push to `main` publishes it.

Write for someone who comes in cold. Start a page with the problem, then show code, then explain it in a line or two.

## Commits and pull requests

[CONTRIBUTING.md](https://github.com/The127/golinq/blob/main/CONTRIBUTING.md) explains the commit format and how a pull request gets merged.
