# Contributing

Fix a bug or make a small change with a pull request. For a larger change or a new feature, open an issue first so we agree on the approach.

## Set up

First, install [Nix](https://nixos.org/download) with flakes turned on. Then run `nix develop`, or `direnv allow` if you use direnv. The shell has Go, `just`, golangci-lint and the other tools, and it installs a pre-commit hook.

The hook runs `just test`, `just lint`, `just arch` and gitleaks. If it rejects a commit, fix the cause and don't bypass it with `--no-verify`.

Run `just` to list the recipes.

## Make a change

1. Create a branch.
2. Make the change. A change in behavior needs tests.
3. Run `just ci`. It runs every check that CI runs, except `just mutate`.
4. Open a pull request against `main`.

The tests of the `example` package need the precompiled queries. `just test` runs them with the `golinq` command. Plain `go test ./...` fails in `example` and `example/shop`.

`arch-go.yml` says which packages may import which. If you add a package, add its rule in the same commit.

## Commits and pull request titles

Commit messages and pull request titles use this format:

```
type(scope): description
```

Write it in lowercase, without a full stop at the end. The scope is the package, like `fix(migrate): keep the index name on rename`. Sign off every commit with `git commit -s`. A CI check rejects pull request titles that don't match.

The types are `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `style`, `build`, `ci`, `chore` and `revert`. Add `!` after the scope for a breaking change.

Pull requests are rebase-merged, so every commit lands on `main` as it is. Squash fixup commits before the merge. Update your branch by rebasing onto `main`.

## License

golinq is licensed under the [GNU Affero General Public License v3.0 or later](LICENSE). Don't add license or copyright headers to files. `REUSE.toml` sets the license of every file, and `just reuse` checks it.

Dependencies linked into the `golinq` binary need an AGPL-compatible license:

- AGPL-3.0
- Apache-2.0
- BSD-2-Clause
- BSD-3-Clause
- ISC
- MIT
- MPL-2.0

`just licenses` fails on any other license, or on a missing one. It also fails on a license file that syft can't identify. Read such a file, and if it is fine, add it to `.licenses-reviewed`. To allow another license, open an issue first.
