# Contributing

Fix a bug or make a small change with a pull request. For a larger change or a new feature, open an issue first so we agree on the approach.

## Making a change

1. Create a branch.
2. Make the change. A change in behavior needs tests.
3. Run `just ci`. It runs every check that CI runs, except `just mutate`.
4. Open a pull request against `main`.

The [development page](docs/content/development.md) explains the dev shell, the checks, the tests and how to write the documentation. Change the documentation in the same pull request as the change it describes.

## Commits and pull request titles

Commit messages and pull request titles use this format:

```
type(scope): description
```

Write it in lowercase, without a full stop at the end. The scope is the package, like `fix(migrate): keep the index name on rename`. Sign off every commit with `git commit -s`. A CI check rejects pull request titles that don't match.

The types are `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `style`, `build`, `ci`, `chore` and `revert`. Add `!` after the scope for a breaking change.

Pull requests are rebase-merged, so every commit lands on `main` as it is. Squash fixup commits before the merge. Update your branch by rebasing onto `main`.

## License

golinq is licensed under the [Apache License 2.0](LICENSE). Don't add license or copyright headers to files. `REUSE.toml` sets the license of every file, and `just reuse` checks it.

Dependencies linked into the `golinq` binary need a license that lets the binary stay Apache-2.0. The AGPL, GPL and LGPL would change the license of the binary, so they are not allowed. These are:

- Apache-2.0
- BSD-2-Clause
- BSD-3-Clause
- ISC
- MIT
- MPL-2.0

`just licenses` fails on any other license, or on a missing one. It also fails on a license file that syft can't identify. Read such a file, and if it is fine, add it to `.licenses-reviewed`. To allow another license, open an issue first.
