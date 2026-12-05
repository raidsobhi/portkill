// Package tui is a keyboard-first terminal UI. It uses raw ANSI and `stty`
// so the binary has zero dependencies and starts instantly.
package tui

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"portkill/internal/core"
)

type Config struct {
	Unsafe bool   // allow killing protected processes
	Tree   bool   // signal whole process groups
	Theme  string // dark | light | mono | a [theme.NAME] from config.toml
	Sort   string // initial sort key
	Group  bool   // start grouped by project
	Custom map[string]map[string]string
	Repo   *core.RepoConfig // .portkill.toml found from the working directory
}

const reset = "\x1b[0m"

type theme struct{ dim, accent, dev, ok, bad, warn, selBg, head string }

var themes = map[string]theme{
	"dark":  {dim: "\x1b[38;5;245m", accent: "\x1b[38;5;80m", dev: "\x1b[38;5;215m", ok: "\x1b[38;5;114m", bad: "\x1b[38;5;203m", warn: "\x1b[38;5;221m", selBg: "\x1b[48;5;237m", head: "\x1b[1;38;5;252m"},
	"light": {dim: "\x1b[38;5;243m", accent: "\x1b[38;5;25m", dev: "\x1b[38;5;166m", ok: "\x1b[38;5;28m", bad: "\x1b[38;5;160m", warn: "\x1b[38;5;130m", selBg: "\x1b[48;5;254m", head: "\x1b[1m"},
	"mono":  {selBg: "\x1b[7m", head: "\x1b[1m"},
}

type mode int

const (
	modeNormal mode = iota
	modeFilter
	modeConfirm
	modeHelp
)

type seg struct{ text, color string }
type rowLine struct {
	segs []seg
	idx  int // index into view, or -1 for group headers
}
type scanResult struct {
	ls  []core.Listener
	err error
}
type msg struct {
	text string
	bad  bool
}

var sortKeys = []string{"port", "pid", "name", "uptime", "mem", "project"}

type app struct {
	th   theme
	out  *bufio.Writer
	w, h int

	all, view []core.Listener
	prev      map[string]core.Listener
	cur, top  int

	mode          mode
	filter, input string
	sortIdx       int
	group         bool
	devOnly       bool
	showUDP       bool
	opts          core.KillOpts

	pending      core.Listener
	pendingForce bool

	flash      string
	flashBad   bool
	flashUntil time.Time

	scanning bool
	scans    chan scanResult
	msgs     chan msg

	treePID int
	treeStr string

	marks      map[string]bool
	events     []core.Event
	flaps      *core.FlapTracker
	lastActive map[string]time.Time
	ticks      map[int]uint64
	cpu        map[int]float64
	prevAt     time.Time
	repo       *core.RepoConfig
	overlay    []string
	pendingSet []core.Listener
	pendingAct string
	skipped    int
}

// Run starts the TUI and blocks until the user quits.
func Run(cfg Config) error {
	th := pickTheme(cfg.Theme, cfg.Custom)
	restore, err := rawMode()
	if err != nil {
		return err
	}
	defer restore()

	a := &app{
		th: th, out: bufio.NewWriter(os.Stdout), showUDP: true,
		opts:  core.KillOpts{Unsafe: cfg.Unsafe, Group: cfg.Tree},
		scans: make(chan scanResult, 1), msgs: make(chan msg, 8), treePID: -1,
		marks: map[string]bool{}, flaps: core.NewFlapTracker(), lastActive: map[string]time.Time{},
		ticks: map[int]uint64{}, cpu: map[int]float64{}, repo: cfg.Repo, group: cfg.Group,
	}
	for i, k := range sortKeys {
		if k == cfg.Sort {
			a.sortIdx = i
		}
	}
	a.w, a.h = termSize()
	a.write("\x1b[?1049h\x1b[?25l\x1b[2J")
	defer a.write("\x1b[?25h\x1b[?1049l")

	keys := make(chan string, 64)
	go readKeys(keys)
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	a.scanAsync()
	a.draw()
	for {
		select {
		case k, ok := <-keys:
			if !ok || a.handleKey(k) {
				return nil
			}
		case <-winch:
			a.w, a.h = termSize()
			a.write("\x1b[2J")
		case <-quit:
			return nil
		case <-tick.C:
			a.scanAsync()
		case r := <-a.scans:
			a.onScan(r)
		case m := <-a.msgs:
			a.setFlash(m.text, m.bad)
			a.scanAsync()
		}
		a.draw()
	}
}

