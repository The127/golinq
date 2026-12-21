# golinq

Write database queries in Go as typed functions, like LINQ in C#:

```go
minAge := 18
users, err := db.Source[User]().
	Where(func(u User) bool { return u.Age >= minAge && u.Email != nil }).
	OrderByDescending(func(u User) any { return u.Age }).
	Take(5).
	ToList(ctx)
```

The compiler and your editor check the function. If you rename `Age`, the query stops compiling. golinq translates it to SQL at build time, for PostgreSQL, MySQL and SQLite. It also maps your structs to tables and writes migrations.

Read the [documentation](https://the127.github.io/golinq/).

## Try it

You need Go 1.27 or newer. Install the `golinq` command and use it in place of `go` for `build`, `test`, `run` and `vet`:

```sh
go install github.com/The127/golinq/cmd/golinq@latest
golinq test ./...
```

The [getting started](https://the127.github.io/golinq/getting-started/) page walks through a first query.

## Releases

Every release has the `golinq` command as an archive for Linux, macOS and Windows. Each archive has an SBOM, and the releases are signed. To check a download, first get `checksums.txt` and `checksums.txt.sigstore.json` from the same release. Then run:

```sh
cosign verify-blob checksums.txt \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/The127/golinq/\.github/workflows/release\.yaml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing checksums.txt
```

The first command checks that the GitHub workflow of this repository signed the checksums. The second checks your download against them. You can also check the build provenance of an archive with `gh attestation verify <archive> --repo The127/golinq`.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and the [development page](https://the127.github.io/golinq/development/).

## License

Apache-2.0. See [LICENSE](LICENSE).
