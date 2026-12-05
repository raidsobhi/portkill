---
title: Safety model
permalink: /safety/
description: What portkill will and will not kill — protected processes, PID 1, other users' processes, and recycled-PID checks.
---
portkill is built so that a mistaken keypress costs as little as possible.

## What it refuses to kill

Unless you pass `--unsafe`, these rows are protected and every kill, restart and group action skips them:

- PID 1 (never killable, even with `--unsafe`), kernel threads, and processes whose owner is hidden from you
- Your own shell, terminal and portkill itself (the ancestors of the running process)
- Critical services: systemd, sshd, dbus, NetworkManager, launchd, Xorg, containerd, dockerd and similar
- Processes owned by another user (unless you are root)
- Anything on your `safe.protect` list

## Containers

Ports published by Docker or Podman are owned by a proxy process, and killing it does not stop the container. portkill refuses and tells you the real command, for example `docker stop db` or `docker compose -p shop stop db`. In the TUI, <kbd>D</kbd> runs it for you.

## Never the wrong process

Right before sending a signal, portkill re-reads the process and compares its start time with the one it showed you. If the PID was recycled by a different process, it stops with an error. Start times have one-second resolution, and a two-second tolerance applies.

## Never a surprise

- Interactive kills always ask. The prompt names the signal, the process and whether the whole group will be signalled.
- Escalation to SIGKILL is opt-in (`--escalate`, <kbd>e</kbd>) and shown in the prompt.
- `--dry-run` shows what would happen.

## The web UI and daemon

The web UI binds to loopback only, validates the `Host` header (DNS rebinding), requires a random per-run token in a custom header (CSRF), checks `Origin` on writes, and looks the target up again on the server before killing. The daemon API is read-only, listens on a Unix socket with mode 0600, and has no kill endpoint.

## Things to know

- `history.jsonl` stores full command lines so `undo` works. They may contain secrets passed as arguments. Delete the file if that matters to you.
- Protection reasons are heuristics. Review the list for your own machine and add anything precious to `safe.protect`.
