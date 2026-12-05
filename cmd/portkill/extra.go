package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"portkill/internal/core"
	"portkill/internal/daemon"
)

func splitArgs(args []string) (flags, pos []string) {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			pos = append(pos, a)
		}
	}
	return
}

func portArg(args []string) (int, bool) {
	if len(args) != 1 {
		return 0, false
	}
	p, err := strconv.Atoi(args[0])
	return p, err == nil && p > 0 && p < 65536
}

// reportFree prints that a port is free, or who holds it on the Windows side under WSL.
func reportFree(port int) int {
	if name, pid := core.WindowsOwner(port); name != "" {
		fmt.Printf("port %d is free inside Linux, but Windows holds it: %s (pid %s)\n", port, name, pid)
		fmt.Printf("  stop it from WSL with: taskkill.exe /PID %s /F\n", pid)
		return 4
	}
	fmt.Printf("port %d is free\n", port)
	return 0
}

func repoConfig() *core.RepoConfig {
	cwd, _ := os.Getwd()
	rc, _ := core.FindRepoConfig(cwd)
	return rc
}

func cmdWhy(args []string) int {
	port, ok := portArg(args)
	if !ok {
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
	repoConfig().Annotate(ls)
	for _, l := range uniquePIDs(ls) {
		printCard(l)
		fmt.Println()
		for _, ln := range core.Why(l) {
			fmt.Println("  " + ln)
		}
	}
	return 0
}

func cmdRestart(args []string) int {
	flags, pos := splitArgs(args)
	fs := flag.NewFlagSet("restart", flag.ContinueOnError)
	yes := fs.Bool("y", false, "do not ask")
	force := fs.Bool("f", false, "SIGKILL")
	unsafe := fs.Bool("unsafe", false, "allow protected processes")
	port, ok := portArg(pos)
	if fs.Parse(flags) != nil || !ok {
		usage()
		return 2
	}
	ls, err := scanPort(port)
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	if len(ls) == 0 {
		fmt.Printf("port %d is free: nothing to restart. Try `portkill undo` to relaunch the last thing you killed.\n", port)
		return 1
	}
	opts := core.KillOpts{Force: *force, Unsafe: *unsafe, Escalate: !*force, Grace: 3 * time.Second}
	in := bufio.NewReader(os.Stdin)
	l := uniquePIDs(ls)[0]
	printCard(l)
	if err := core.Precheck(l, opts); err != nil {
		fmt.Fprintln(os.Stderr, paint("31", "  "+err.Error()))
		return 3
	}
	argv, cwd, _ := core.LaunchCommand(l)
	fmt.Printf("  will relaunch: %s  (in %s)\n", core.Clean(strings.Join(argv, " "), 100), cwd)
	fmt.Println("  note: environment variables from the original process are not preserved")
	if !*yes {
		fmt.Print("  Restart? [y/N] ")
		ans, _ := in.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" {
			fmt.Println("  skipped")
			return 0
		}
	}
	rr, err := core.Restart(l, opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, paint("31", "  "+err.Error()))
		return 1
	}
	fmt.Println(paint("32", fmt.Sprintf("  restarted as pid %d, log: %s", rr.PID, rr.Log)))
	return 0
}

func cmdUndo() int {
	e, pid, logPath, err := core.Undo()
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	fmt.Printf("relaunched %s (was :%d) as pid %d\n  command: %s\n  log: %s\n",
		e.Name, e.Port, pid, core.Clean(strings.Join(e.Argv, " "), 100), logPath)
	return 0
}

func cmdFree(args []string) int {
	start := 3000
	if len(args) == 1 {
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 1 || n > 65535 {
			usage()
			return 2
		}
		start = n
	}
	p, err := core.FreePort(start)
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	fmt.Println(p)
	return 0
}

// ---- run: wrapper that spots "address already in use" and offers a fix

var busyRes = []*regexp.Regexp{
	regexp.MustCompile(`EADDRINUSE[^\n]*?:(\d{2,5})\b`),
	regexp.MustCompile(`:(\d{2,5}): bind: address already in use`),
	regexp.MustCompile(`(?i)port (\d{2,5}) (?:is )?(?:already )?in use`),
	regexp.MustCompile(`(?i)address already in use[^\n]*?\b(\d{3,5})\b`),
}
var busyWords = regexp.MustCompile(`(?i)EADDRINUSE|address already in use|port \d+ is (?:already )?in use`)

func findBusyPort(out string, fallback int) int {
	if !busyWords.MatchString(out) {
		return 0
	}
	for _, re := range busyRes {
		if m := re.FindStringSubmatch(out); m != nil {
			if p, err := strconv.Atoi(m[1]); err == nil && p > 0 && p < 65536 {
				return p
			}
		}
	}
	return fallback
}

