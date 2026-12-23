# Console guide

Every screen and key of the hoardDB console. For a short tour, see the [README](README.md).

- [Connecting](#connecting)
- [Read-only and write mode](#read-only-and-write-mode)
- [Databases](#databases), [Buckets](#buckets), [Documents](#documents), [Stores](#stores), [Users](#users), [Node / cluster](#node--cluster)
- [Layout and colours](#layout-and-colours)
- [Notes](#notes)

## Connecting

Fill in:

- **Address** - the node's TCP listener, `127.0.0.1:7433` by default.
- **User** / **Password** - for example `admin` and the root password.
- **Fingerprint** - the `SHA256:...` value the server logs at start.
- **Database** - optional: the database to open straight after connecting. Left empty, the console lists
  the databases of the node and `Enter` opens the selected one.
- **Insecure** - `Space` toggles skipping certificate checks for a local server you started yourself.
- **Known** - `Space` toggles using `~/.hoarddb/known_servers` (the CLI's trusted-servers file), so you do
  not need to paste a fingerprint for servers the CLI already trusts.

The login window is a standalone centred dialog (no top or bottom menu bars). At the bottom of the dialog
are a **Submit** and a **Cancel** button. `Tab`/`↑`/`↓` move between fields and buttons; `Enter` on a field
moves to the next field down and does not try to log in. Only `Enter` on **Submit** starts the login (it also
validates the form). `Enter` on **Cancel**, `Esc`, or `Ctrl+C` quits.

`HOARDDB_ADDR`, `HOARDDB_ROOT_USER`, `HOARDDB_FINGERPRINT` and `HOARDDB_DATABASE` prefill the matching
fields.

The driver connects to a node (`ring.Dial`); a database is chosen over that connection. Naming one on the
connect screen does both in one step.

## Read-only and write mode

The console starts in **read-only mode** on every connection; the top menu shows `READ-ONLY` (white).
Browsing, searching (`Ctrl+S`), refreshing and store reads (`g` get) work as usual. Mutating keys are
blocked with a status hint:

- Databases: `n` new database
- Buckets: `n` new bucket, `a` alter fields, `d` drop
- Documents: `n` insert, `Enter`/`e` edit, `N`/`J` raw insert/edit, `d` delete
- Stores: `p` push/put/push heap, `o` pop/take, `i` inc, `c` claim, `a` ack, `x` release, `e` extend,
  `m` bulk write
- Users: `n` create, `a` change password, `e` enable/disable, `g` grant, `R` revoke, `d` drop

Press `w` on a list screen to toggle the mode. Turning **write mode** on asks you to type `enable` to
confirm, and the top menu then shows `WRITE` in red; turning it off is immediate.
Write mode also turns itself off after 2 minutes without a key press; an open form is kept, and saving it
asks you to enable write mode again. The confirmation prompts for dropping a bucket or deleting a document
still apply in write mode, and popping more than one element asks for confirmation.

This mode is a UI guard rail against accidental keystrokes, not a security boundary: hoardDB's users,
roles and grants decide what an account may actually write, and server refusals are shown as usual.

## Databases
Split view: databases on the data select screen (left), the selected database's details on the data display
screen (right) — id, replication factor, storage, durability, copy progress, memory use and its buckets.
- `Enter` opens the database's buckets.
- `n` creates a database (write mode): name, replication factor, storage (`disk`/`memory`) and durability
  (`durable`/`buffered`).
- `u` opens the Users screen; `i` opens Node / cluster status.
- `Esc` or `q` opens the **Log out** confirmation pop-up (Cancel is focused by default; Esc closes it and
  stays logged in); confirming closes the connection and exits the console.

## Buckets
Split view: buckets on the data select screen, the selected bucket's declaration (id, state, declaration
version, fields with types, expiry, aggregates) on the data display screen.
- **`Ctrl+S` opens the bucket search pop-up**: type a bucket id or name to filter the database's buckets
  (all pages are already loaded), `↑`/`↓` moves through the matches and `Enter` opens the selected one;
  `Ctrl+U` clears the query and `Esc` closes the pop-up.
- `Enter` opens the selected bucket's documents.
- `n` creates a bucket (write mode): name, then its fields as comma-separated `Name type` entries, for
  example `Name string, Age int, Purchases fifoStore`.
- `a` alters the selected bucket (write mode): `+Email string` adds a field, `-OldField` drops one.
- `d` drops a bucket after typing its name to confirm.

## Documents
Lists documents (`Bucket.List`, 50 per page; `l` loads more): the data select screen (left) lists only
each document's primary key (`_id_`), and the data display screen (right grey pane) shows the selected
document's pretty-printed Extended JSON and declared store fields.
- **`Ctrl+S` opens the whole-bucket search pop-up.** It scans every document of the bucket in pages of 1,000
  (showing `scanned N of total · M matches` as it goes) and filters live by document id or scalar field
  value. `↑/↓` moves through the matches, `Enter` opens the selected document in the editor, `Ctrl+U` clears
  the query and `Esc` closes the pop-up (and stops scanning). This finds any record in a bucket of thousands
  without loading pages by hand. The scan reads every document, so on a very large bucket it takes a moment;
  matches appear as pages arrive.
- `n` inserts a document in a form generated from the declared scalar fields.
- `Enter`/`e` edits the selected document in the same form; only changed fields are sent (`Update` Set/Unset).
- `N`/`J` inserts/edits the whole document as raw Extended JSON (multi-line editor). An edit can change only
  declared scalar fields; a change to anything else is refused with a message.
- `s` opens the selected document's stores.
- `d` deletes the document after typing its id to confirm.
- `f` applies a server-side equality filter such as `Name=Ada, Age=36` (empty clears it); the header shows
  the document count and the active filter.
- `t` toggles pretty / compact JSON on the data display screen; `y` copies the selected document's JSON to
  the clipboard.
- `Home`/`End` and `PgUp`/`PgDn` jump through the list.

Field values are Extended JSON as stored by hoardDB: `"Ada"`, `36`, `true`,
`{"$date":"2026-12-01T18:30:00Z"}`, `{"$numberDecimal":"19.99"}`, `["a","b"]`, `{"City":"Tirana"}`.
Leave a field empty to leave it unset; write `null` to store null. A `string` field takes
plain text literally, so `42` or `true` typed there is stored as text.

## Stores
The document's store fields are listed vertically on the data select screen (left). `↑`/`↓` selects one and
loads its count and first page of elements (`StoreList` + `StoreCount`, 500 per page; `l` loads more). The
data display screen (right grey pane) shows the selected store's name and type, its count and any active
lease in white at the top, and its elements below.

The element list on the data display screen is selectable and scrolls:

- `Tab` or `→` moves focus from the store list into the element list; `Tab` or `←` returns to the stores.
- `↑`/`↓`, `Home`/`End` and `PgUp`/`PgDn` move the highlighted element and scroll the window (`↑ more` /
  `↓ more` show when elements are off screen); a selected element stays visible while moving.
- `Enter` opens the highlighted element's pretty-printed JSON in the grey pane; `Enter`, `Esc` or Backspace
  returns to the list. `t` toggles pretty/compact JSON and `y` copies the element JSON to the clipboard.
- `Ctrl+S` opens the **Search store** pop-up: it scans every element of the store in pages of 1,000 (showing
  `scanned N of total elements · M matches`), filters live by key, entry id, priority or element field
  values, and `Enter` jumps to the matching element and focuses it in the element list. `Ctrl+U` clears the
  query and `Esc` closes the pop-up.
- `Esc` from the element list returns to the store list; another `Esc` goes back to the documents screen.

The available actions depend on the engine:

| Engine | Keys |
|---|---|
| `fifoStore`, `lifoStore` | `p` push element, `o` pop 1..100 elements |
| `hashStore`, `btreeStore` | `p` put key + element, `g` get by key, `o` take by key, `i` inc numbers under key |
| `heapStore` | `p` push entry (entry id, priority, element), `g` get by entry id, `o` pop entries |
| `blobStore` | count only: the Go driver exposes no blob verbs |

Elements, keys and increments are entered as Extended JSON documents/objects, such as `{"Item":"coffee"}`.

Additional store keys:

- `c` claims elements from a `fifoStore`/`lifoStore` into a lease (1 to 100 messages); the lease id is shown
  at the top of the data display screen and in the status line.
- `v` reads the active lease's elements; `a` acks it (removing the messages), `x` releases it (returning the
  messages to the store), and `e` extends it (1000 to 3600000 ms). The console remembers one lease per store
  while you browse other stores and documents; ack or release it before claiming again.
- `m` bulk-writes (write mode): a JSON array for `PushMany` on queues or `PushHeapMany` on heaps
  (`[{"entryID":"t1","priority":5,"element":{"Task":"ship"}}]`), or a JSON object `{"key":{"Count":1}}` for
  `PutMany` on hash/B-tree stores.
- `A` opens the store description / aggregates (`DescribeStore`) in a pop-up.
- Popping more than one element asks you to type `yes` first.

## Users
Reached with `u` from the databases screen. Split view: accounts on the data select screen, the selected
account's status, roles, revision and timestamps on the data display screen. In write mode: `n` creates a
user (name, password, roles), `a` changes a password, `e` enables/disables, `g` grants and `R` revokes a
`role@database`, and `d` drops the account after typing its name. The role dialogs include a guide to the
built-in roles (`reader`, `writer`, `db-manager`, `user-manager`, `cluster-manager`, `backup-operator`,
`restore-operator`, `root`), what each grants, and how `@database` scoping works (`*` means every database).

## Node / cluster
Reached with `i` from the databases screen. Read-only view of `DescribeNode` and the topology: node id,
version, uptime, serving state, member state, members/voters, leader, epoch, default RF, cluster version,
catch-up progress, host CPU/memory/load, and cluster members. `r` refreshes.

## Layout and colours

The colours and wordmark match the hoardDB CLI's default theme (`hoardDB/cli/theme.go`): the
`[h]oardDB [db]` mark with `oard` and the brackets in brand `#f1efe8`, `h` and `DB` in accent `#a99cf5`
(the interface text colour), database names in `#6f63d6`, and errors in `#f07178`.

The console reads a theme from `--theme <path>` or `HOARDDB_CONSOLE_THEME`, falling back to
`~/.hoarddb/console-theme.yml` when it exists. `--theme plain` disables colour. A theme file names only the
palette colours it changes:

```yaml
version: 1
name: ember
palette:
  accent: "#ff8800"
  pane_background: "#112233"
```

Palette keys are `brand`, `accent`, `database`, `error`, `white`, `pane_background` and `dim`
(`#rrggbb`, `#rgb` or an xterm-256 number).

The top menu (header) and the white bottom menu (key hints) share the same dark grey background as the
data display screen, and there is no divider line under the header. A blank buffer line sits below the top
menu and another above the bottom menu; the status or error line, when present, sits just above that lower
buffer. Split screens name their two panes the **data select screen** (left: the list you move through) and
the **data display screen** (right: the dark grey pane showing the selected item's details); each takes
exactly half the terminal width.

[THEMING.md](THEMING.md) lists the palette colours and where each one is used.

## Notes

- Every call runs in a Bubble Tea command with a 30 second deadline; the UI never blocks on I/O.
- Writes, deletes and drops reload the affected screen after the server confirms. A form stays open until
  then, so nothing typed is lost when the server refuses the write.
- `hoarddb-go` v0.5.0 is pre-release, so the API may change; the version is pinned in `go.mod`.
- The driver's own log output is discarded, because it would draw over the screen.
- `ring` has no drop-database call, so the console does not offer deleting a database.
