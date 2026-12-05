---
title: Command reference
permalink: /cli/
description: Every portkill command and flag — find, stop, restart and inspect whatever owns a port, with exit codes and JSON output.
---
## Find and stop

| Command | What it does |
|---|---|
| `portkill 3000` | Show the owner of :3000, ask, send SIGTERM. Same as `portkill kill 3000` |
| `portkill who 3000` | Details only. Never kills |
| `portkill why 3000` | Explain who started it, how, and what you can do |
| `portkill restart 3000` | Stop it and relaunch from its original command |
| `portkill undo` | Relaunch the most recently killed process that has a recorded command |
| `portkill ls [query]` | List listeners as a table |

### Kill flags

| Flag | Meaning |
|---|---|
| `-f`, `--force` | SIGKILL instead of SIGTERM |
| `-y`, `--yes` | Do not ask |
| `--escalate` | SIGKILL if SIGTERM is ignored for 3 seconds |
| `--tree` | Signal the whole process group |
| `--restart` | Relaunch after stopping |
| `--dry-run` | Print what would happen and do nothing |
| `--unsafe` | Allow protected processes (never PID 1) |

### List flags

`--json`, `--dev` (common dev ports), `--tcp`, `--udp`, `--exposed` (reachable from other machines). The positional query uses the same syntax as the TUI filter.

## Avoid collisions

| Command | What it does |
|---|---|
| `portkill free [start]` | Print the first free TCP port at or above `start` (default 3000) |
| `portkill run [--free] [--start N] [--name svc] [--no-catch] -- cmd...` | Run a command. `--free` picks a free port, `--name` uses the port reserved in `.portkill.toml`. Both set `$PORT` and replace `{port}` in the arguments. If the command fails with "address already in use", portkill shows the owner and offers to stop it and retry |
| `portkill check` | Compare ports reserved in `.portkill.toml` with what is listening |
| `portkill up [name...]` | Start the `[cmd]` entries from `.portkill.toml`, each with its `PORT` |

## Inspect and watch

| Command | What it does |
|---|---|
| `portkill probe 3000` | HTTP status, title and server header of what answers |
| `portkill open 3000` | Open `http://localhost:3000` |
| `portkill watch [port...] [--notify]` | Print a line when a port is taken or freed |
| `portkill events` | Recent events recorded by the daemon |
| `portkill history` | The 20 most recent kills |
| `portkill daemon [--socket path] [--notify]` | Background watcher with a read-only API (see [Web UI and API](../integrations/)) |
| `portkill web [--addr 127.0.0.1:7077]` | Local web UI |
| `portkill completion SHELL` | Print a completion script for bash, zsh or fish |
| `portkill version` | Print the version |

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success, or the port was already free |
| 1 | Failed, or the process is still running after the signal |
| 2 | Usage error |
| 3 | Refused: the process is protected, or owned by a container |
| 4 | The port is free in Linux but held by Windows (WSL) |

`ls --json` prints an array of objects with fields such as `proto`, `addr`, `port`, `pid`, `name`, `cmdline`, `user`, `cwd`, `started`, `framework`, `project`, `container`, `connections`, `exposed` and `protected`. Optional fields such as `cwd`, `project` and `container` are omitted when empty.
