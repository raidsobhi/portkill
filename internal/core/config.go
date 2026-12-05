package core

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// A deliberately small TOML subset: [sections], key = "string" | int | true |
// ["list", "of", "strings"], and # comments. That is all portkill needs.

type tomlDoc struct {
	vals  map[string]map[string]string
	order map[string][]string
}

func parseValue(v string) string {
	if strings.HasPrefix(v, `"`) {
		var b strings.Builder
		for i := 1; i < len(v); i++ {
			c := v[i]
			if c == '\\' && i+1 < len(v) {
				i++
				b.WriteByte(v[i])
				continue
			}
			if c == '"' {
				break
			}
			b.WriteByte(c)
		}
		return b.String()
	}
	if strings.HasPrefix(v, "[") {
		if i := strings.LastIndex(v, "]"); i >= 0 {
			return v[:i+1]
		}
		return v
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

func parseList(raw string) []string {
	raw = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(raw), "["), "]")
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if s := parseValue(strings.TrimSpace(p)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseTOML(s string) tomlDoc {
	d := tomlDoc{vals: map[string]map[string]string{}, order: map[string][]string{}}
	sec := ""
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") && !strings.Contains(ln, "=") {
			sec = strings.TrimSpace(ln[1 : len(ln)-1])
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		k = strings.Trim(strings.TrimSpace(k), `"`)
		if d.vals[sec] == nil {
			d.vals[sec] = map[string]string{}
		}
		if _, dup := d.vals[sec][k]; !dup {
			d.order[sec] = append(d.order[sec], k)
		}
		d.vals[sec][k] = parseValue(strings.TrimSpace(v))
	}
	return d
}

// ---- per-repo config: .portkill.toml
//
//	[ports]
//	web = 3000
//	api = 4000
//
//	[cmd]            # optional, used by `portkill up`; $PORT is set for you
//	web = "cd apps/web && npm run dev"

type RepoConfig struct {
	Path  string
	Dir   string
	Ports map[string]int
	Cmds  map[string]string
	Order []string // port names in file order
}

func parseRepoConfig(path, dir, s string) *RepoConfig {
	d := parseTOML(s)
	rc := &RepoConfig{Path: path, Dir: dir, Ports: map[string]int{}, Cmds: d.vals["cmd"]}
	if rc.Cmds == nil {
		rc.Cmds = map[string]string{}
	}
	for _, k := range d.order["ports"] {
		if n, err := strconv.Atoi(d.vals["ports"][k]); err == nil && n > 0 && n < 65536 {
			rc.Ports[k] = n
			rc.Order = append(rc.Order, k)
		}
	}
	return rc
}

// FindRepoConfig walks up from start looking for .portkill.toml. It returns
// nil, nil when there is none.
func FindRepoConfig(start string) (*RepoConfig, error) {
	dir := start
	for i := 0; i < 20; i++ {
		p := filepath.Join(dir, ".portkill.toml")
		if b, err := os.ReadFile(p); err == nil {
			return parseRepoConfig(p, dir, string(b)), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return nil, nil
}

// Annotate marks listeners on reserved ports. A listener is a squatter when
// its working directory is known and lies outside the repo.
func (rc *RepoConfig) Annotate(ls []Listener) {
	if rc == nil {
		return
	}
	byPort := map[int]string{}
	for name, p := range rc.Ports {
		byPort[p] = name
	}
	for i := range ls {
		name, ok := byPort[ls[i].Port]
		if !ok {
			continue
		}
		l := &ls[i]
		l.Reserved = name
		inside := l.Cwd == rc.Dir || strings.HasPrefix(l.Cwd, rc.Dir+string(filepath.Separator))
		l.Squatter = l.Cwd != "" && !inside && l.Container == ""
	}
}

// ---- user config: ~/.config/portkill/config.toml
//
//	[safe]
//	protect = ["postgres", ":5432", "my-db"]   # names, frameworks or :ports never killed
//
//	[tui]
//	theme = "mine"      # dark | light | mono | any [theme.NAME] below
//	sort  = "uptime"    # port | pid | name | uptime | mem
//	group = true
//
//	[theme.mine]        # 256-color numbers
//	accent = 141
//	dev = 214
//	selBg = 236

type UserConfig struct {
	Protect []string
	Theme   string
	Sort    string
	Group   bool
	Themes  map[string]map[string]string
}

var (
	ucOnce sync.Once
	uc     UserConfig
)

func userConfig() UserConfig {
	ucOnce.Do(func() { uc = loadUserConfig() })
	return uc
}

// LoadUserConfig returns the (cached) user config; missing files give defaults.
func LoadUserConfig() UserConfig { return userConfig() }

func loadUserConfig() UserConfig {
	var c UserConfig
	dir, err := os.UserConfigDir()
	if err != nil {
		return c
	}
	b, err := os.ReadFile(filepath.Join(dir, "portkill", "config.toml"))
	if err != nil {
		return c
	}
	d := parseTOML(string(b))
	c.Protect = parseList(d.vals["safe"]["protect"])
	c.Theme, c.Sort = d.vals["tui"]["theme"], d.vals["tui"]["sort"]
	c.Group = d.vals["tui"]["group"] == "true"
	c.Themes = map[string]map[string]string{}
	for sec, kv := range d.vals {
		if strings.HasPrefix(sec, "theme.") {
			c.Themes[strings.TrimPrefix(sec, "theme.")] = kv
		}
	}
	return c
}

func onProtectList(l Listener) bool {
	for _, p := range userConfig().Protect {
		p = strings.ToLower(p)
		if p == strings.ToLower(l.Name) || p == ":"+strconv.Itoa(l.Port) ||
			(l.Framework != "" && p == strings.ToLower(l.Framework)) {
			return true
		}
	}
	return false
}
