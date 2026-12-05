# portkill

See every listening port, who owns it, and stop it safely. TUI first, plus a CLI and a local web UI.
Pure Go standard library: no dependencies, one static binary, starts instantly.

```
go build -o bin/portkill ./cmd/portkill     # or: make build
./bin/portkill                              # TUI
./bin/portkill 3000                         # who owns :3000? kill it? (asks first)
```

## Demo

![portkill TUI demo: browsing listening ports, with the detail panel explaining the selected Docker container](assets/tui.mp4)

The same listeners are also available in a localhost-only web UI (`portkill web`), with live filtering, grouping by project, and Stop / Force kill buttons:

![portkill web UI listing listening ports with their owners and Stop and Force kill buttons](assets/web.png)

## Commands

| Command | What it does |
|---|---|
| `portkill` | Interactive TUI |
| `portkill 3000 [-f] [-y] [--tree] [--escalate] [--dry-run] [--restart]` | Show the owner of :3000, then SIGTERM it |
| `portkill why 3000` | Who started it, how, and what you can do about it |
| `portkill restart 3000` | Stop it and relaunch from its original command |
| `portkill undo` | Relaunch the last thing you killed |
| `portkill who 3000` | Details only, never kills |
| `portkill ls [query] [--json] [--dev] [--tcp\|--udp] [--exposed]` | Table or JSON export |
| `portkill free [start]` | Next free port |
| `portkill run [--free\|--name svc] -- cmd...` | Run with `$PORT`/`{port}` set; on "address already in use" show the owner and offer stop-and-retry |
| `portkill check` / `portkill up [name...]` | Compare or start the ports reserved in `.portkill.toml` |
| `portkill probe 3000` / `open 3000` | HTTP status and title / open in browser |
| `portkill watch [port...] [--notify]` | Print (and notify) when ports are taken or freed |
| `portkill daemon [--socket p] [--notify]` | Background watcher, event log, read-only JSON API on a Unix socket |
| `portkill events` / `history` | Recorded port events / recent kills |
| `portkill web [--addr a]` | Local web UI |
| `portkill completion bash\|zsh\|fish` | Shell completions |

## Config

- **Per repo** `.portkill.toml` (see `examples/portkill.toml`): reserve ports by name and optionally a start command.
  Anything outside the repo sitting on a reserved port is flagged as a squatter.
- **User** `~/.config/portkill/config.toml` (see `examples/config.toml`): a `protect` list of names, frameworks or
  `:ports` that can never be killed, default theme/sort/group, and custom `[theme.NAME]` colors.

## Recognised context

Next.js, NestJS, Vite, Postgres, Redis and more by command line; project and monorepo root by `package.json`,
`Cargo.toml`, `go.mod`, workspace files; Docker and Podman containers including the Compose project/service;
`kubectl port-forward` targets and `ssh -L` tunnels; under WSL, ports held on the Windows side.

## Safety

- Protected by default: PID 1, kernel threads, your own shell/terminal ancestors, sshd/systemd/launchd and
  similar services, and processes owned by other users. `--unsafe` lifts this (never for PID 1).
- The process start time is re-checked immediately before signalling, so a recycled PID is never hit.
- Docker-published ports show the container; killing `docker-proxy` is refused with a `docker stop` hint.
- Web UI: binds loopback only, validates `Host` (DNS rebinding), requires a random per-run token in a custom
  header (CSRF), checks `Origin` on POST, and re-resolves the target server-side before killing.

## Platform notes

- **Linux**: reads `/proc`. Other users' sockets show as "(unknown)" unless run with `sudo`.
- **macOS**: uses `lsof` and `ps` (needs `sudo` to see other users' processes).
- Windows is not supported (signals and `/proc`). Under WSL, `who`/`portkill N` also report Windows-side owners.
- Restart relaunches the recorded command in its working directory, detached, with a log under the cache dir. Environment variables from the original process are not preserved.
- CPU and idle time are sampled while the TUI runs (CPU is Linux only). The daemon API is read-only and cannot kill.

## Layout

```
internal/core   scanning, enrichment (frameworks, projects, Docker), kill, history   <- no UI code
internal/tui    keyboard-first terminal UI
internal/web    localhost server + embedded single-file page
internal/daemon background watcher + Unix-socket JSON API
cmd/portkill    CLI
```

`core` is a plain library, so a daemon or GUI can be added later without touching the scanner.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a PR. Keep patches small, tested, and your own: unreviewed AI-generated code and filler are not accepted. CI checks formatting, vet, tests, and the build on Linux and macOS, and builds the docs site. Issue and PR templates are under `.github/`. The docs site has a [short version](docs/contributing.md) of the guide.

## Documentation site

Preview locally with `cd docs && bundle install && bundle exec jekyll serve --baseurl ""`.

## License

MIT. See [LICENSE](LICENSE).

## Status

Pre-1.0. `portkill version` reports the git tag a binary was built from, or the commit hash for local builds. Merges to `main` cut a release automatically from conventional commits: `fix:` → patch, `feat:` → minor, `!`/`BREAKING CHANGE:` → major.
