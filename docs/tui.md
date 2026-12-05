---
title: The TUI
permalink: /tui/
---
Run `portkill` with no arguments. The list refreshes every second, keeps your selection when it changes, and is designed to start in under 100 ms.

The screen has four parts: a header (counts, sort, filters), the listener table, a detail panel for the selected row, and a footer for prompts and messages.

![The portkill TUI listing listening ports with the detail panel for the selected process]({{ '/assets/img/tui.png' | relative_url }})

The listener table shows the port, protocol, PID, process, user and command line. The detail panel below it explains the selection, including why a process is protected.

## Keys

| Key | Action |
|---|---|
| <kbd>j</kbd> <kbd>k</kbd> or arrows | Move. <kbd>ctrl-d</kbd>/<kbd>ctrl-u</kbd> page, <kbd>home</kbd>/<kbd>end</kbd> jump |
| <kbd>h</kbd> <kbd>l</kbd> | Jump to the previous or next project group (when grouped) |
| <kbd>/</kbd> | Filter. Matches port, process, user, command, project, framework, container. `:30` matches ports starting with 30. <kbd>esc</kbd> clears |
| <kbd>x</kbd> | Stop with SIGTERM (asks first) |
| <kbd>X</kbd> | Force kill with SIGKILL (asks first) |
| <kbd>e</kbd> | Toggle escalate: send SIGKILL if SIGTERM is ignored for 2 seconds |
| <kbd>t</kbd> | Toggle tree-kill: signal the whole process group |
| <kbd>R</kbd> | Restart: stop, wait for the port, relaunch from the original command |
| <kbd>U</kbd> | Undo: relaunch the last killed process |
| <kbd>D</kbd> | Stop the Docker or Podman container that publishes this port |
| <kbd>space</kbd> | Mark or unmark a row and move down. <kbd>M</kbd> marks the whole project group. <kbd>esc</kbd> clears marks |
| <kbd>w</kbd> | Why is this port busy? |
| <kbd>p</kbd> | Probe: GET / on the port and show status and page title |
| <kbd>o</kbd> / <kbd>C</kbd> | Open `http://localhost:PORT` in a browser / copy the URL |
| <kbd>v</kbd> | Event log: ports taken and freed this session |
| <kbd>g</kbd> | Group by project (monorepo roots detected) |
| <kbd>s</kbd> | Cycle sort: port, pid, name, uptime, mem |
| <kbd>d</kbd> / <kbd>u</kbd> | Dev ports only / hide UDP |
| <kbd>y</kbd> / <kbd>Y</kbd> | Copy the selected row as JSON / the visible rows as a table |
| <kbd>r</kbd> <kbd>?</kbd> <kbd>q</kbd> | Refresh, help, quit |

Clipboard copy uses the OSC 52 escape sequence. Most modern terminals support it; some need it enabled, and tmux needs `set -g set-clipboard on`.

## Acting on several rows

Mark rows with <kbd>space</kbd>, then press <kbd>x</kbd>, <kbd>X</kbd>, <kbd>R</kbd> or <kbd>D</kbd>. The prompt names how many processes will be affected and how many protected ones were skipped. Marks are dropped when their process exits.

## The detail panel

For the selected row it shows PID, parent PID, user, uptime, bind address, the full command line, working directory, project, the process chain (`bash → npm → node`), connection count, memory, CPU (Linux), and warnings: protected, open to your network, or squatting on a port reserved by the repo you started portkill in.

A port that comes back four times in ten minutes raises a crash-loop warning.

## Flags and themes

```
portkill tui [--theme dark|light|mono|NAME] [--tree] [--unsafe]
```

`--tree` starts with tree-kill on. `--unsafe` allows protected processes (never PID 1). Custom themes are defined in [Configuration](../config/).
