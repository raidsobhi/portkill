package tui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"portkill/internal/core"
)

// pickTheme resolves a built-in theme or a [theme.NAME] section of config.toml.
func pickTheme(name string, custom map[string]map[string]string) theme {
	if t, found := themes[name]; found {
		return t
	}
	base := themes["dark"]
	kv, found := custom[name]
	if !found {
		return base
	}
	set := func(dst *string, key string, bg bool) {
		v, has := kv[key]
		if !has {
			return
		}
		if _, err := strconv.Atoi(v); err != nil {
			return
		}
		if bg {
			*dst = "\x1b[48;5;" + v + "m"
		} else {
			*dst = "\x1b[38;5;" + v + "m"
		}
	}
	set(&base.dim, "dim", false)
	set(&base.accent, "accent", false)
	set(&base.dev, "dev", false)
	set(&base.ok, "ok", false)
	set(&base.bad, "bad", false)
	set(&base.warn, "warn", false)
	set(&base.selBg, "selBg", true)
	return base
}

func humanBytes(n uint64) string {
	const u = 1024
	switch {
	case n < u*u:
		return fmt.Sprintf("%d KB", n/u)
	case n < u*u*u:
		return fmt.Sprintf("%d MB", n/(u*u))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(u*u*u))
}

// afterScan folds a fresh scan into the UI state: reservations, CPU, idle
// time, events, flap warnings, and stale marks.
func (a *app) afterScan(ls []core.Listener) {
	now := time.Now()
	a.repo.Annotate(ls)

	elapsed := now.Sub(a.prevAt).Seconds()
	ticks := map[int]uint64{}
	for _, l := range ls {
		if l.PID > 0 && l.CPUTicks > 0 {
			ticks[l.PID] = l.CPUTicks
			if prev, ok := a.ticks[l.PID]; ok && elapsed > 0 && l.CPUTicks >= prev {
				a.cpu[l.PID] = float64(l.CPUTicks-prev) / elapsed // 100 ticks/s = 100%
			}
		}
	}
	a.ticks, a.prevAt = ticks, now

	active := map[string]time.Time{}
	live := map[string]bool{}
	for _, l := range ls {
		k := l.Key()
		live[k] = true
		t, seen := a.lastActive[k]
		if l.Conns > 0 || !seen {
			t = now
		}
		active[k] = t
	}
	a.lastActive = active
	for k := range a.marks {
		if !live[k] {
			delete(a.marks, k)
		}
	}

	cur := core.Snapshot(ls)
	if a.prev != nil {
		var short []string
		flap := ""
		for _, e := range core.Diff(a.prev, cur, now) {
			a.events = append(a.events, e)
			short = append(short, e.Short())
			if e.Kind == "taken" {
				if n := a.flaps.Add(e.Port, now, 10*time.Minute); n >= 4 {
					flap = fmt.Sprintf(":%d came back %d times in 10 minutes (crash loop?)", e.Port, n)
				}
			}
		}
		if len(a.events) > 200 {
			a.events = a.events[len(a.events)-200:]
		}
		if len(short) > 3 {
			short = append(short[:3], fmt.Sprintf("+%d more", len(short)-3))
		}
		if len(short) > 0 {
			a.setFlash(strings.Join(short, "   "), false)
		}
		if flap != "" {
			a.setFlash(flap, true)
		}
	}
	a.prev = cur
	a.all = ls
	a.treePID = -1
	a.rebuild()
}

// ---- actions

func (a *app) targets() []core.Listener {
	if len(a.marks) == 0 {
		if len(a.view) == 0 {
			return nil
		}
		return []core.Listener{a.view[a.cur]}
	}
	var out []core.Listener
	for _, l := range a.all {
		if a.marks[l.Key()] {
			out = append(out, l)
		}
	}
	return out
}