// ---- terminal plumbing

func rawMode() (func(), error) {
	get := exec.Command("stty", "-g")
	get.Stdin = os.Stdin
	saved, err := get.Output()
	if err != nil {
		return nil, errors.New("portkill needs an interactive terminal (try `portkill ls` instead)")
	}
	set := exec.Command("stty", "-icanon", "-echo", "min", "1", "time", "0")
	set.Stdin = os.Stdin
	if err := set.Run(); err != nil {
		return nil, err
	}
	state := strings.TrimSpace(string(saved))
	return func() {
		c := exec.Command("stty", state)
		c.Stdin = os.Stdin
		_ = c.Run()
	}, nil
}

func termSize() (int, int) {
	c := exec.Command("stty", "size")
	c.Stdin = os.Stdin
	b, err := c.Output()
	if err != nil {
		return 80, 24
	}
	var r, w int
	if _, err := fmt.Sscanf(string(b), "%d %d", &r, &w); err != nil || r == 0 || w == 0 {
		return 80, 24
	}
	return w, r
}

func (a *app) write(s string) {
	a.out.WriteString(s)
	a.out.Flush()
}

func readKeys(ch chan<- string) {
	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			close(ch)
			return
		}
		for _, k := range splitKeys(string(buf[:n])) {
			ch <- k
		}
	}
}

func splitKeys(s string) []string {
	var keys []string
	for len(s) > 0 {
		if s[0] == 0x1b {
			if len(s) >= 3 && (s[1] == '[' || s[1] == 'O') {
				j := 2
				for j < len(s) && !(s[j] >= 0x40 && s[j] <= 0x7e) {
					j++
				}
				if j >= len(s) {
					break
				}
				keys = append(keys, csiName(s[1:j+1]))
				s = s[j+1:]
				continue
			}
			keys = append(keys, "esc")
			s = s[1:]
			continue
		}
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		switch r {
		case '\r', '\n':
			keys = append(keys, "enter")
		case 0x7f, 0x08:
			keys = append(keys, "backspace")
		case 3:
			keys = append(keys, "ctrl-c")
		case 4:
			keys = append(keys, "ctrl-d")
		case 21:
			keys = append(keys, "ctrl-u")
		case '\t':
			keys = append(keys, "tab")
		default:
			keys = append(keys, string(r))
		}
	}
	return keys
}

func csiName(s string) string {
	switch s {
	case "[A", "OA":
		return "up"
	case "[B", "OB":
		return "down"
	case "[C", "OC":
		return "right"
	case "[D", "OD":
		return "left"
	case "[5~":
		return "pgup"
	case "[6~":
		return "pgdn"
	case "[H", "[1~", "OH":
		return "home"
	case "[F", "[4~", "OF":
		return "end"
	}
	return "unknown"
}

// ---- data

func (a *app) scanAsync() {
	if a.scanning {
		return
	}
	a.scanning = true
	go func() {
		ls, err := core.Scan()
		a.scans <- scanResult{ls, err}
	}()
}

func (a *app) onScan(r scanResult) {
	a.scanning = false
	if r.err != nil {
		a.setFlash("scan failed: "+r.err.Error(), true)
		return
	}
	a.afterScan(r.ls)
}

func (a *app) rebuild() {
	sel := ""
	if a.cur < len(a.view) {
		sel = a.view[a.cur].Key()
	}
	v := make([]core.Listener, 0, len(a.all))
	for _, l := range a.all {
		if (!a.showUDP && l.Proto == "udp") || (a.devOnly && !l.Dev) || !core.Match(l, a.filter) {
			continue
		}
		v = append(v, l)
	}
	key := sortKeys[a.sortIdx]
	if a.group {
		key = "project"
	}
	core.SortBy(v, key)
	a.view = v
	for i, l := range v {
		if l.Key() == sel {
			a.cur = i
			break
		}
	}
	a.move(0)
}

