---
title: Contributing
permalink: /contributing/
description: How to send a patch to portkill, and what we do not accept.
---

The full guide is [CONTRIBUTING.md]({{ site.repo }}/blob/main/CONTRIBUTING.md) in the repository. This page is the short version.

## The bar

One idea, a small diff, and a clear reason. Search existing issues before opening a new one, and discuss anything bigger than a contained fix first. For a bug, include a way to reproduce it, ideally a test that fails on the current code.

We do not accept unreviewed AI-generated contributions. You must be able to explain every line you send: no generated summaries, comments that restate the code, speculative abstractions, tests that assert nothing, bulk rewrites, or docs describing behaviour that does not exist. Using a tool to find a bug or draft an approach is fine, but the patch has to be yours — cut it down, run it, and keep only what you would have written. A PR that reads like unedited model output will be closed with a pointer to the guide.

## Layout

```
cmd/portkill      CLI entry point and subcommands
internal/core     scanning, enrichment, kill, restart, config, events   (no UI code)
internal/tui      terminal UI (raw ANSI + stty, no dependencies)
internal/web      localhost server and the embedded page
internal/daemon   background watcher and Unix-socket API
docs              this site
```

`core` is a plain library. Frontends call `core.Scan()` and act on the returned `Listener` values, so a new frontend should not need to touch scanning or put terminal and HTTP concerns in it.

## Platform code

Platform differences live in `scan_linux.go` and `scan_darwin.go`: `scanPlatform`, `readProc`, `procCwd`, `connCounts`, `cgroupUnit` and `WindowsOwner`. Linux reads `/proc`. macOS shells out to `lsof` and `ps`. Add a new build-tagged file for another platform instead of scattering `runtime.GOOS` checks through the code. Say which platform you tested on.

## Code rules

Standard library only; raise a dependency in an issue before adding it. Wrap errors with context, comment only the non-obvious *why*, and do not reformat untouched files. Do not weaken the safety model: protected processes stay protected, the start time is rechecked before a signal, destructive actions ask first, the web UI stays loopback-only, and the daemon API stays read-only.

## Build and test

```
$ make build
$ go vet ./...
$ go test ./...
```

CI runs these checks on Linux and macOS for every push and PR, and also requires `gofmt -l .` to print nothing. Run them locally before pushing.

Tests cover address parsing, filtering, deduplication, framework and tunnel detection, protection rules, config parsing, event diffing and free-port search. Test the behaviour a user sees, and make new tests fail on the old code. Integration tests that spawn real listeners are a good first contribution; they should pick a free port, clean up, and skip cleanly where the platform cannot support them.

## Pull requests

Use the PR template. Say what changed, why, and how you tested it. Keep unrelated fixes and formatting out, and update `README.md` and the relevant `docs/` page when behaviour changes.

Use a Conventional Commits prefix in commit subjects: `fix:`, `feat:`, `docs:`, `chore:`. Merges to `main` trigger a release: `fix:` bumps the patch version, `feat:` the minor, and `!` or a `BREAKING CHANGE:` footer the major. Other prefixes do not cut a release.

## Preview these docs

```
$ cd docs
$ bundle install
$ bundle exec jekyll serve --baseurl ""
```

Then open `http://127.0.0.1:4000/`. The site is plain Markdown plus one layout, so most edits are just text. CI builds the site from `docs/Gemfile.lock` on pushes and PRs that touch `docs/`.
