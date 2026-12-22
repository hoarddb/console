# Theming the console

The console reads a theme from `--theme <path>` or `HOARDDB_CONSOLE_THEME`, falling back to
`~/.hoarddb/console-theme.yml` when it exists. `--theme plain` disables colour. A broken file prints a
warning and falls back to the built-in theme.

```yaml
version: 1
name: ember
palette:
  accent: "#ff8800"
  pane_background: "#112233"
```

A file names only what it changes; everything else stays built-in. Values are `#rrggbb`, `#rgb` or an
xterm-256 number.

## Palette

The defaults mirror the hoardDB CLI's theme (`hoardDB/cli/theme.go`), plus the console's pane colour.

| Key | Default | Used for |
|---|---|---|
| `brand` | `#f1efe8` | Brackets and `oard` in the wordmark, the `READ-ONLY` label, warnings. |
| `accent` | `#a99cf5` | Interface text, titles, focus, selection, status messages, single-letter key hints. |
| `database` | `#6f63d6` | Database names in the top bar and the scope of the search pop-ups. |
| `error` | `#f07178` | Errors and the `WRITE` label. |
| `white` | `#ffffff` | Help text, detail values, store fields and unfocused buttons. |
| `pane_background` | `#262626` | Top bar, bottom bar and the right-hand detail pane. |
| `dim` | `245` | Placeholders, paths and secondary notes. |

Colours apply to the whole console; they cannot be set per screen. `applyTheme` in `styles.go` turns the
palette into the styles the screens use.
