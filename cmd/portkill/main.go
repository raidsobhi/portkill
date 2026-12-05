package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"portkill/internal/core"
	"portkill/internal/tui"
	"portkill/internal/web"
)

// Injected at build time from the git tag, or the commit for local builds.
var version = "dev"

const usageText = `portkill: see what owns a port, and stop it safely.

Find and stop
  portkill                      interactive TUI
  portkill 3000                 who owns :3000? ask, then stop it (SIGTERM)
  portkill 3000 -f -y           force kill (SIGKILL) without asking
  portkill 3000 --escalate      SIGTERM, then SIGKILL if it is ignored for 3s
  portkill 3000 --restart       stop it and start it again from its original command
  portkill 3000 --dry-run       show what would happen
  portkill who 3000             details only, never kills
  portkill why 3000             who started it, how, and what you can do
  portkill restart 3000         same as --restart
  portkill undo                 relaunch the last thing you killed
  portkill ls [query]           list listeners (--json --dev --tcp --udp --exposed)

Avoid the problem
  portkill free [start]         print the next free port
  portkill run [--free|--name svc] -- cmd...
                                run a command with $PORT/{port} set; on "address already
                                in use" show the owner and offer to stop it and retry
  portkill check                compare ports reserved in .portkill.toml with reality
  portkill up [name...]         start services from .portkill.toml on their ports

Inspect and watch
  portkill probe 3000           HTTP status and page title of what answers
  portkill open 3000            open http://localhost:3000
  portkill watch [port...]      print when ports are taken or freed (--notify)
  portkill events               recent recorded events (recorded by the daemon)
  portkill daemon [--socket p]  background watcher + read-only JSON API on a Unix socket
  portkill web [--addr a]       local web UI (default 127.0.0.1:7077)
  portkill history              recent kills
  portkill completion bash|zsh|fish

Kill flags:  -f force  -y no prompt  --tree process group  --unsafe allow protected processes
TUI flags:   --theme dark|light|mono|<custom>  --tree  --unsafe
Config:      .portkill.toml (per repo) and ~/.config/portkill/config.toml (protect list, theme)
`

func usage() { fmt.Fprint(os.Stderr, usageText) }

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 0 {
		return cmdTUI(nil)
	}
	cmd, rest := args[0], args[1:]
	if _, err := strconv.Atoi(cmd); err == nil {
		return cmdKill(args)
	}
	switch cmd {
	case "tui":
		return cmdTUI(rest)
	case "ls", "list":
		return cmdList(rest)
	case "who":
		return cmdWho(rest)
	case "kill", "k":
		return cmdKill(rest)
	case "watch":
		return cmdWatch(rest)
	case "web":
		return cmdWeb(rest)
	case "why":
		return cmdWhy(rest)
	case "restart":
		return cmdRestart(rest)
	case "undo":
		return cmdUndo()
	case "free":
		return cmdFree(rest)
	case "run":
		return cmdRun(rest)
	case "probe":
		return cmdProbe(rest)
	case "open":
		return cmdOpen(rest)
	case "check":
		return cmdCheck()
	case "up":
		return cmdUp(rest)
	case "events":
		return cmdEvents()
	case "daemon":
		return cmdDaemon(rest)
	case "completion":
		return cmdCompletion(rest)
	case "history":
		return cmdHistory()
	case "version", "-v", "--version":
		fmt.Println("portkill", version)
		return 0
	case "help", "-h", "--help":
		usage()
		return 0
	}
	fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
	usage()
	return 2
}

// ---- output helpers

var useColor = func() bool {
	st, err := os.Stdout.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == ""
}()