type tailBuf struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 16384 {
		t.b = t.b[len(t.b)-16384:]
	}
	return len(p), nil
}

func (t *tailBuf) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

func cmdRun(args []string) int {
	var before, cmdArgs []string
	for i, a := range args {
		if a == "--" {
			before, cmdArgs = args[:i], args[i+1:]
			break
		}
	}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	free := fs.Bool("free", false, "pick a free port, pass it as $PORT and {port}")
	start := fs.Int("start", 3000, "first port to try with --free")
	name := fs.String("name", "", "use the port reserved for this name in .portkill.toml")
	noCatch := fs.Bool("no-catch", false, "do not watch output for 'address already in use'")
	if err := fs.Parse(before); err != nil || len(cmdArgs) == 0 {
		fmt.Fprintln(os.Stderr, "usage: portkill run [--free] [--start N] [--name svc] [--no-catch] -- command args...")
		return 2
	}
	port := 0
	switch {
	case *name != "":
		rc := repoConfig()
		if rc == nil || rc.Ports[*name] == 0 {
			fmt.Fprintf(os.Stderr, "no port named %q in .portkill.toml\n", *name)
			return 2
		}
		port = rc.Ports[*name]
	case *free:
		p, err := core.FreePort(*start)
		if err != nil {
			fmt.Fprintln(os.Stderr, "portkill:", err)
			return 1
		}
		port = p
	}
	argv := append([]string{}, cmdArgs...)
	if port != 0 {
		fmt.Fprintf(os.Stderr, "portkill: using port %d (PORT=%d, {port} is replaced)\n", port, port)
		for i := range argv {
			argv[i] = strings.ReplaceAll(argv[i], "{port}", strconv.Itoa(port))
		}
	}
	signal.Ignore(os.Interrupt) // Ctrl-C reaches the child directly; we decide what to do afterwards
	in := bufio.NewReader(os.Stdin)
	for attempt := 0; ; attempt++ {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin = os.Stdin
		if port != 0 {
			cmd.Env = append(os.Environ(), "PORT="+strconv.Itoa(port))
		}
		tb := &tailBuf{}
		if *noCatch {
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		} else {
			w := io.MultiWriter(os.Stdout, tb)
			cmd.Stdout, cmd.Stderr = w, w
		}
		err := cmd.Run()
		if err == nil {
			return 0
		}
		ee, isExit := err.(*exec.ExitError)
		if !isExit {
			fmt.Fprintln(os.Stderr, "portkill:", err)
			return 127
		}
		code := ee.ExitCode()
		if code < 0 {
			code = 130
		}
		if *noCatch || attempt >= 2 {
			return code
		}
		busy := findBusyPort(tb.String(), port)
		if busy == 0 {
			return code
		}
		owners := func() []core.Listener { ls, _ := scanPort(busy); return uniquePIDs(ls) }()
		if len(owners) == 0 {
			return code
		}
		l := owners[0]
		fmt.Fprintf(os.Stderr, "\nportkill: :%d is already in use.\n", busy)
		printCard(l)
		opts := core.KillOpts{Escalate: true, Grace: 3 * time.Second}
		if perr := core.Precheck(l, opts); perr != nil {
			fmt.Fprintln(os.Stderr, "  "+perr.Error())
			return code
		}
		fmt.Printf("  Stop %s (pid %d) and retry? [y/N] ", l.Name, l.PID)
		ans, _ := in.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" {
			return code
		}
		if _, kerr := core.Kill(l, opts); kerr != nil {
			fmt.Fprintln(os.Stderr, "  "+kerr.Error())
			return code
		}
		fmt.Println("  stopped, retrying...")
	}
}

// ---- probe / open

func firstOwner(args []string) (core.Listener, int) {
	port, ok := portArg(args)
	if !ok {
		usage()
		return core.Listener{}, 2
	}
	ls, err := scanPort(port)
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return core.Listener{}, 1
	}
	for _, l := range ls {
		if l.Proto == "tcp" {
			return l, 0
		}
	}
	fmt.Printf("nothing is listening on TCP port %d\n", port)
	return core.Listener{}, 1
}

func cmdProbe(args []string) int {
	l, code := firstOwner(args)
	if code != 0 {
		return code
	}
	r := core.Probe(l)
	fmt.Printf(":%d %s\n", l.Port, r.String())
	if r.Err != "" {
		return 1
	}
	return 0
}