func (a *app) move(n int) {
	a.cur += n
	if a.cur >= len(a.view) {
		a.cur = len(a.view) - 1
	}
	if a.cur < 0 {
		a.cur = 0
	}
}

func (a *app) jumpGroup(dir int) {
	if !a.group || len(a.view) == 0 {
		return
	}
	g := a.view[a.cur].Group()
	if dir > 0 {
		for i := a.cur + 1; i < len(a.view); i++ {
			if a.view[i].Group() != g {
				a.cur = i
				return
			}
		}
		return
	}
	i := a.cur
	for i > 0 && a.view[i-1].Group() == g {
		i--
	}
	if i == a.cur && i > 0 {
		pg := a.view[i-1].Group()
		for i > 0 && a.view[i-1].Group() == pg {
			i--
		}
	}
	a.cur = i
}

func (a *app) setFlash(text string, bad bool) {
	a.flash, a.flashBad, a.flashUntil = text, bad, time.Now().Add(5*time.Second)
}

// ---- input

func (a *app) handleKey(k string) bool {
	switch a.mode {
	case modeFilter:
		return a.filterKey(k)
	case modeConfirm:
		a.mode = modeNormal
		if k == "y" || k == "Y" || k == "enter" {
			a.runAct()
		} else {
			a.setFlash("cancelled", false)
		}
		return false
	case modeHelp:
		a.mode = modeNormal
		return false
	}
	half := a.h / 2
	switch k {
	case "q", "ctrl-c":
		return true
	case "esc":
		if len(a.marks) > 0 {
			a.marks = map[string]bool{}
		} else if a.filter != "" {
			a.filter, a.input = "", ""
			a.rebuild()
		}
	case "j", "down":
		a.move(1)
	case "k", "up":
		a.move(-1)
	case "ctrl-d", "pgdn":
		a.move(half)
	case "ctrl-u", "pgup":
		a.move(-half)
	case "home":
		a.cur = 0
	case "end":
		a.cur = len(a.view) - 1
		a.move(0)
	case "l", "right":
		a.jumpGroup(1)
	case "h", "left":
		a.jumpGroup(-1)
	case "/":
		a.mode, a.input = modeFilter, a.filter
	case "x":
		a.ask("kill", false)
	case "X":
		a.ask("kill", true)
	case "g":
		a.group = !a.group
		a.rebuild()
	case "s":
		a.sortIdx = (a.sortIdx + 1) % len(sortKeys)
		a.group = false
		a.rebuild()
	case "d":
		a.devOnly = !a.devOnly
		a.rebuild()
	case "u":
		a.showUDP = !a.showUDP
		a.rebuild()
	case "t":
		a.opts.Group = !a.opts.Group
		if a.opts.Group {
			a.setFlash("tree-kill on: signals go to the whole process group", false)
		} else {
			a.setFlash("tree-kill off: only the listening process is signalled", false)
		}
	case "r":
		a.scanAsync()
	case "y":
		if len(a.view) > 0 {
			b, _ := json.MarshalIndent(a.view[a.cur], "", "  ")
			a.copy(string(b))
			a.setFlash(fmt.Sprintf("copied JSON for :%d (needs OSC 52 terminal support)", a.view[a.cur].Port), false)
		}
	case "Y":
		a.copy(core.Table(a.view))
		a.setFlash(fmt.Sprintf("copied table of %d listeners", len(a.view)), false)
	case " ":
		if len(a.view) > 0 {
			key := a.view[a.cur].Key()
			if a.marks[key] {
				delete(a.marks, key)
			} else {
				a.marks[key] = true
			}
			a.move(1)
		}
	case "M":
		if len(a.view) > 0 {
			g := a.view[a.cur].Group()
			for _, l := range a.view {
				if l.Group() == g {
					a.marks[l.Key()] = true
				}
			}
		}
	case "R":
		a.ask("restart", false)
	case "D":
		a.ask("docker", false)
	case "U":
		a.undo()
	case "e":
		a.opts.Escalate = !a.opts.Escalate
		if a.opts.Escalate {
			a.setFlash("escalate on: SIGKILL is sent if SIGTERM is ignored for 2s", false)
		} else {
			a.setFlash("escalate off: SIGTERM only", false)
		}
	case "p":
		a.probe()
	case "o":
		a.open(false)
	case "C":
		a.open(true)
	case "w":
		a.showWhy()
	case "v":
		a.showEvents()
	case "?":
		a.overlay, a.mode = helpLines, modeHelp
	}
	return false
}

