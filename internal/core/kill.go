package core

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

type KillOpts struct {
	Force    bool          // SIGKILL instead of SIGTERM
	Group    bool          // signal the whole process group (dev servers spawn children)
	Unsafe   bool          // allow protected processes (never PID 1)
	Escalate bool          // send SIGKILL if SIGTERM is ignored for the grace period
	Grace    time.Duration // how long to wait for exit (default 2s)
}

type KillResult struct {
	Signal string
	Exited bool
}

// Precheck returns an error explaining why l must not be killed with o.
func Precheck(l Listener, o KillOpts) error {
	switch {
	case l.Container != "":
		return fmt.Errorf("port %d is published by container %q: run `%s`", l.Port, l.Container, containerStopHint(l))
	case l.PID == 0:
		return errors.New("owner unknown: run portkill with sudo to see and stop it")
	case l.PID == 1:
		return errors.New("refusing to kill PID 1")
	case l.Protected != "" && !o.Unsafe:
		return fmt.Errorf("refusing to kill %s (pid %d): %s", l.Name, l.PID, l.Protected)
	}
	return nil
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// Kill sends SIGTERM (or SIGKILL with Force) and waits for the process to exit.
// It re-reads the process start time first so a recycled PID is never signalled.
func Kill(l Listener, o KillOpts) (KillResult, error) {
	res := KillResult{Signal: "SIGTERM"}
	if err := Precheck(l, o); err != nil {
		return res, err
	}
	cur, err := readProc(l.PID)
	if err != nil {
		return res, fmt.Errorf("process %d is already gone", l.PID)
	}
	if !l.Started.IsZero() && !cur.Started.IsZero() {
		d := cur.Started.Sub(l.Started)
		if d < 0 {
			d = -d
		}
		if d > 2*time.Second {
			return res, fmt.Errorf("pid %d now belongs to a different process: refresh and retry", l.PID)
		}
	}
	sig := syscall.SIGTERM
	if o.Force {
		sig, res.Signal = syscall.SIGKILL, "SIGKILL"
	}
	target := l.PID
	if o.Group {
		if pg, err := syscall.Getpgid(l.PID); err == nil && pg > 1 && pg != syscall.Getpgrp() {
			target = -pg
		}
	}
	if err := syscall.Kill(target, sig); err != nil {
		switch err {
		case syscall.EPERM:
			return res, errors.New("permission denied (try sudo)")
		case syscall.ESRCH:
			res.Exited = true
			return res, nil
		}
		return res, err
	}
	argv, cwd, viaParent := LaunchCommand(l)
	record(HistoryEntry{Time: time.Now(), Proto: l.Proto, Port: l.Port, PID: l.PID, Name: l.Name, Cmdline: l.Cmdline, Signal: res.Signal, Argv: argv, Cwd: cwd, Group: viaParent})
	grace := o.Grace
	if grace == 0 {
		grace = 2 * time.Second
	}
	if waitExit(l.PID, grace) {
		res.Exited = true
		return res, nil
	}
	if o.Escalate && !o.Force {
		if err := syscall.Kill(target, syscall.SIGKILL); err == nil {
			res.Signal = "SIGTERM then SIGKILL"
			res.Exited = waitExit(l.PID, time.Second)
		}
	}
	return res, nil
}

func waitExit(pid int, d time.Duration) bool {
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if !alive(pid) {
			return true
		}
	}
	return !alive(pid)
}

// ---- history of kills (~/.cache/portkill/history.jsonl)

type HistoryEntry struct {
	Time    time.Time `json:"time"`
	Proto   string    `json:"proto"`
	Port    int       `json:"port"`
	PID     int       `json:"pid"`
	Name    string    `json:"name"`
	Cmdline string    `json:"cmdline"`
	Signal  string    `json:"signal"`
	Argv    []string  `json:"argv,omitempty"`
	Cwd     string    `json:"cwd,omitempty"`
	Group   bool      `json:"group,omitempty"`
}

func historyPath() string {
	d, err := os.UserCacheDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "portkill", "history.jsonl")
}

func record(e HistoryEntry) {
	p := historyPath()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	f.Write(append(b, '\n'))
}

// RecentHistory returns up to n most recent kills, newest first.
func RecentHistory(n int) []HistoryEntry {
	f, err := os.Open(historyPath())
	if err != nil {
		return nil
	}
	defer f.Close()
	var all []HistoryEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e HistoryEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			all = append(all, e)
		}
	}
	var out []HistoryEntry
	for i := len(all) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, all[i])
	}
	return out
}

// Notify shows a desktop notification when notify-send or osascript exists.
func Notify(title, body string) {
	if p, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command(p, title, body).Run()
	} else if p, err := exec.LookPath("osascript"); err == nil {
		_ = exec.Command(p, "-e", fmt.Sprintf("display notification %q with title %q", body, title)).Run()
	}
}
