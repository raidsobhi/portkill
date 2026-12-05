---
title: Configuration
permalink: /config/
description: Reserve ports per repo in .portkill.toml, and set a protect list, theme and defaults in ~/.config/portkill/config.toml.
---
portkill reads two optional files. Both use a small subset of TOML: `[sections]`, strings, integers, booleans, lists of strings and `#` comments.

## Per repo: `.portkill.toml`

Place it at the repo root. portkill finds it by walking up from the current directory.

```
[ports]
web = 3000
api = 4000
db  = 5432

[cmd]
web = "cd apps/web && npm run dev"
api = "cd apps/api && npm run start:dev"
```

- `[ports]` reserves a port per name. `portkill check` reports each as free, running here, or held by something outside the repo. The TUI flags those squatters in the detail panel.
- `[cmd]` is used by `portkill up`. Each command runs through `sh -c` in the repo root with `PORT` set to the reserved port. A name needs both a `[ports]` and a `[cmd]` entry.
- `portkill run --name web -- npm run dev` uses the reserved port for `web`.

A listener counts as a squatter when its working directory is known and lies outside the repo. Containers are never flagged.

## Per user: `~/.config/portkill/config.toml`

```
[safe]
protect = ["postgres", ":5432", "my-local-db"]

[tui]
theme = "violet"
sort  = "uptime"
group = true

[theme.violet]
accent = 141
dev    = 214
ok     = 114
bad    = 203
warn   = 221
selBg  = 236
```

| Key | Meaning |
|---|---|
| `safe.protect` | Process names, frameworks (`Redis`) or `:ports` that can never be killed. Matching is case-insensitive |
| `tui.theme` | `dark`, `light`, `mono`, or the name of a `[theme.NAME]` section |
| `tui.sort` | `port`, `pid`, `name`, `uptime` or `mem` |
| `tui.group` | Start grouped by project |
| `theme.NAME.*` | 256-colour numbers for `dim`, `accent`, `dev`, `ok`, `bad`, `warn`, and `selBg` (background). Unset keys fall back to the dark theme |

## Files portkill writes

All under `~/.cache/portkill/` (or your OS cache directory): `history.jsonl` (kills, with the command used for undo), `events.jsonl` (written by the daemon, rotated at 2 MB), and `restart-PORT.log` / `up-NAME.log` for relaunched processes.
