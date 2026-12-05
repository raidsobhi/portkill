package core

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func cacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "portkill")
}

func tilde(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

// ---- how was this started? (restart + undo)

var shellNames = map[string]bool{
	"bash": true, "zsh": true, "sh": true, "fish": true, "dash": true, "ksh": true,
	"tcsh": true, "csh": true, "nu": true, "su": true,
}
var boundaryNames = map[string]bool{"login": true, "sshd": true, "systemd": true, "launchd": true, "init": true}

func isShellOrTerminal(name string) bool {
	n := strings.ToLower(strings.TrimPrefix(name, "-"))
	if shellNames[n] {
		return true
	}
	for _, p := range []string{"tmux", "screen", "gnome-terminal", "konsole", "alacritty", "kitty", "wezterm", "iterm", "terminal", "xterm", "ptyxis", "code"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// LaunchCommand works out the command most likely to have started l. Dev
// servers are often children (next-server under `npm run dev`), so it prefers
// the highest ancestor below your shell that runs in the same directory.
// viaParent reports that the command belongs to an ancestor, so restarting
// must stop the whole process group.
func LaunchCommand(l Listener) (argv []string, cwd string, viaParent bool) {
	argv, cwd = l.Argv, l.Cwd
	if len(argv) == 0 {
		argv = strings.Fields(l.Cmdline)
	}
	if l.Cwd == "" || l.PID <= 0 {
		return
	}
	for _, p := range Ancestors(l.PID) {
		if p.PID <= 1 || isShellOrTerminal(p.Name) || boundaryNames[strings.ToLower(p.Name)] {
			break
		}
		if len(p.Argv) > 0 && procCwd(p.PID) == l.Cwd {
			argv, viaParent = p.Argv, true
		}
	}
	return
}

// Start launches argv detached (own session), logging to the cache directory.
// Environment variables are not preserved from the original process.
func Start(argv []string, cwd string, env []string, logName string) (pid int, logPath string, err error) {
	if len(argv) == 0 {
		return 0, "", errors.New("no command recorded")
	}
	logPath = filepath.Join(cacheDir(), logName)
	if err = os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return 0, "", err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Stdout, cmd.Stderr = f, f
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return 0, "", err
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, logPath, nil
}

type RestartResult struct {
	Kill KillResult
	PID  int
	Log  string
	Argv []string
}

// Restart stops l, waits for its port to free up, and launches it again.
func Restart(l Listener, o KillOpts) (RestartResult, error) {
	var rr RestartResult
	argv, cwd, viaParent := LaunchCommand(l)
	if len(argv) == 0 {
		return rr, errors.New("cannot tell how this process was started")
	}
	if viaParent {
		o.Group = true
	}
	res, err := Kill(l, o)
	rr.Kill = res
	if err != nil {
		return rr, err
	}
	if !res.Exited {
		return rr, fmt.Errorf("%s did not exit, so it was not restarted (try force kill)", l.Name)
	}
	if l.Proto == "tcp" {
		for deadline := time.Now().Add(5 * time.Second); !portFree(l.Port) && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	pid, logPath, err := Start(argv, cwd, nil, fmt.Sprintf("restart-%d.log", l.Port))
	if err != nil {
		return rr, fmt.Errorf("stopped, but could not restart: %v", err)
	}
	rr.PID, rr.Log, rr.Argv = pid, logPath, argv
	return rr, nil
}

// Undo relaunches the most recently killed process that has a recorded command.
func Undo() (HistoryEntry, int, string, error) {
	for _, e := range RecentHistory(100) {
		if len(e.Argv) == 0 {
			continue
		}
		pid, logPath, err := Start(e.Argv, e.Cwd, nil, fmt.Sprintf("restart-%d.log", e.Port))
		return e, pid, logPath, err
	}
	return HistoryEntry{}, 0, "", errors.New("nothing to undo: no recorded kill has a launch command")
}

// ---- free ports

func portFree(port int) bool {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// FreePort returns the first bindable TCP port >= start.
func FreePort(start int) (int, error) {
	if start < 1 {
		start = 3000
	}
	for p := start; p <= 65535 && p < start+2000; p++ {
		if portFree(p) {
			return p, nil
		}
	}
	return 0, errors.New("no free port found")
}

// ---- reachability probe and browser

type ProbeResult struct {
	Status  int
	Title   string
	Server  string
	Latency time.Duration
	Err     string
}

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func probeHost(l Listener) string {
	a := strings.Split(l.Addr, ",")[0]
	switch {
	case a == "" || a == "*":
		return "127.0.0.1"
	case strings.Contains(a, ":"):
		return "[" + a + "]"
	}
	return a
}

// Probe sends one GET / to a TCP listener and reports what answered.
func Probe(l Listener) ProbeResult {
	c := &http.Client{
		Timeout:       1500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	t0 := time.Now()
	resp, err := c.Get("http://" + probeHost(l) + ":" + strconv.Itoa(l.Port) + "/")
	if err != nil {
		return ProbeResult{Err: "no HTTP answer (not an HTTP service, or hung): " + Clean(err.Error(), 70)}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	r := ProbeResult{Status: resp.StatusCode, Server: resp.Header.Get("Server"), Latency: time.Since(t0)}
	if m := titleRe.FindSubmatch(body); m != nil {
		r.Title = strings.Join(strings.Fields(string(m[1])), " ")
	}
	return r
}

func (r ProbeResult) String() string {
	if r.Err != "" {
		return r.Err
	}
	s := fmt.Sprintf("HTTP %d in %dms", r.Status, r.Latency.Milliseconds())
	if r.Title != "" {
		s += fmt.Sprintf(", title %q", Clean(r.Title, 50))
	}
	if r.Server != "" {
		s += ", server " + r.Server
	}
	return s
}

func URL(l Listener) string { return "http://localhost:" + strconv.Itoa(l.Port) }

func OpenURL(u string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	c := exec.Command(name, u)
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}

// ---- containers

func containerStopHint(l Listener) string {
	rt := containerRuntime()
	if rt == "" {
		rt = "docker"
	}
	if p := strings.SplitN(l.Compose, "/", 2); len(p) == 2 {
		return fmt.Sprintf("%s compose -p %s stop %s", rt, p[0], p[1])
	}
	return fmt.Sprintf("%s stop %s", rt, l.Container)
}

// StopContainer stops the container that publishes l's port.
func StopContainer(l Listener) error {
	rt := containerRuntime()
	if rt == "" {
		return errors.New("docker or podman not found")
	}
	out, err := exec.Command(rt, "stop", l.Container).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s stop failed: %s", rt, Clean(strings.TrimSpace(string(out)), 120))
	}
	return nil
}

// ---- "why is this port busy?"

// Why explains who holds a port, how it was probably started, and what to do.
func Why(l Listener) []string {
	var out []string
	add := func(f string, a ...interface{}) { out = append(out, fmt.Sprintf(f, a...)) }
	if l.PID == 0 {
		add("The owner of %s :%d is hidden from this user. Run portkill with sudo to see it.", l.Proto, l.Port)
		return out
	}
	add("%s (pid %d, user %s) has held %s :%d for %s.", l.Name, l.PID, l.User, l.Proto, l.Port, l.Uptime())
	chain := Ancestors(l.PID)
	names := []string{}
	for i := len(chain) - 1; i >= 0; i-- {
		names = append(names, chain[i].Name)
	}
	add("Process chain: %s", strings.Join(append(names, l.Name), " → "))
	fromShell := false
	for _, p := range chain {
		if isShellOrTerminal(p.Name) {
			fromShell = true
			break
		}
	}
	unit := cgroupUnit(l.PID)
	argv, cwd, _ := LaunchCommand(l)
	switch {
	case l.Container != "":
		add("It is a published container port (%s, image %s).", l.Container, l.Image)
	case unit != "" && !fromShell:
		add("It is managed by systemd unit %s, so it may restart itself after a kill.", unit)
	case fromShell:
		add("It was started from a terminal shell.")
	default:
		add("It was not started from a terminal I can see (a service, an IDE or a detached job).")
	}
	if len(argv) > 0 {
		add("Likely launch command: %s", Clean(strings.Join(argv, " "), 110))
	}
	if cwd != "" {
		add("Working directory: %s", tilde(cwd))
	}
	if l.Framework != "" {
		s := "Looks like " + l.Framework
		if l.Project != "" {
			s += " in project " + l.Project
		}
		add("%s.", s)
	}
	if l.Reserved != "" {
		if l.Squatter {
			add("This repo reserves :%d for %q, but a process from outside the repo holds it.", l.Port, l.Reserved)
		} else {
			add("This repo reserves :%d for %q, and this is it.", l.Port, l.Reserved)
		}
	}
	add("")
	add("What you can do:")
	switch {
	case l.Container != "":
		add("  %s", containerStopHint(l))
	case l.Protected != "":
		add("  portkill refuses to stop it by default (%s).", l.Protected)
	default:
		add("  portkill %d             stop it (SIGTERM)", l.Port)
		if len(argv) > 0 {
			add("  portkill restart %d     stop it and start it again", l.Port)
		}
		if unit != "" && !fromShell {
			add("  systemctl stop %s   (add --user for user services)", unit)
		}
	}
	if next, err := FreePort(l.Port + 1); err == nil {
		add("  Or run your app on :%d instead (PORT=%d).", next, next)
	}
	return out
}

// ---- events (taken / freed), flap detection

type Event struct {
	Time  time.Time `json:"time"`
	Kind  string    `json:"kind"` // "taken" or "freed"
	Port  int       `json:"port"`
	Proto string    `json:"proto"`
	Name  string    `json:"name"`
	PID   int       `json:"pid,omitempty"`
}

func (e Event) Short() string {
	if e.Kind == "taken" {
		return fmt.Sprintf("+:%d %s", e.Port, e.Name)
	}
	return fmt.Sprintf("-:%d freed", e.Port)
}

func (e Event) String() string {
	if e.Kind == "taken" {
		return fmt.Sprintf("+ :%d/%s taken by %s (pid %d)", e.Port, e.Proto, e.Name, e.PID)
	}
	return fmt.Sprintf("- :%d/%s freed (was %s)", e.Port, e.Proto, e.Name)
}

// Snapshot indexes listeners by "proto/port" for Diff.
func Snapshot(ls []Listener) map[string]Listener {
	m := make(map[string]Listener, len(ls))
	for _, l := range ls {
		m[l.Proto+"/"+strconv.Itoa(l.Port)] = l
	}
	return m
}

// Diff reports ports taken or freed between two snapshots, ordered by port.
func Diff(prev, cur map[string]Listener, now time.Time) []Event {
	var out []Event
	for k, l := range cur {
		if _, ok := prev[k]; !ok {
			out = append(out, Event{now, "taken", l.Port, l.Proto, l.Name, l.PID})
		}
	}
	for k, l := range prev {
		if _, ok := cur[k]; !ok {
			out = append(out, Event{now, "freed", l.Port, l.Proto, l.Name, l.PID})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// FlapTracker counts how often each port was taken recently (crash loops).
type FlapTracker struct{ times map[int][]time.Time }

func NewFlapTracker() *FlapTracker { return &FlapTracker{times: map[int][]time.Time{}} }

// Add records a take at t and returns how many happened within window.
func (f *FlapTracker) Add(port int, t time.Time, window time.Duration) int {
	kept := []time.Time{t}
	for _, x := range f.times[port] {
		if t.Sub(x) <= window {
			kept = append(kept, x)
		}
	}
	f.times[port] = kept
	return len(kept)
}

func eventsPath() string { return filepath.Join(cacheDir(), "events.jsonl") }

func AppendEvent(e Event) {
	p := eventsPath()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if st, err := os.Stat(p); err == nil && st.Size() > 2<<20 {
		_ = os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	f.Write(append(b, '\n'))
}

// RecentEvents returns the last n recorded events, oldest first.
func RecentEvents(n int) []Event {
	f, err := os.Open(eventsPath())
	if err != nil {
		return nil
	}
	defer f.Close()
	var all []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			all = append(all, e)
		}
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all
}
