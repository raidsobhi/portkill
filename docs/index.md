---
title: portkill
permalink: /
hero: true
description: Find what owns a port, understand why, and stop it safely. A fast terminal tool written in Go.
---
<section class="hero">
<p class="eyebrow">Open source · Go · Zero dependencies</p>
<p class="num" aria-hidden="true">:3000</p>
<h1>Who is using port 3000?</h1>
<p class="lede">portkill answers in one command, explains who started it, and stops or restarts it without surprises. One static Go binary with no dependencies.</p>
<p class="cta"><a class="btn primary" href="{{ '/install/' | relative_url }}">Get started</a><a class="btn" href="{{ '/cli/' | relative_url }}">Command reference</a></p>
<div class="highlighter-rouge"><pre class="highlight"><code><span class="d">$</span> portkill 3000
<span class="p">:3000/tcp</span>  <b>node</b>  pid 48213  <span class="c">Next.js shop/apps/web</span>
  user     tahar
  up       3h12m
  command  node /home/tahar/code/shop/node_modules/.bin/next dev
  cwd      /home/tahar/code/shop/apps/web
  status   <span class="g">ok to stop</span>
  Send SIGTERM to node (pid 48213)? [y/N] y
  <span class="g">SIGTERM sent, port 3000 is free</span></code></pre></div>
</section>

## What you get

<div class="feature-grid" markdown="1">

- **An answer in seconds.** Port, protocol, PID, process, user, command line, working directory and uptime for every listener, with common dev ports and frameworks recognised.
- **Context, not just a PID.** `portkill why 3000` says how the process was started and what to do next. Docker and Podman containers, `kubectl port-forward` and `ssh -L` tunnels are recognised.
- **Safe by default.** System services, other users' processes and your own shell are refused. A recycled PID is never signalled. Every kill asks first.
- **Fix it and move on.** Restart a dev server from its original command, undo the last kill, or let `portkill run` offer to free the port when your command fails with "address already in use".
- **Three ways in.** A keyboard-first [TUI]({{ '/tui/' | relative_url }}), a scriptable [CLI]({{ '/cli/' | relative_url }}) with JSON output, and a localhost-only [web UI and API]({{ '/integrations/' | relative_url }}).

</div>

## Where to go next

| If you want to... | Read |
|---|---|
| Build and install it | [Install]({{ '/install/' | relative_url }}) |
| See typical situations solved | [Workflows]({{ '/workflows/' | relative_url }}) |
| Learn the keys | [The TUI]({{ '/tui/' | relative_url }}) |
| Reserve ports per repo, set a protect list | [Configuration]({{ '/config/' | relative_url }}) |
| Know exactly what it will and will not kill | [Safety model]({{ '/safety/' | relative_url }}) |
| Send a patch | [Contributing]({{ '/contributing/' | relative_url }}) |
