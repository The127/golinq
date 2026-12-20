# CLI reference

The `golinq` command has two jobs. It runs the `go` command on precompiled sources, and it manages [migrations](migrations.md).

## build, test, run and vet

```sh
golinq build|test|run|vet [go flags] [packages]
```

Each command precompiles the lambdas of the current module and then runs the `go` command with the same name. Every flag and package goes to `go` as you write it:

```sh
golinq test -race -count=1 ./...
```

`golinq` precompiles `./...` of the current directory, whatever package you pass to `go`. [How it works](how-it-works.md) explains what the precompiler does.

## overlay

```sh
golinq overlay <directory>
```

Writes the precompiled sources to the directory and prints the flags that make the `go` command use them. It is for a tool that runs `go` itself and can't run through `golinq`, like a mutation tester or a debugger. Put the flags in `GOFLAGS`:

```sh
GOFLAGS="$(golinq overlay /tmp/golinq-overlay)" the-tool
```

The flags also make the `go` command read the precompiled files when it measures coverage. The sources are a snapshot, so run the command again after you change a file that has lambdas.

## migrations add

```sh
golinq migrations add <name>
```

Writes a migration for the changes of the model since the last migration. If the model hasn't changed, it writes nothing. It finds `ConfigureModel` by itself.

| Flag | Meaning |
|---|---|
| `--dir` | The directory of the migrations, relative to the root of the module. The default is `migrations` |
| `--model` | The package with `ConfigureModel`, if there is more than one |

## migrations remove

```sh
golinq migrations remove
```

Deletes the last migration. If a database has it, revert it first with `database update`. It takes `--dir`.

## migrations list

```sh
golinq migrations list
```

Lists the migrations. With a connection, it also shows which ones the database has applied.

## database update

```sh
golinq database update [migration|0]
```

Without an argument, it applies every migration that is missing. With the ID or the name of a migration, it goes to that one and reverts the later ones if the database is ahead. The argument `0` reverts every migration.

## Flags for the database

`migrations list` and `database update` connect to a database. They take these flags, and the first two can come from the environment:

| Flag | Environment | Meaning |
|---|---|---|
| `--provider` | `GOLINQ_PROVIDER` | The database: `postgres` or `mysql` |
| `--connection` | `GOLINQ_CONNECTION` | The connection string |
| `--driver-import` | | The package of the `database/sql` driver, if it isn't `pgx` for PostgreSQL or `go-sql-driver/mysql` for MySQL |
| `--driver` | | The name the driver registers, if it isn't `pgx` for PostgreSQL or `mysql` for MySQL |

The command imports the driver in a small program that it runs inside your module, so your module needs the driver you use.
