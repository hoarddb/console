# hoarddb-console: a terminal console for hoardDB

Browse, search and edit a [hoardDB](https://github.com/hoarddb) node from your terminal. The console walks
databases, buckets, documents and the stores inside each document, and it starts read-only.

![The documents screen: a list of document ids on the left, the selected document's JSON on the right](docs/images/documents.png)

- Pre-release: it uses [hoarddb-go](https://github.com/hoarddb/hoarddb-go) v0.5.0, whose API may still change.
- Go 1.27.5 or later.
- Apache-2.0 licence.

## Quickstart

You need a running `hoarddb-server` and the `SHA256:...` fingerprint it logs at start.

```bash
go install github.com/hoarddb/console@latest
console
```

Go installs the command as `console`, in `$(go env GOPATH)/bin` unless you set `GOBIN`. That directory must be
on your `PATH`. To build from source under a longer name instead:

```bash
git clone https://github.com/hoarddb/console.git
cd console
go build -o hoarddb-console .
./hoarddb-console
```

Fill in the address, user, password and fingerprint, move to **Submit** and press `Enter`.

![The login dialog](docs/images/login.png)

These variables fill in the form for you. The password is always typed.

| Variable | Field |
|---|---|
| `HOARDDB_ADDR` | Address, `127.0.0.1:7433` by default |
| `HOARDDB_ROOT_USER` | User |
| `HOARDDB_FINGERPRINT` | Fingerprint |
| `HOARDDB_DATABASE` | Database to open after connecting |

If the hoardDB CLI already trusts the server, tick **Known** instead of pasting a fingerprint.

## What it does

### Search a whole bucket

`Ctrl+S` scans every document, not only the loaded page, and shows matches as they arrive.

![Searching a bucket for "lisbon"](docs/images/search.png)

### Edit documents in a form

Forms come from the bucket's declared fields, and only the fields you change are sent. `J` opens the whole
document as JSON instead.

![Editing a document in write mode](docs/images/edit.png)

### Work with stores

Queues, stacks, maps, ordered maps and heaps each get their own actions, including leases on queues and
stacks. Blob stores show their count only.

![The elements of a hash store](docs/images/stores.png)

### Administer the node

Create databases and buckets, alter bucket fields, manage users and roles, and check node and cluster status.

## Read-only until you say otherwise

Every connection starts in read-only mode. Press `w` and type `enable` to allow writes; the header then shows
`WRITE` in red. Write mode turns itself off after 2 minutes without a key press.

This guards against stray keystrokes. It is not access control: hoardDB's users, roles and grants decide what
an account may write.

## Keys

| Key | Action |
|---|---|
| `↑` `↓` | Move |
| `Enter` | Open the selected item |
| `Esc` | Go back |
| `Ctrl+S` | Search |
| `f` | Filter documents by field value |
| `n` / `e` / `d` | New, edit, delete a document |
| `s` | Open a document's stores |
| `u` / `i` | Users, node status (from the databases screen) |
| `w` | Turn write mode on or off |
| `?` | Help for the current screen |

[GUIDE.md](GUIDE.md) covers every screen and key.

## Themes

Pass `--theme <path>`, set `HOARDDB_CONSOLE_THEME`, or save a file as `~/.hoarddb/console-theme.yml`.
`--theme plain` turns colour off. [THEMING.md](THEMING.md) lists the colours you can change.

## Tests

```bash
go test ./...
```

One end-to-end test needs a live node and is skipped by default. It only reads, and expects a database `app`
with a bucket `User` that holds a document `ada`:

```bash
HOARDDB_CONSOLE_E2E=1 HOARDDB_E2E_ADDR=127.0.0.1:7433 HOARDDB_E2E_USER=admin \
HOARDDB_E2E_PASSWORD=... HOARDDB_E2E_FINGERPRINT=SHA256:... go test -run TestE2E -v ./...
```

## Licence

[Apache-2.0](LICENSE)
