---
title: Web UI and API
permalink: /integrations/
---
## Web UI

```
$ portkill web
portkill web: http://127.0.0.1:7077/  (local only, ctrl-c to stop)
```

![The portkill web UI listing listening ports with their owners and Stop and Force kill actions]({{ '/assets/img/web.png' | relative_url }})

A single page with live filtering, grouping by project, a dev-ports toggle, and two-step Stop and Force kill buttons. It refreshes every 1.5 seconds and follows your light or dark setting. It refuses to bind anything except `127.0.0.1`, `localhost` or `::1`. Protected rows and container ports have disabled buttons with the reason as a tooltip.

## JSON from the CLI

```
$ portkill ls --json --dev
```

Prints an array of listeners. Use `--exposed` to find ports reachable from other machines. The shape is described in the [command reference](../cli/).

## Daemon and Unix socket API

```
$ portkill daemon --notify
portkill daemon: unix:/run/user/1000/portkill.sock (read-only, GET /v1/listeners, /v1/events)
```

The daemon scans once a second, appends events to `events.jsonl`, and sends notifications for ports taken or freed, including crash-loop warnings. Other tools can read its state:

```
$ curl --unix-socket "$XDG_RUNTIME_DIR/portkill.sock" http://localhost/v1/listeners
$ curl --unix-socket "$XDG_RUNTIME_DIR/portkill.sock" http://localhost/v1/events
```

Both responses are objects with `"version": 1` and a `listeners` or `events` array. Breaking changes will bump the version. The socket is mode 0600 and the API cannot kill anything, so editor plugins and launchers can use it without extra risk. Pass `--socket PATH` to choose another location.