func paint(code, s string) string {
	if !useColor {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func printCard(l core.Listener) {
	pid := "?"
	if l.PID > 0 {
		pid = strconv.Itoa(l.PID)
	}
	fmt.Printf("%s  %s  pid %s", paint("1;33", fmt.Sprintf(":%d/%s", l.Port, l.Proto)), paint("1", l.Name), pid)
	if w := l.Where(); w != "" {
		fmt.Printf("  %s", paint("36", w))
	}
	fmt.Println()
	row := func(k, v string) {
		if v != "" {
			fmt.Printf("  %-8s %s\n", k, v)
		}
	}
	row("user", l.User)
	row("up", l.Uptime())
	row("bind", l.Addr)
	row("command", core.Clean(l.Cmdline, 0))
	row("cwd", l.Cwd)
	row("project", l.Project)
	if l.Container != "" {
		row("docker", fmt.Sprintf("%s (%s)", l.Container, l.Image))
	}
	if l.Protected != "" {
		row("status", paint("31", "protected: "+l.Protected))
	} else {
		row("status", paint("32", "ok to stop"))
	}
}

func scanPort(port int) ([]core.Listener, error) {
	ls, err := core.Scan()
	if err != nil {
		return nil, err
	}
	var out []core.Listener
	for _, l := range ls {
		if l.Port == port {
			out = append(out, l)
		}
	}
	return out, nil
}

// uniquePIDs keeps one listener per PID (a process often holds tcp and udp, v4 and v6).
func uniquePIDs(ls []core.Listener) []core.Listener {
	seen := map[int]bool{}
	var out []core.Listener
	for _, l := range ls {
		if l.PID != 0 && seen[l.PID] {
			continue
		}
		seen[l.PID] = true
		out = append(out, l)
	}
	return out
}

// ---- commands

func cmdTUI(args []string) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	unsafe := fs.Bool("unsafe", false, "allow killing protected processes")
	tree := fs.Bool("tree", false, "signal whole process groups")
	th := fs.String("theme", "", "dark | light | mono | a [theme.NAME] from config.toml")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	uc := core.LoadUserConfig()
	name := *th
	if name == "" {
		name = uc.Theme
	}
	if name == "" {
		name = "dark"
	}
	cfg := tui.Config{Unsafe: *unsafe, Tree: *tree, Theme: name, Sort: uc.Sort, Group: uc.Group, Custom: uc.Themes, Repo: repoConfig()}
	if err := tui.Run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	return 0
}

func cmdList(args []string) int {
	var flags, pos []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			pos = append(pos, a)
		}
	}
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	dev := fs.Bool("dev", false, "only common dev ports")
	tcp := fs.Bool("tcp", false, "TCP only")
	udp := fs.Bool("udp", false, "UDP only")
	exposed := fs.Bool("exposed", false, "only ports reachable from other machines")
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	ls, err := core.Scan()
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	q := strings.Join(pos, " ")
	out := []core.Listener{}
	for _, l := range ls {
		if (*dev && !l.Dev) || (*tcp && l.Proto != "tcp") || (*udp && l.Proto != "udp") || (*exposed && !l.Exposed) || !core.Match(l, q) {
			continue
		}
		out = append(out, l)
	}
	if *asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Print(core.Table(out))
	return 0
}

func cmdWho(args []string) int {
	if len(args) != 1 {
		usage()
		return 2
	}
	port, err := strconv.Atoi(args[0])
	if err != nil {
		usage()
		return 2
	}
	ls, err := scanPort(port)
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	if len(ls) == 0 {
		return reportFree(port)
	}
	for _, l := range ls {
		printCard(l)
	}
	return 0
}

