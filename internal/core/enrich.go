package core

import (
	"context"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var devPorts = map[int]bool{
	3000: true, 3001: true, 3002: true, 3306: true, 4000: true, 4200: true, 4321: true,
	5000: true, 5173: true, 5174: true, 5432: true, 5672: true, 6006: true, 6379: true,
	8000: true, 8080: true, 8081: true, 8888: true, 9000: true, 9200: true, 9229: true,
	15672: true, 27017: true,
}

var fwRules = []struct{ sub, name string }{
	{"next-server", "Next.js"}, {"next dev", "Next.js"}, {"next start", "Next.js"}, {"/next/dist", "Next.js"},
	{"nest start", "NestJS"}, {"@nestjs", "NestJS"}, {"nest.js", "NestJS"},
	{"nuxt", "Nuxt"}, {"astro", "Astro"}, {"remix", "Remix"}, {"storybook", "Storybook"},
	{"vite", "Vite"}, {"webpack", "webpack"}, {"ng serve", "Angular"}, {"@angular", "Angular"},
	{"postgres", "PostgreSQL"}, {"redis", "Redis"}, {"mysqld", "MySQL"}, {"mariadbd", "MariaDB"},
	{"mongod", "MongoDB"}, {"nginx", "nginx"}, {"caddy", "Caddy"},
	{"uvicorn", "uvicorn"}, {"gunicorn", "gunicorn"}, {"flask", "Flask"}, {"manage.py runserver", "Django"},
	{"puma", "Puma"}, {"rails", "Rails"}, {"jupyter", "Jupyter"}, {"ollama", "Ollama"},
	{"minio", "MinIO"}, {"elasticsearch", "Elasticsearch"}, {"beam.smp", "RabbitMQ"},
	{"sshd", "SSH"}, {"cupsd", "CUPS"},
}

var portHints = map[int]string{
	5432: "PostgreSQL", 6379: "Redis", 3306: "MySQL", 27017: "MongoDB",
	5173: "Vite", 4200: "Angular", 9200: "Elasticsearch", 5672: "RabbitMQ",
}

var runtimes = map[string]string{
	"node": "Node.js", "bun": "Bun", "deno": "Deno", "ruby": "Ruby", "php": "PHP", "java": "Java",
}

func detectFramework(l Listener) string {
	if t := detectTunnel(l); t != "" {
		return t
	}
	hay := strings.ToLower(l.Name + " " + l.Cmdline)
	for _, r := range fwRules {
		if strings.Contains(hay, r.sub) {
			return r.name
		}
	}
	n := strings.ToLower(l.Name)
	if rt, ok := runtimes[n]; ok {
		return rt
	}
	if strings.HasPrefix(n, "python") {
		return "Python"
	}
	return portHints[l.Port]
}

func enrich(ls []Listener) {
	self := currentUser()
	anc := ancestorSet()
	var docker map[int]dockerInfo
	for _, l := range ls {
		if isDockerProxy(l.Name) {
			docker = dockerPorts()
			break
		}
	}
	for i := range ls {
		l := &ls[i]
		l.Dev = devPorts[l.Port]
		l.Exposed = l.Proto == "tcp" && exposedAddr(l.Addr)
		if l.Cwd != "" {
			l.Project = detectProject(l.Cwd)
		}
		l.Framework = detectFramework(*l)
		if di, ok := docker[l.Port]; ok && isDockerProxy(l.Name) {
			l.Container, l.Image, l.Framework, l.Compose = di.Name, di.Image, "Docker", di.Compose
		}
		l.Protected = protection(*l, self, anc)
	}
}

// fill copies process info into a listener.
func fill(l *Listener, p ProcInfo) {
	l.PID, l.PPID, l.Name, l.Cmdline = p.PID, p.PPID, p.Name, p.Cmdline
	l.Cwd, l.Started, l.kernel = p.Cwd, p.Started, p.Kernel
	l.Argv, l.RSS, l.CPUTicks = p.Argv, p.RSS, p.CPUTicks
	if p.User != "" {
		l.User = p.User
	}
}

// ---- project detection (package.json, Cargo.toml, go.mod, ... + monorepo roots)

var (
	projMarkers = []string{"package.json", "Cargo.toml", "go.mod", "pyproject.toml", "composer.json", "Gemfile", "pom.xml", "build.gradle"}
	rootMarkers = []string{"pnpm-workspace.yaml", "turbo.json", "nx.json", "lerna.json", "go.work", "rush.json", ".git"}
	projCache   sync.Map
)

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func detectProject(cwd string) string {
	if v, ok := projCache.Load(cwd); ok {
		return v.(string)
	}
	res := detectProjectUncached(cwd)
	projCache.Store(cwd, res)
	return res
}

func detectProjectUncached(cwd string) string {
	home, _ := os.UserHomeDir()
	pkg, dir := "", cwd
	for i := 0; i < 12; i++ {
		if dir == "" || dir == "/" || dir == "." || dir == home {
			break
		}
		if pkg == "" {
			for _, m := range projMarkers {
				if exists(filepath.Join(dir, m)) {
					pkg = dir
					break
				}
			}
		}
		for _, m := range rootMarkers {
			if exists(filepath.Join(dir, m)) {
				if pkg == "" {
					return filepath.Base(dir)
				}
				return relProject(dir, pkg)
			}
		}
		dir = filepath.Dir(dir)
	}
	if pkg != "" {
		return filepath.Base(pkg)
	}
	return ""
}

// relProject returns "root" or "root/sub/pkg" for monorepo packages.
func relProject(root, pkg string) string {
	if root == pkg {
		return filepath.Base(root)
	}
	r, err := filepath.Rel(root, pkg)
	if err != nil {
		return filepath.Base(pkg)
	}
	return filepath.Base(root) + "/" + filepath.ToSlash(r)
}

// ---- Docker awareness

type dockerInfo struct{ Name, Image, Compose string }

var dockerPortRe = regexp.MustCompile(`:(\d+)(?:-(\d+))?->`)

func isDockerProxy(name string) bool {
	n := strings.ToLower(name)
	return n == "docker-proxy" || n == "rootlessport" || n == "rootlesskit" ||
		strings.HasPrefix(n, "vpnkit") || strings.HasPrefix(n, "com.docker")
}

// containerRuntime returns "docker" or "podman", whichever is installed.
func containerRuntime() string {
	for _, r := range []string{"docker", "podman"} {
		if _, err := exec.LookPath(r); err == nil {
			return r
		}
	}
	return ""
}

// dockerPorts maps published host ports to container, image and compose service.
func dockerPorts() map[int]dockerInfo {
	res := map[int]dockerInfo{}
	rt := containerRuntime()
	if rt == "" {
		return res
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	proj := "com.docker.compose.project"
	if rt == "podman" {
		proj = "io.podman.compose.project"
	}
	format := "{{.Names}}\t{{.Image}}\t{{.Ports}}\t{{.Label \"" + proj + "\"}}\t{{.Label \"com.docker.compose.service\"}}"
	out, err := exec.CommandContext(ctx, rt, "ps", "--format", format).Output()
	if err != nil {
		return res
	}
	for _, ln := range strings.Split(string(out), "\n") {
		f := strings.Split(ln, "\t")
		if len(f) < 3 {
			continue
		}
		info := dockerInfo{Name: f[0], Image: f[1]}
		if len(f) >= 5 && f[3] != "" {
			info.Compose = f[3] + "/" + f[4]
		}
		for _, m := range dockerPortRe.FindAllStringSubmatch(f[2], -1) {
			lo, _ := strconv.Atoi(m[1])
			hi := lo
			if m[2] != "" {
				hi, _ = strconv.Atoi(m[2])
			}
			for p := lo; p <= hi && p-lo < 1000; p++ {
				res[p] = info
			}
		}
	}
	return res
}

// ---- users, ancestors, safe-kill rules

var (
	userMu    sync.Mutex
	userCache = map[string]string{}
)

func userName(uid string) string {
	userMu.Lock()
	defer userMu.Unlock()
	if n, ok := userCache[uid]; ok {
		return n
	}
	n := uid
	if u, err := user.LookupId(uid); err == nil {
		n = u.Username
	}
	userCache[uid] = n
	return n
}

func currentUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return os.Getenv("USER")
}

// Ancestors returns the parent chain of pid, nearest parent first.
func Ancestors(pid int) []ProcInfo {
	var out []ProcInfo
	p, err := readProc(pid)
	if err != nil {
		return nil
	}
	for p.PPID > 0 && len(out) < 32 {
		pp, err := readProc(p.PPID)
		if err != nil {
			break
		}
		out = append(out, pp)
		if pp.PID <= 1 {
			break
		}
		p = pp
	}
	return out
}

func ancestorSet() map[int]bool {
	set := map[int]bool{os.Getpid(): true}
	for _, p := range Ancestors(os.Getpid()) {
		set[p.PID] = true
	}
	return set
}

var criticalNames = map[string]bool{
	"systemd": true, "systemd-resolved": true, "sshd": true, "dbus-daemon": true,
	"networkmanager": true, "launchd": true, "xorg": true, "gdm": true, "containerd": true,
	"dockerd": true, "rpcbind": true, "cupsd": true, "avahi-daemon": true,
	"mdnsresponder": true, "configd": true,
}

// protection returns a non-empty reason when the process must not be killed by default.
func protection(l Listener, self string, anc map[int]bool) string {
	switch {
	case l.PID == 0:
		return "owner unknown (run with sudo to inspect)"
	case l.PID == 1:
		return "init process (PID 1)"
	case l.kernel:
		return "kernel thread"
	case anc[l.PID]:
		return "your own shell, terminal or this tool"
	case onProtectList(l):
		return "on your protect list (config.toml)"
	case criticalNames[strings.ToLower(l.Name)]:
		return "critical system service"
	case l.User != self && os.Geteuid() != 0:
		return "owned by another user (" + l.User + ")"
	}
	return ""
}

// ---- tunnels, exposure

var k8sTargetRe = regexp.MustCompile(`(?:pod|po|svc|service|deploy|deployment|statefulset|sts)/\S+`)

// detectTunnel recognises `kubectl port-forward` and `ssh -L` listeners.
func detectTunnel(l Listener) string {
	switch strings.ToLower(l.Name) {
	case "kubectl":
		if strings.Contains(l.Cmdline, "port-forward") {
			if m := k8sTargetRe.FindString(l.Cmdline); m != "" {
				return "kubectl > " + m
			}
			return "kubectl port-forward"
		}
	case "ssh":
		for i, a := range l.Argv {
			spec := ""
			if a == "-L" && i+1 < len(l.Argv) {
				spec = l.Argv[i+1]
			} else if strings.HasPrefix(a, "-L") {
				spec = a[2:]
			}
			if p := strings.Split(spec, ":"); len(p) >= 3 {
				return "ssh > " + p[len(p)-2] + ":" + p[len(p)-1]
			}
		}
		return "ssh tunnel"
	}
	return ""
}

// exposedAddr is true when any bind address is reachable from other machines.
func exposedAddr(addr string) bool {
	for _, a := range strings.Split(addr, ",") {
		if a == "*" {
			return true
		}
		if ip := net.ParseIP(a); ip != nil && !ip.IsLoopback() {
			return true
		}
	}
	return false
}
