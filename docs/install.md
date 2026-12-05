---
title: Install
permalink: /install/
description: Build portkill from source on Linux or macOS — Go only, zero dependencies, one static binary.
---
portkill supports **Linux** and **macOS**. Prebuilt binaries are not published yet, so you build it from source.

## Requirements

- Go 1.24 or newer
- macOS only: `lsof` and `ps` (both ship with the system)
- Optional: `docker` or `podman` for container names, `notify-send` (Linux) for notifications

## Build

```
$ git clone https://github.com/raidsobhi/portkill.git
$ cd portkill
$ make build
$ sudo install -m 755 bin/portkill /usr/local/bin/portkill
$ portkill version
```

Without `make`: `go build -trimpath -ldflags "-s -w" -o portkill ./cmd/portkill`. The project uses only the Go standard library, so no network access is needed to build.

## First run

```
$ portkill          # interactive TUI
$ portkill ls       # table of every listener
$ portkill 3000     # who owns :3000, and stop it
```

## Shell completions

```
$ portkill completion bash > ~/.local/share/bash-completion/completions/portkill
$ portkill completion zsh  > "${fpath[1]}/_portkill"
$ portkill completion fish > ~/.config/fish/completions/portkill.fish
```

> **Seeing everything.** Without `sudo`, sockets owned by other users show as `(unknown)`. That is expected, and those rows are never killable anyway. See [Troubleshooting](../troubleshooting/).
