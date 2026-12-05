//go:build linux

package core

import (
	"encoding/hex"
	"errors"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	btOnce sync.Once
	btime  time.Time
)

func bootTime() time.Time {
	btOnce.Do(func() {
		b, _ := os.ReadFile("/proc/stat")
		for _, ln := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(ln, "btime ") {
				n, _ := strconv.ParseInt(strings.TrimSpace(ln[6:]), 10, 64)
				btime = time.Unix(n, 0)
			}
		}
	})
	return btime
}

// parseHexAddr decodes /proc/net/* addresses like "0100007F:0BB8" (127.0.0.1:3000).
// Each 32-bit word is stored in host (little-endian) byte order.
func parseHexAddr(s string) (net.IP, int, error) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return nil, 0, errors.New("bad address")
	}
	b, err := hex.DecodeString(s[:i])
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return nil, 0, errors.New("bad address")
	}
	for w := 0; w < len(b); w += 4 {
		b[w], b[w+1], b[w+2], b[w+3] = b[w+3], b[w+2], b[w+1], b[w]
	}
	port, err := strconv.ParseUint(s[i+1:], 16, 16)
	if err != nil {
		return nil, 0, err
	}
	return net.IP(b), int(port), nil
}

func scanPlatform() ([]Listener, error) {
	sources := []struct {
		path, proto string
		udp         bool
	}{
		{"/proc/net/tcp", "tcp", false}, {"/proc/net/tcp6", "tcp", false},
		{"/proc/net/udp", "udp", true}, {"/proc/net/udp6", "udp", true},
	}
	var raw []Listener
	var inodes []string
	want := map[string]bool{}
	for _, s := range sources {
		data, err := os.ReadFile(s.path)
		if err != nil {
			continue
		}
		lines := strings.Split(string(data), "\n")
		for _, ln := range lines[1:] {
			f := strings.Fields(ln)
			if len(f) < 10 {
				continue
			}
			// TCP LISTEN = 0A; UDP unconnected (bound) = 07
			if (s.udp && f[3] != "07") || (!s.udp && f[3] != "0A") {
				continue
			}
			ip, port, err := parseHexAddr(f[1])
			if err != nil || port == 0 {
				continue
			}
			raw = append(raw, Listener{Proto: s.proto, Addr: ip.String(), Port: port, User: f[7]})
			inodes = append(inodes, f[9])
			want[f[9]] = true
		}
	}
	owners := inodeOwners(want)
	cache := map[int]ProcInfo{}
	for i := range raw {
		if pid, ok := owners[inodes[i]]; ok {
			p, cached := cache[pid]
			if !cached {
				var err error
				if p, err = readProc(pid); err != nil {
					p = ProcInfo{}
				}
				cache[pid] = p
			}
			if p.PID != 0 {
				fill(&raw[i], p)
				continue
			}
		}
		raw[i].Name = "(unknown)"
		raw[i].Cmdline = "owner hidden: run with sudo"
		raw[i].User = userName(raw[i].User)
	}
	return raw, nil
}

// inodeOwners maps socket inodes to PIDs by walking /proc/*/fd. Only processes
// we are allowed to inspect (our own, or all when root) are visible.
func inodeOwners(want map[string]bool) map[string]int {
	res := map[string]int{}
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := "/proc/" + e.Name() + "/fd"
		fds, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			t, err := os.Readlink(dir + "/" + fd.Name())
			if err != nil || !strings.HasPrefix(t, "socket:[") {
				continue
			}
			ino := t[len("socket:[") : len(t)-1]
			if want[ino] {
				if _, dup := res[ino]; !dup {
					res[ino] = pid
				}
			}
		}
		if len(res) == len(want) {
			break
		}
	}
	return res
}

// readProc reads one process from /proc. Clock ticks are assumed to be 100 Hz.
func readProc(pid int) (ProcInfo, error) {
	base := "/proc/" + strconv.Itoa(pid)
	p := ProcInfo{PID: pid}
	b, err := os.ReadFile(base + "/stat")
	if err != nil {
		return ProcInfo{}, err
	}
	s := string(b)
	l, r := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if l < 0 || r < l {
		return ProcInfo{}, errors.New("bad /proc stat")
	}
	p.Name = s[l+1 : r]
	f := strings.Fields(s[r+1:])
	if len(f) < 20 {
		return ProcInfo{}, errors.New("bad /proc stat")
	}
	p.PPID, _ = strconv.Atoi(f[1])
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	stm, _ := strconv.ParseUint(f[12], 10, 64)
	p.CPUTicks = ut + stm
	ticks, _ := strconv.ParseInt(f[19], 10, 64)
	p.Started = bootTime().Add(time.Duration(ticks) * 10 * time.Millisecond)
	if c, err := os.ReadFile(base + "/cmdline"); err == nil && len(c) > 0 {
		p.Cmdline = strings.TrimSpace(strings.ReplaceAll(string(c), "\x00", " "))
		p.Argv = strings.Split(strings.TrimRight(string(c), "\x00"), "\x00")
	} else {
		p.Cmdline = "[" + p.Name + "]"
		p.Kernel = p.PPID == 2 || pid == 2
	}
	if st, err := os.Stat(base); err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			p.User = userName(strconv.Itoa(int(sys.Uid)))
		}
	}
	if sm, err := os.ReadFile(base + "/statm"); err == nil {
		if sf := strings.Fields(string(sm)); len(sf) > 1 {
			n, _ := strconv.ParseUint(sf[1], 10, 64)
			p.RSS = n * uint64(os.Getpagesize())
		}
	}
	p.Cwd, _ = os.Readlink(base + "/cwd")
	return p, nil
}

func procCwd(pid int) string {
	c, _ := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
	return c
}

// connCounts returns established TCP connections per local port.
func connCounts() map[int]int {
	res := map[int]int{}
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		lines := strings.Split(string(data), "\n")
		for _, ln := range lines[1:] {
			f := strings.Fields(ln)
			if len(f) < 4 || f[3] != "01" {
				continue
			}
			if _, port, err := parseHexAddr(f[1]); err == nil {
				res[port]++
			}
		}
	}
	return res
}

var unitRe = regexp.MustCompile(`[^/]+\.service`)

// cgroupUnit returns the systemd service a process belongs to, if any.
func cgroupUnit(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return ""
	}
	m := unitRe.FindAllString(string(b), -1)
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1]
}

func isWSL() bool {
	b, _ := os.ReadFile("/proc/version")
	return strings.Contains(strings.ToLower(string(b)), "microsoft")
}

// WindowsOwner reports who holds a port on the Windows side when running in WSL.
func WindowsOwner(port int) (name, pid string) {
	if !isWSL() {
		return "", ""
	}
	out, err := exec.Command("netstat.exe", "-ano", "-p", "tcp").Output()
	if err != nil {
		return "", ""
	}
	suffix := ":" + strconv.Itoa(port)
	for _, ln := range strings.Split(string(out), "\n") {
		f := strings.Fields(ln)
		if len(f) >= 5 && f[3] == "LISTENING" && strings.HasSuffix(f[1], suffix) {
			name, pid = f[4], f[4]
			if t, err := exec.Command("tasklist.exe", "/FI", "PID eq "+f[4], "/FO", "CSV", "/NH").Output(); err == nil {
				if parts := strings.Split(string(t), ","); len(parts) > 0 {
					if n := strings.Trim(parts[0], "\" \r\n"); n != "" && !strings.HasPrefix(n, "INFO") {
						name = n
					}
				}
			}
			return name, pid
		}
	}
	return "", ""
}