func (a *app) filterKey(k string) bool {
	switch k {
	case "enter":
		a.mode = modeNormal
	case "esc", "ctrl-c":
		a.input, a.filter, a.mode = "", "", modeNormal
		a.rebuild()
	case "ctrl-u":
		a.input, a.filter = "", ""
		a.rebuild()
	case "backspace":
		if r := []rune(a.input); len(r) > 0 {
			a.input = string(r[:len(r)-1])
		}
		a.filter = a.input
		a.rebuild()
	case "up":
		a.move(-1)
	case "down":
		a.move(1)
	default:
		if utf8.RuneCountInString(k) == 1 && k >= " " {
			a.input += k
			a.filter = a.input
			a.rebuild()
		}
	}
	return false
}

func (a *app) copy(text string) {
	a.write("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07")
}

// ---- drawing

func clip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) > w {
		if w == 1 {
			return "…"
		}
		return string(r[:w-1]) + "…"
	}
	return s + strings.Repeat(" ", w-len(r))
}

func (a *app) line(segs []seg, sel bool, w int) string {
	var b strings.Builder
	bg := ""
	if sel {
		bg = a.th.selBg
	}
	used := 0
	for _, s := range segs {
		t := clip(s.text, w-used)
		b.WriteString(bg + s.color + t + reset)
		used += utf8.RuneCountInString(t)
		if used >= w {
			break
		}
	}
	if sel && used < w {
		b.WriteString(bg + strings.Repeat(" ", w-used) + reset)
	}
	return b.String()
}

func (a *app) cells(v, c [8]string) []seg {
	w := a.w - 1
	whereW := 24
	if w < 90 {
		whereW = 14
	}
	if w < 76 {
		whereW = 0
	}
	cmdW := w - (2 + 7 + 5 + 8 + 16 + 10 + 8 + whereW)
	if cmdW < 8 {
		cmdW = 0
	}
	segs := []seg{{"  ", ""}}
	for i, wd := range []int{7, 5, 8, 16, 10, 8, whereW, cmdW} {
		if wd > 0 {
			segs = append(segs, seg{fit(v[i], wd-1) + " ", c[i]})
		}
	}
	return segs
}

func (a *app) rowSegs(l core.Listener, sel bool) []seg {
	pid := "?"
	if l.PID > 0 {
		pid = strconv.Itoa(l.PID)
	}
	var c [8]string
	for i := range c {
		c[i] = a.th.dim
	}
	c[0], c[3], c[6] = "", "", a.th.accent
	if l.Dev {
		c[0] = a.th.dev
	}
	if l.Protected != "" {
		c[3] = a.th.dim
	}
	if l.Container != "" {
		c[6] = a.th.ok
	}
	segs := a.cells([8]string{strconv.Itoa(l.Port), l.Proto, pid, l.Name, l.User, l.Uptime(), l.Where(), core.Clean(l.Cmdline, 0)}, c)
	switch {
	case sel && a.marks[l.Key()]:
		segs[0] = seg{"▌+", a.th.warn}
	case sel:
		segs[0] = seg{"▌ ", a.th.accent}
	case a.marks[l.Key()]:
		segs[0] = seg{"+ ", a.th.warn}
	}
	return segs
}