func cmdOpen(args []string) int {
	l, code := firstOwner(args)
	if code != 0 {
		return code
	}
	if err := core.OpenURL(core.URL(l)); err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	fmt.Println("opened", core.URL(l))
	return 0
}

// ---- per-repo reservations

func cmdCheck() int {
	rc := repoConfig()
	if rc == nil {
		fmt.Fprintln(os.Stderr, "no .portkill.toml in this directory or its parents")
		return 2
	}
	ls, err := core.Scan()
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	rc.Annotate(ls)
	byPort := map[int]core.Listener{}
	for _, l := range ls {
		if _, seen := byPort[l.Port]; !seen {
			byPort[l.Port] = l
		}
	}
	code := 0
	for _, name := range rc.Order {
		port := rc.Ports[name]
		l, held := byPort[port]
		switch {
		case !held:
			fmt.Printf("%-12s :%-5d %s\n", name, port, paint("32", "free"))
		case l.Squatter:
			fmt.Printf("%-12s :%-5d %s\n", name, port, paint("31", fmt.Sprintf("held by %s (pid %d) from %s. Free it: portkill %d", l.Name, l.PID, l.Cwd, port)))
			code = 1
		default:
			fmt.Printf("%-12s :%-5d %s\n", name, port, paint("36", fmt.Sprintf("running here (%s, pid %d)", l.Name, l.PID)))
		}
	}
	return code
}

func cmdUp(args []string) int {
	rc := repoConfig()
	if rc == nil {
		fmt.Fprintln(os.Stderr, "no .portkill.toml in this directory or its parents")
		return 2
	}
	names := args
	if len(names) == 0 {
		names = rc.Order
	}
	ls, err := core.Scan()
	if err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	rc.Annotate(ls)
	code := 0
	for _, name := range names {
		port, command := rc.Ports[name], rc.Cmds[name]
		if port == 0 || command == "" {
			fmt.Fprintf(os.Stderr, "%s: needs both a [ports] and a [cmd] entry\n", name)
			code = 2
			continue
		}
		var owner *core.Listener
		for i := range ls {
			if ls[i].Port == port {
				owner = &ls[i]
				break
			}
		}
		if owner != nil {
			if owner.Squatter || owner.Cwd == "" {
				fmt.Printf("%s: :%d is held by %s (pid %d). Run `portkill %d` to free it\n", name, port, owner.Name, owner.PID, port)
				code = 1
			} else {
				fmt.Printf("%s: already running on :%d (pid %d)\n", name, port, owner.PID)
			}
			continue
		}
		pid, logPath, serr := core.Start([]string{"sh", "-c", command}, rc.Dir, []string{"PORT=" + strconv.Itoa(port)}, "up-"+name+".log")
		if serr != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", name, serr)
			code = 1
			continue
		}
		fmt.Printf("%s: started on :%d (pid %d), log: %s\n", name, port, pid, logPath)
	}
	return code
}

// ---- events, daemon, completion

func cmdEvents() int {
	evs := core.RecentEvents(40)
	if len(evs) == 0 {
		fmt.Println("no events recorded yet (run `portkill daemon` to record them)")
		return 0
	}
	for _, e := range evs {
		fmt.Printf("%s  %s\n", e.Time.Format("2006-01-02 15:04:05"), e.String())
	}
	return 0
}

func cmdDaemon(args []string) int {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	sock := fs.String("socket", "", "Unix socket path (default $XDG_RUNTIME_DIR/portkill.sock)")
	notify := fs.Bool("notify", false, "desktop notifications")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := daemon.Run(*sock, *notify); err != nil {
		fmt.Fprintln(os.Stderr, "portkill:", err)
		return 1
	}
	return 0
}

const allCommands = "tui ls who why kill restart undo free run probe open check up watch web events daemon history completion help version"

func cmdCompletion(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: portkill completion bash|zsh|fish")
		return 2
	}
	switch args[0] {
	case "bash":
		fmt.Printf("_portkill() { local cur=${COMP_WORDS[COMP_CWORD]}; if [ $COMP_CWORD -eq 1 ]; then COMPREPLY=( $(compgen -W \"%s\" -- \"$cur\") ); fi; }\ncomplete -F _portkill portkill\n", allCommands)
	case "zsh":
		fmt.Printf("#compdef portkill\n_arguments '1: :(%s)'\n", allCommands)
	case "fish":
		fmt.Printf("complete -c portkill -f -n '__fish_use_subcommand' -a '%s'\n", allCommands)
	default:
		fmt.Fprintln(os.Stderr, "unknown shell:", args[0])
		return 2
	}
	return 0
}
