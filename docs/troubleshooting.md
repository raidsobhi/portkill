---
title: Troubleshooting
permalink: /troubleshooting/
description: Fix rows that say (unknown), permission errors on Linux and macOS, and ports held by Docker or Windows under WSL.
---
## A row says "(unknown)" or "owner hidden"

You do not have permission to inspect that process. On Linux portkill walks `/proc/*/fd`, which only works for your own processes unless you are root. On macOS `lsof` has the same limit. Run with `sudo` to see them. Unknown rows can never be killed by an unprivileged portkill.

## "portkill needs an interactive terminal"

The TUI uses `stty`, so stdin must be a terminal. In scripts use `portkill ls --json` or `portkill 3000 -y`.

## Copy (`y`) does nothing

Your terminal may not support OSC 52, or has it disabled. In tmux add `set -g set-clipboard on`.

## Restart relaunched something different

portkill guesses the launch command from the process and its ancestors. Check what it will run first with `portkill why PORT` or `portkill PORT --dry-run`. The environment and terminal are not preserved. Output goes to `~/.cache/portkill/restart-PORT.log`.

## A killed service came back

Something supervises it (systemd, Docker restart policy, nodemon, a process manager). `portkill why` names the systemd unit when it can find one. Stop the supervisor instead.

## Docker port says "refusing to kill"

Intentional: stopping `docker-proxy` does not stop the container. Use the command shown, or <kbd>D</kbd> in the TUI.

## WSL: port is free but my server cannot bind

Another program on the Windows side may hold it. portkill reports this (exit code 4) and prints the `taskkill.exe` command.

## `portkill run` output looks different

`run` pipes the child's output so it can watch for "address already in use". Programs that check for a terminal may drop colours or interactivity. Use `--no-catch`.

## Known limits

- Windows is not supported.
- CPU usage and idle time are Linux-only and are measured only while the TUI or daemon is running.
- Uptime assumes a 100 Hz kernel clock, which is true on nearly all Linux systems.
- Framework detection is based on command-line text and can be wrong. Treat it as a hint.
