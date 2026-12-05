//go:build darwin

package core

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// macOS has no /proc, so we use lsof (socket -> pid) and ps (process details).
// Other users' processes only appear when run with sudo.
func scanPlatform() ([]Listener, error) {
	var raw []Listener
	cache := map[int]ProcInfo{}
	queries := [][]string{
		{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pPn"},
		{"-nP", "-iUDP", "-F", "pPn"},
	}
	for _, args := range queries {
		out, err := exec.Command("lsof", args...).Output()
		if err != nil && errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("lsof not found")
		}
		var pid int
		var proto string
		for _, ln := range strings.Split(string(out), "\n") {
			if len(ln) < 2 {
				continue
			}
			v := ln[1:]
			switch ln[0] {
			case 'p':
				pid, _ = strconv.Atoi(v)
			case 'P':
				proto = strings.ToLower(v)
			case 'n':
				if strings.Contains(v, "->") {
					continue
				}
				i := strings.LastIndexByte(v, ':')
				if i < 0 {
					continue
				}
				port, perr := strconv.Atoi(v[i+1:])
				if perr != nil || port == 0 {
					continue
				}
				l := Listener{Proto: proto, Addr: strings.Trim(v[:i], "[]"), Port: port, PID: pid}
				p, ok := cache[pid]
				if !ok {
					p, _ = readProc(pid)
					p.Cwd = cwdOf(pid)
					cache[pid] = p
				}
				if p.PID != 0 {
					fill(&l, p)
				} else {
					l.Name, l.Cmdline = "(unknown)", "owner hidden: run with sudo"
				}
				raw = append(raw, l)
			}
		}
	}
	return raw, nil
}

func cwdOf(pid int) string {
	b, err := exec.Command("lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn").Output()
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(ln, "n") {
			return ln[1:]
		}
	}
	return ""
}

func readProc(pid int) (ProcInfo, error) {
	out, err := exec.Command("ps", "-o", "user=,ppid=,rss=,lstart=,args=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ProcInfo{}, err
	}
	f := strings.Fields(string(out))
	if len(f) < 9 {
		return ProcInfo{}, errors.New("process not found")
	}
	p := ProcInfo{PID: pid, User: f[0]}
	p.PPID, _ = strconv.Atoi(f[1])
	p.Started, _ = time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(f[3:8], " "), time.Local)
	kb, _ := strconv.ParseUint(f[2], 10, 64)
	p.RSS = kb * 1024
	p.Argv = f[8:]
	p.Cmdline = strings.Join(f[8:], " ")
	p.Name = filepath.Base(f[8])
	return p, nil
}

func procCwd(pid int) string { return cwdOf(pid) }

func cgroupUnit(int) string { return "" }

func WindowsOwner(int) (string, string) { return "", "" }

// connCounts returns established TCP connections per local port.
func connCounts() map[int]int {
	res := map[int]int{}
	out, _ := exec.Command("lsof", "-nP", "-iTCP", "-sTCP:ESTABLISHED", "-F", "n").Output()
	for _, ln := range strings.Split(string(out), "\n") {
		if !strings.HasPrefix(ln, "n") || !strings.Contains(ln, "->") {
			continue
		}
		local := strings.SplitN(ln[1:], "->", 2)[0]
		if i := strings.LastIndexByte(local, ':'); i >= 0 {
			if port, err := strconv.Atoi(local[i+1:]); err == nil {
				res[port]++
			}
		}
	}
	return res
}
