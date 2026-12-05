---
title: Workflows
permalink: /workflows/
description: Shortest paths for common port problems — free port 3000, restart a dev server, undo a kill, or find a squatter.
---
Common situations, and the shortest path through each.

## "Something is already on port 3000"

```
$ portkill 3000
```

portkill prints the owner and asks before sending SIGTERM. Add `-y` to skip the question, `-f` to use SIGKILL, or `--escalate` to try SIGTERM first and fall back to SIGKILL after three seconds. If the port is free it says so and exits 0.

## Understand it first

```
$ portkill why 3000
:3000/tcp  node  pid 48213  Next.js shop/apps/web
  ...

  node (pid 48213, user tahar) has held tcp :3000 for 3h12m.
  Process chain: bash → npm → node
  It was started from a terminal shell.
  Likely launch command: node /usr/lib/node_modules/npm/bin/npm-cli.js run dev
  Working directory: ~/code/shop/apps/web
  Looks like Next.js in project shop/apps/web.

  What you can do:
    portkill 3000             stop it (SIGTERM)
    portkill restart 3000     stop it and start it again
    Or run your app on :3001 instead (PORT=3001).
```

For services it names the systemd unit instead, and warns that a supervisor may restart it after a kill.

## Restart and undo

`portkill restart 3000` stops the process, waits for the port to free up, then relaunches it detached, with output in `~/.cache/portkill/restart-3000.log`. Dev servers are often children of `npm run dev`, so portkill relaunches the highest ancestor that runs in the same directory and stops the whole process group first.

Killed the wrong thing? `portkill undo` relaunches the last recorded kill.

> **Not preserved.** The relaunched process gets your current environment, not the original one, and has no terminal attached. Servers that need an interactive terminal should be restarted by hand.

## Never collide in the first place

```
$ portkill free 3000                       # prints 3001 if 3000 is taken
$ portkill run --free -- npm run dev -- --port {port}
portkill: using port 3001 (PORT=3001, {port} is replaced)
```

Without `--free`, `portkill run -- npm run dev` just runs your command and watches its output. If it fails with `EADDRINUSE`, "address already in use" or "port N is in use", portkill shows the owner and asks whether to stop it and retry (at most twice). Use `--no-catch` for programs that need a real terminal, because the watcher pipes their output.

## Keep ports straight across repos

Reserve ports in a `.portkill.toml` at the repo root (see [Configuration](../config/)), then:

```
$ portkill check
web          :3000  running here (node, pid 48213)
api          :4000  held by python3 (pid 9921) from /home/tahar/old-api. Free it: portkill 4000
db           :5432  free
$ portkill up api web
```

## Watch for changes

```
$ portkill watch 3000 5173 --notify
```

prints a timestamped line whenever those ports are taken or freed, with a desktop notification. Run `portkill daemon --notify` to keep watching in the background and record events for `portkill events`.