// ask validates the targets for act ("kill", "restart", "docker") and opens the confirm prompt.
func (a *app) ask(act string, force bool) {
	var ok []core.Listener
	var firstErr error
	skipped := 0
	for _, l := range a.targets() {
		var err error
		if act == "docker" {
			if l.Container == "" {
				err = errors.New("that port is not published by a container")
			}
		} else {
			err = core.Precheck(l, a.opts)
		}
		if err != nil {
			skipped++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		ok = append(ok, l)
	}
	if len(ok) == 0 {
		if firstErr != nil {
			a.setFlash(firstErr.Error(), true)
		}
		return
	}
	a.pendingSet, a.pendingAct, a.pendingForce, a.skipped, a.mode = ok, act, force, skipped, modeConfirm
}

func (a *app) runAct() {
	set, act, o := a.pendingSet, a.pendingAct, a.opts
	o.Force, o.Grace = a.pendingForce, 2*time.Second
	a.marks = map[string]bool{}
	go func() {
		done, failed := 0, 0
		last := ""
		for _, l := range set {
			text := ""
			var err error
			switch act {
			case "restart":
				rr, e := core.Restart(l, o)
				err = e
				if e == nil {
					text = fmt.Sprintf("restarted %s on :%d as pid %d (log: %s)", l.Name, l.Port, rr.PID, rr.Log)
				}
			case "docker":
				err = core.StopContainer(l)
				if err == nil {
					text = "stopped container " + l.Container
				}
			default:
				res, e := core.Kill(l, o)
				err = e
				if e == nil {
					if res.Exited {
						text = fmt.Sprintf("%s sent to %s (pid %d), port %d is free", res.Signal, l.Name, l.PID, l.Port)
					} else {
						err = fmt.Errorf("%s is still running after %s. Press X to force kill", l.Name, res.Signal)
					}
				}
			}
			if err != nil {
				failed++
				last = err.Error()
			} else {
				done++
				last = text
			}
		}
		if len(set) == 1 {
			a.msgs <- msg{last, failed > 0}
			return
		}
		a.msgs <- msg{fmt.Sprintf("%d done, %d failed. Last: %s", done, failed, last), failed > 0}
	}()
}

func (a *app) undo() {
	go func() {
		e, pid, logPath, err := core.Undo()
		if err != nil {
			a.msgs <- msg{err.Error(), true}
			return
		}
		a.msgs <- msg{fmt.Sprintf("relaunched %s (was :%d) as pid %d (log: %s)", e.Name, e.Port, pid, logPath), false}
	}()
}

func (a *app) probe() {
	if len(a.view) == 0 {
		return
	}
	l := a.view[a.cur]
	if l.Proto != "tcp" {
		a.setFlash("probe only works on TCP ports", true)
		return
	}
	a.setFlash(fmt.Sprintf("probing :%d ...", l.Port), false)
	go func() {
		r := core.Probe(l)
		a.msgs <- msg{fmt.Sprintf(":%d %s", l.Port, r.String()), r.Err != ""}
	}()
}

func (a *app) open(copyOnly bool) {
	if len(a.view) == 0 {
		return
	}
	l := a.view[a.cur]
	if l.Proto != "tcp" {
		a.setFlash("only TCP ports have a URL", true)
		return
	}
	u := core.URL(l)
	if copyOnly {
		a.copy(u)
		a.setFlash("copied "+u+" (needs OSC 52 terminal support)", false)
		return
	}
	if err := core.OpenURL(u); err != nil {
		a.setFlash("could not open a browser: "+err.Error(), true)
		return
	}
	a.setFlash("opened "+u, false)
}

func (a *app) showWhy() {
	if len(a.view) == 0 {
		return
	}
	l := a.view[a.cur]
	lines := []string{fmt.Sprintf(" Why is :%d busy?", l.Port), ""}
	for _, ln := range core.Why(l) {
		lines = append(lines, " "+ln)
	}
	lines = append(lines, "", " Any key closes this.")
	a.overlay, a.mode = lines, modeHelp
}

func (a *app) showEvents() {
	lines := []string{" Port events this session (newest first)", ""}
	if len(a.events) == 0 {
		lines = append(lines, " Nothing has been taken or freed yet.")
	}
	for i := len(a.events) - 1; i >= 0; i-- {
		e := a.events[i]
		lines = append(lines, fmt.Sprintf(" %s  %s", e.Time.Format("15:04:05"), e.String()))
	}
	a.overlay, a.mode = lines, modeHelp
}

// ---- drawing pieces

var helpLines = []string{
	" Move     j/k or arrows   h/l jump project groups   ctrl-d/u page   home/end",
	" Find     /  filter by port, process, user, command, project (':30' = ports starting 30)",
	" Stop     x SIGTERM   X SIGKILL   e toggle escalate (SIGKILL if ignored)   t tree-kill",
	" Select   space mark   M mark whole project group   esc clears marks   (x/R then act on all marked)",
	" Restart  R stop and relaunch from its original command   U undo the last kill",
	" Inspect  w why is this busy   p probe HTTP   o open in browser   C copy URL   v event log",
	" View     g group   s sort (port/pid/name/uptime/mem/project)   d dev only   u hide UDP",
	" Docker   D stop the container that publishes this port",
	" Copy     y selected as JSON   Y visible rows as a table   (OSC 52)",
	" Other    r refresh   ? help   q quit",
	"",
	" Protected rows (system services, other users, your shell, your protect list) are never killed",
	" unless --unsafe. Any key closes this help.",
}

func (a *app) detail() (d1, d2, d3, d4 []seg) {
	if len(a.view) == 0 {
		return
	}
	l := a.view[a.cur]
	pid := "?"
	if l.PID > 0 {
		pid = strconv.Itoa(l.PID)
	}
	d1 = []seg{
		{" " + l.Name, a.th.head},
		{fmt.Sprintf("  pid %s  ppid %d  user %s  up %s  %s %s:%d", pid, l.PPID, l.User, l.Uptime(), l.Proto, l.Addr, l.Port), a.th.dim},
	}
	switch {
	case l.Protected != "":
		d1 = append(d1, seg{"   protected: " + l.Protected, a.th.bad})
	case l.Container != "":
		d1 = append(d1, seg{fmt.Sprintf("   container %s (%s)", l.Container, l.Image), a.th.ok})
	default:
		d1 = append(d1, seg{"   ok to stop", a.th.ok})
	}
	d2 = []seg{{" cmd  ", a.th.dim}, {core.Clean(l.Cmdline, 0), ""}}
	d3 = []seg{{" cwd  ", a.th.dim}, {l.Cwd, ""}}
	if l.Project != "" {
		d3 = append(d3, seg{"   project ", a.th.dim}, seg{l.Project, a.th.accent})
	}
	if l.PID > 0 {
		d3 = append(d3, seg{"   tree ", a.th.dim}, seg{a.tree(l), ""})
	}

	d4 = []seg{{" use  ", a.th.dim}}
	info := []string{}
	if l.Proto == "tcp" {
		info = append(info, fmt.Sprintf("%d connections", l.Conns))
		if t, ok := a.lastActive[l.Key()]; ok && l.Conns == 0 && time.Since(t) >= 10*time.Minute {
			info = append(info, "idle "+core.FormatDuration(time.Since(t))+" (since portkill started watching)")
		}
	}
	if l.RSS > 0 {
		info = append(info, "mem "+humanBytes(l.RSS))
	}
	if c, ok := a.cpu[l.PID]; ok {
		info = append(info, fmt.Sprintf("cpu %.1f%%", c))
	}
	d4 = append(d4, seg{strings.Join(info, "   "), ""})
	if l.Exposed {
		d4 = append(d4, seg{"   open to your network (all interfaces)", a.th.warn})
	}
	switch {
	case l.Reserved != "" && l.Squatter:
		d4 = append(d4, seg{fmt.Sprintf("   reserved for %q here, held from outside this repo", l.Reserved), a.th.bad})
	case l.Reserved != "":
		d4 = append(d4, seg{fmt.Sprintf("   reserved: %s", l.Reserved), a.th.ok})
	}
	return
}

func (a *app) footer() []seg {
	switch {
	case a.mode == modeConfirm:
		sig := "SIGTERM"
		if a.pendingForce {
			sig = "SIGKILL"
		} else if a.opts.Escalate {
			sig = "SIGTERM, then SIGKILL if ignored for 2s"
		}
		l := a.pendingSet[0]
		who := fmt.Sprintf("%s (pid %d) on :%d", l.Name, l.PID, l.Port)
		if len(a.pendingSet) > 1 {
			who = fmt.Sprintf("%d processes", len(a.pendingSet))
		}
		var q string
		switch a.pendingAct {
		case "restart":
			q = fmt.Sprintf("Restart %s (%s, then relaunch)", who, sig)
		case "docker":
			q = "Stop the container for " + who
		default:
			scope := ""
			if a.opts.Group {
				scope = " and its process group"
			}
			q = fmt.Sprintf("Send %s to %s%s", sig, who, scope)
		}
		if a.skipped > 0 {
			q += fmt.Sprintf(" [%d protected, skipped]", a.skipped)
		}
		return []seg{{" " + q + "?  y = yes, any other key cancels", a.th.warn}}
	case a.mode == modeFilter:
		return []seg{{" enter keeps the filter, esc clears it", a.th.dim}}
	case time.Now().Before(a.flashUntil):
		c := a.th.ok
		if a.flashBad {
			c = a.th.bad
		}
		return []seg{{" " + a.flash, c}}
	}
	return []seg{{" j/k move  space mark  x stop  X force  R restart  w why  p probe  o open  / filter  ? help  q quit", a.th.dim}}
}
