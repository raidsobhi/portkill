# Contributing to portkill

portkill is a small Go tool with no dependencies. Patches should stay the same size: one idea, a small diff, and a clear reason. For anything larger than a bug fix or a contained feature, open an issue first so we can agree on the shape before you write code.

## No AI slop

We do not accept patches that were generated and pasted without being understood. Concretely:

- You must be able to explain every line you send and why it is there.
- No restated requirements, generated summaries, or comments that say what the code already says.
- No speculative abstractions, defensive branches for impossible cases, or tests that only assert what the implementation literally returned.
- No bulk rewrites, reformatting of untouched files, or docs describing behaviour the code does not have.

Using a tool to find a bug or draft an approach is fine. The patch still has to be yours: cut it down, name things properly, run it, and keep only what you would have written yourself. If a PR reads like unedited model output, we will close it with a pointer to this file. That is about the patch, not about you.

## Before you start

- Search existing issues and PRs. If someone already reported it, add what you know there instead of opening another one.
- For a bug, include a way to reproduce it, ideally a test that fails on the current code.
- For a new command or flag, say what problem it solves and why the existing commands do not. A two-line check can save a wasted afternoon.

## Development setup

Go 1.24 or newer. There are no third-party modules, so no download step.

```
make build             # bin/portkill
make install           # go install, if you want it on PATH
go vet ./...
go test ./...
```

CI runs on pushes and pull requests across Linux and macOS: `gofmt -l .` must print nothing, then `go vet ./...`, `go test ./...`, and `make build` must pass. Run the same commands before you push. Linux is the primary platform; macOS uses a separate scan file. If your change touches process scanning, test it on both if you can, and say which platform you actually tested on.

## Where code lives

```
cmd/portkill      CLI entry point and subcommands
internal/core     scanning, enrichment, kill, restart, config, events   (no UI code)
internal/tui      terminal UI (raw ANSI + stty, no dependencies)
internal/web      localhost server and the embedded page
internal/daemon   background watcher and Unix-socket API
docs              the documentation site
```

`core` is a plain library. Frontends call `core.Scan()` and act on the returned `Listener` values; keep UI, terminal, and HTTP concerns out of it. Platform differences live in `scan_linux.go` and `scan_darwin.go` (`scanPlatform`, `readProc`, `procCwd`, `connCounts`, `cgroupUnit`, `WindowsOwner`). Add a new build-tagged file for another platform rather than scattering `runtime.GOOS` checks through the code.

## Code rules

- Standard library only. Do not add a dependency without discussing it in an issue first.
- Wrap errors with context. Do not silently ignore a failed scan or signal.
- Do not weaken the safety model: protected processes stay protected, the process start time is rechecked before signalling, destructive actions ask first in every frontend, the web UI stays loopback-only with its token and `Origin` checks, and the daemon API stays read-only.
- Comments explain a non-obvious *why*. Well-named functions do not need a comment repeating what they do.
- Match the surrounding style. Do not reformat files you are not changing.

## Tests

Test the behaviour a user sees. Table-driven tests are fine where they make cases easier to read; fixtures and expected values should be small and explicit. Avoid sleeps and timing-dependent assertions where possible.

Integration tests that bind real listeners are welcome. They must pick a free port, clean up after themselves, and skip cleanly when the platform cannot support them.

## Docs

If you change a command, flag, key binding, or safety behaviour, update `README.md` and the matching page in `docs/` in the same PR. `docs/contributing.md` is the site version of this guide; keep them from drifting apart. CI builds the site with the versions in `docs/Gemfile.lock` on PRs that touch `docs/`.

Preview the site with:

```
cd docs
bundle install
bundle exec jekyll serve --baseurl ""
```

## Commits and pull requests

- One logical change per commit. Use a Conventional Commits prefix and an imperative subject: `fix: correct PID reuse check`, `feat: add port reservations`. Releases are cut automatically from commits merged to `main`: `fix:` bumps the patch version, `feat:` the minor, and `!` or a `BREAKING CHANGE:` footer the major. Other prefixes (`docs:`, `chore:`, `test:`) do not trigger a release.
- In the PR, say what changed, why, and how you tested it, including the platform. Link the issue if there is one. Fill in the template; delete prompts you do not need rather than leaving them.
- Keep unrelated fixes, formatting, and refactors out of the PR. Reviewers may ask you to split it.
- A PR is done when it builds, passes `go vet` and `go test`, has a test for new behaviour, and leaves the docs accurate.