func (a *app) listLines() []rowLine {
	counts := map[string]int{}
	for _, l := range a.view {
		counts[l.Group()]++
	}
	var out []rowLine
	last := "\x00"
	for i, l := range a.view {
		if a.group && l.Group() != last {
			last = l.Group()
			out = append(out, rowLine{[]seg{{fmt.Sprintf("▾ %s (%d)", last, counts[last]), a.th.head}}, -1})
		}
		out = append(out, rowLine{a.rowSegs(l, i == a.cur), i})
	}
	return out
}

func (a *app) tree(l core.Listener) string {
	if a.treePID != l.PID {
		anc := core.Ancestors(l.PID)
		var names []string
		for i := len(anc) - 1; i >= 0; i-- {
			names = append(names, anc[i].Name)
		}
		names = append(names, l.Name)
		a.treePID, a.treeStr = l.PID, strings.Join(names, " → ")
	}
	return a.treeStr
}

func (a *app) draw() {
	if a.w < 50 || a.h < 11 {
		a.write("\x1b[2J\x1b[Hportkill: terminal too small")
		return
	}
	w, listH := a.w-1, a.h-8
	rows := make([]string, 0, a.h)

	hdr := []seg{
		{" portkill ", a.th.head},
		{fmt.Sprintf(" %d of %d ", len(a.view), len(a.all)), a.th.dim},
	}
	tags := []string{"sort:" + sortKeys[a.sortIdx]}
	if a.group {
		tags = append(tags, "grouped")
	}
	if a.devOnly {
		tags = append(tags, "dev-only")
	}
	if !a.showUDP {
		tags = append(tags, "tcp-only")
	}
	if len(a.marks) > 0 {
		tags = append(tags, fmt.Sprintf("%d marked", len(a.marks)))
	}
	if a.opts.Escalate {
		tags = append(tags, "escalate")
	}
	hdr = append(hdr, seg{" " + strings.Join(tags, " ") + " ", a.th.dim})
	if a.opts.Group {
		hdr = append(hdr, seg{" tree-kill ", a.th.warn})
	}
	if a.mode == modeFilter {
		hdr = append(hdr, seg{" /" + a.input + "█", a.th.accent})
	} else if a.filter != "" {
		hdr = append(hdr, seg{" /" + a.filter, a.th.accent})
	}
	rows = append(rows, a.line(hdr, false, w))

	var heads, hc [8]string
	heads = [8]string{"PORT", "PROTO", "PID", "PROCESS", "USER", "UP", "WHERE", "COMMAND"}
	for i := range hc {
		hc[i] = a.th.head
	}
	rows = append(rows, a.line(a.cells(heads, hc), false, w))

	lines := a.listLines()
	sel := 0
	for i, ln := range lines {
		if ln.idx == a.cur {
			sel = i
			break
		}
	}
	if sel < a.top {
		a.top = sel
	}
	if sel >= a.top+listH {
		a.top = sel - listH + 1
	}
	if a.cur == 0 || a.top < 0 {
		a.top = 0
	}
	for i := 0; i < listH; i++ {
		j := a.top + i
		switch {
		case a.mode == modeHelp:
			t := ""
			if i < len(a.overlay) {
				t = a.overlay[i]
			}
			rows = append(rows, a.line([]seg{{t, ""}}, false, w))
		case j < len(lines):
			rows = append(rows, a.line(lines[j].segs, lines[j].idx == a.cur, w))
		case len(lines) == 0 && i == 1:
			text := "  Nothing is listening."
			if a.filter != "" || a.devOnly {
				text = "  No listeners match. Press esc to clear the filter."
			}
			rows = append(rows, a.line([]seg{{text, a.th.dim}}, false, w))
		default:
			rows = append(rows, "")
		}
	}

	rows = append(rows, a.line([]seg{{strings.Repeat("─", w), a.th.dim}}, false, w))
	d1, d2, d3, d4 := a.detail()
	rows = append(rows, a.line(d1, false, w), a.line(d2, false, w), a.line(d3, false, w), a.line(d4, false, w))
	rows = append(rows, a.line(a.footer(), false, w))

	var b strings.Builder
	for i, r := range rows {
		fmt.Fprintf(&b, "\x1b[%d;1H%s\x1b[K", i+1, r)
	}
	a.write(b.String())
}