func cmdKill(args []string) int {
	var flags, pos []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			pos = append(pos, a)
		}
	}
	fs := flag.NewFlagSet("kill", flag.ContinueOnError)
	force := fs.Bool("f", false, "SIGKILL")
	fs.BoolVar(force, "force", false, "SIGKILL")
	yes := fs.Bool("y", false, "do not ask")
	fs.BoolVar(yes, "yes", false, "do not ask")
	tree := fs.Bool("tree", false, "signal the process group")
	unsafe := fs.Bool("unsafe", false, "allow protected processes")
	escalate := fs.Bool("escalate", false, "SIGKILL if SIGTERM is ignored")
	dryRun := fs.Bool("dry-run", false, "show what would happen")
	restart := fs.Bool("restart", false, "stop, then start it again")
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	if len(pos) != 1 {
		usage()
		return 2
	}
	port, err := strconv.Atoi(pos[0])
	if err != nil || port < 1 || port > 65535 {
		fmt.Fprintf(os.Stderr, "%q is not a valid port\n", pos[0])
		return 2
	}
	ls, err := scanPort(port)
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	if len(ls) == 0 {
		return reportFree(port)
	}
	opts := core.KillOpts{Force: *force, Group: *tree, Unsafe: *unsafe, Escalate: *escalate, Grace: 3 * time.Second}
	in := bufio.NewReader(os.Stdin)
	code := 0
	for _, l := range uniquePIDs(ls) {
		printCard(l)
		if err := core.Precheck(l, opts); err != nil {
			fmt.Fprintln(os.Stderr, paint("31", "  "+err.Error()))
			code = 3
			continue
		}
		sig := "SIGTERM"
		if *force {
			sig = "SIGKILL"
		}
		if *dryRun {
			fmt.Printf("  dry run: would send %s to %s (pid %d), restart=%v, process group=%v\n", sig, l.Name, l.PID, *restart, *tree)
			continue
		}
		if !*yes {
			fmt.Printf("  Send %s to %s (pid %d)? [y/N] ", sig, l.Name, l.PID)
			ans, _ := in.ReadString('\n')
			if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" {
				fmt.Println("  skipped")
				continue
			}
		}
		if *restart {
			rr, rerr := core.Restart(l, opts)
			if rerr != nil {
				fmt.Fprintln(os.Stderr, paint("31", "  "+rerr.Error()))
				code = 1
				continue
			}
			fmt.Println(paint("32", fmt.Sprintf("  restarted as pid %d, log: %s", rr.PID, rr.Log)))
			continue
		}
		res, err := core.Kill(l, opts)
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, paint("31", "  "+err.Error()))
			code = 1
		case res.Exited:
			fmt.Println(paint("32", fmt.Sprintf("  %s sent, port %d is free", res.Signal, port)))
		default:
			fmt.Println(paint("33", "  still running after "+res.Signal+". Re-run with -f to force kill"))
			code = 1
		}
	}
	return code
}

func cmdWatch(args []string) int {
	var flags []string
	only := map[int]bool{}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else if p, err := strconv.Atoi(a); err == nil {
			only[p] = true
		}
	}
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	notify := fs.Bool("notify", false, "desktop notifications")
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	snapshot := func() (map[string]core.Listener, error) {
		ls, err := core.Scan()
		if err != nil {
			return nil, err
		}
		m := map[string]core.Listener{}
		for _, l := range ls {
			if len(only) == 0 || only[l.Port] {
				m[l.Proto+"/"+strconv.Itoa(l.Port)] = l
			}
		}
		return m, nil
	}
	prev, err := snapshot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	fmt.Printf("watching %d listeners (ctrl-c to stop)\n", len(prev))
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-sig:
			return 0
		case <-tick.C:
		}
		cur, err := snapshot()
		if err != nil {
			continue
		}
		var lines []string
		for k, l := range cur {
			if _, ok := prev[k]; !ok {
				lines = append(lines, paint("32", fmt.Sprintf("+ :%d/%s taken by %s (pid %d) %s", l.Port, l.Proto, l.Name, l.PID, l.Where())))
				if *notify {
					core.Notify("Port taken", fmt.Sprintf(":%d by %s", l.Port, l.Name))
				}
			}
		}
		for k, l := range prev {
			if _, ok := cur[k]; !ok {
				lines = append(lines, paint("33", fmt.Sprintf("- :%d/%s freed (was %s)", l.Port, l.Proto, l.Name)))
				if *notify {
					core.Notify("Port freed", fmt.Sprintf(":%d is free", l.Port))
				}
			}
		}
		sort.Strings(lines)
		for _, ln := range lines {
			fmt.Printf("%s  %s\n", time.Now().Format("15:04:05"), ln)
		}
		prev = cur
	}
}

func cmdWeb(args []string) int {
	fs := flag.NewFlagSet("web", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:7077", "listen address (loopback only)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := web.Serve(*addr); err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	return 0
}

func cmdHistory() int {
	h := core.RecentHistory(20)
	if len(h) == 0 {
		fmt.Println("no kills recorded yet")
		return 0
	}
	for _, e := range h {
		fmt.Printf("%s  :%d/%s  %s (pid %d)  %s\n", e.Time.Format("2006-01-02 15:04:05"), e.Port, e.Proto, e.Name, e.PID, e.Signal)
	}
	return 0
}
