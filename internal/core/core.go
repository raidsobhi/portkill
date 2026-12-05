// Package core scans listening sockets, enriches them with process, project
// and Docker context, and kills them safely. It has no UI code.
package core

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// Listener is one listening socket merged with everything we know about its owner.
type Listener struct {
	Proto     string    `json:"proto"`
	Addr      string    `json:"addr"`
	Port      int       `json:"port"`
	PID       int       `json:"pid"`
	PPID      int       `json:"ppid,omitempty"`
	Name      string    `json:"name"`
	Cmdline   string    `json:"cmdline"`
	User      string    `json:"user"`
	Cwd       string    `json:"cwd,omitempty"`
	Started   time.Time `json:"started"`
	Framework string    `json:"framework,omitempty"`
	Project   string    `json:"project,omitempty"`
	Container string    `json:"container,omitempty"`
	Image     string    `json:"image,omitempty"`
	Dev       bool      `json:"dev_port"`
	Protected string    `json:"protected,omitempty"`
	Argv      []string  `json:"argv,omitempty"`
	Conns     int       `json:"connections"`
	RSS       uint64    `json:"rss_bytes,omitempty"`
	Exposed   bool      `json:"exposed"`
	Compose   string    `json:"compose,omitempty"`
	Reserved  string    `json:"reserved_for,omitempty"`
	Squatter  bool      `json:"squatter,omitempty"`

	CPUTicks uint64 `json:"-"`
	kernel   bool
}

// ProcInfo is what the platform layer reports about one process.
type ProcInfo struct {
	PID, PPID int
	Name      string
	Cmdline   string
	User      string
	Cwd       string
	Started   time.Time
	Kernel    bool
	Argv      []string
	RSS       uint64
	CPUTicks  uint64
}

func (l Listener) Key() string { return fmt.Sprintf("%s/%d/%d", l.Proto, l.Port, l.PID) }

func (l Listener) Uptime() string {
	if l.Started.IsZero() {
		return "-"
	}
	return FormatDuration(time.Since(l.Started))
}

// Group is the top-level project name used for grouping (monorepo root).
func (l Listener) Group() string {
	if l.Project == "" {
		return "(no project)"
	}
	return strings.SplitN(l.Project, "/", 2)[0]
}

// Where is a short "what is this" label: framework and project, or the container.
func (l Listener) Where() string {
	if l.Container != "" {
		if l.Compose != "" {
			return "compose:" + l.Compose
		}
		return "docker:" + l.Container
	}
	return strings.TrimSpace(l.Framework + " " + l.Project)
}

func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}

// Scan returns every listening TCP/UDP socket, deduplicated and enriched.
func Scan() ([]Listener, error) {
	raw, err := scanPlatform()
	if err != nil {
		return nil, err
	}
	ls := dedupe(raw)
	conns := connCounts()
	for i := range ls {
		if ls[i].Proto == "tcp" {
			ls[i].Conns = conns[ls[i].Port]
		}
	}
	enrich(ls)
	SortBy(ls, "port")
	return ls, nil
}

func isWildcard(a string) bool { return a == "*" || a == "0.0.0.0" || a == "::" }

// dedupe merges dual-stack sockets (0.0.0.0 and ::) owned by the same process.
func dedupe(in []Listener) []Listener {
	idx := map[string]int{}
	var out []Listener
	for _, l := range in {
		if isWildcard(l.Addr) {
			l.Addr = "*"
		}
		k := l.Key()
		if i, ok := idx[k]; ok {
			a := &out[i]
			switch {
			case a.Addr == "*":
			case l.Addr == "*":
				a.Addr = "*"
			case !strings.Contains(a.Addr, l.Addr):
				a.Addr += "," + l.Addr
			}
			continue
		}
		idx[k] = len(out)
		out = append(out, l)
	}
	return out
}

// Match reports whether l matches a space-separated query. Every term must
// match. A term starting with ":" matches a port prefix (":30" -> 3000, 3001).
func Match(l Listener, q string) bool {
	q = strings.TrimSpace(strings.ToLower(q))
	if q == "" {
		return true
	}
	hay := strings.ToLower(strings.Join([]string{
		strconv.Itoa(l.Port), l.Proto, strconv.Itoa(l.PID), l.Name, l.User,
		l.Cmdline, l.Cwd, l.Project, l.Framework, l.Container, l.Image,
	}, "\x00"))
	for _, t := range strings.Fields(q) {
		if strings.HasPrefix(t, ":") {
			if !strings.HasPrefix(strconv.Itoa(l.Port), t[1:]) {
				return false
			}
			continue
		}
		if !strings.Contains(hay, t) {
			return false
		}
	}
	return true
}

// SortBy sorts in place. Keys: port, pid, name, uptime (newest first), project.
func SortBy(ls []Listener, key string) {
	sort.SliceStable(ls, func(i, j int) bool {
		a, b := ls[i], ls[j]
		switch key {
		case "pid":
			if a.PID != b.PID {
				return a.PID < b.PID
			}
		case "name":
			if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
				return x < y
			}
		case "uptime":
			if !a.Started.Equal(b.Started) {
				return a.Started.After(b.Started)
			}
		case "mem":
			if a.RSS != b.RSS {
				return a.RSS > b.RSS
			}
		case "project":
			ga, gb := a.Group(), b.Group()
			if ga != gb {
				if a.Project == "" || b.Project == "" {
					return b.Project == ""
				}
				return ga < gb
			}
		}
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		return a.Proto < b.Proto
	})
}

// Table renders listeners as an aligned plain-text table.
func Table(ls []Listener) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "PORT\tPROTO\tPID\tPROCESS\tUSER\tUP\tWHERE\tCOMMAND")
	for _, l := range ls {
		pid := "?"
		if l.PID > 0 {
			pid = strconv.Itoa(l.PID)
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			l.Port, l.Proto, pid, l.Name, l.User, l.Uptime(), l.Where(), Clean(l.Cmdline, 80))
	}
	w.Flush()
	return b.String()
}

// Clean replaces control characters and truncates to max runes (0 = no limit).
func Clean(s string, max int) string {
	r := []rune(s)
	for i, c := range r {
		if c < 0x20 || c == 0x7f {
			r[i] = ' '
		}
	}
	if max > 0 && len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return string(r)
}
