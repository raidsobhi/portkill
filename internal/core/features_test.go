package core

import (
	"testing"
	"time"
)

func TestParseRepoConfig(t *testing.T) {
	rc := parseRepoConfig("/r/.portkill.toml", "/r", `
# comment
[ports]
web = 3000   # frontend
api = 4000
bad = nope

[cmd]
web = "cd apps/web && npm run \"dev\""
`)
	if rc.Ports["web"] != 3000 || rc.Ports["api"] != 4000 || len(rc.Ports) != 2 {
		t.Fatalf("ports: %+v", rc.Ports)
	}
	if len(rc.Order) != 2 || rc.Order[0] != "web" {
		t.Fatalf("order: %v", rc.Order)
	}
	if rc.Cmds["web"] != `cd apps/web && npm run "dev"` {
		t.Fatalf("cmd: %q", rc.Cmds["web"])
	}
}

func TestParseList(t *testing.T) {
	got := parseList(`["postgres", ":5432", "my-db"]`)
	if len(got) != 3 || got[1] != ":5432" {
		t.Fatalf("got %v", got)
	}
}

func TestAnnotateSquatter(t *testing.T) {
	rc := &RepoConfig{Dir: "/home/me/shop", Ports: map[string]int{"web": 3000}}
	ls := []Listener{
		{Port: 3000, Cwd: "/home/me/shop/apps/web"},
		{Port: 3000, Cwd: "/home/me/other"},
		{Port: 3000, Cwd: ""},
		{Port: 9999, Cwd: "/home/me/other"},
	}
	rc.Annotate(ls)
	want := []struct {
		reserved string
		squat    bool
	}{{"web", false}, {"web", true}, {"web", false}, {"", false}}
	for i, w := range want {
		if ls[i].Reserved != w.reserved || ls[i].Squatter != w.squat {
			t.Errorf("listener %d: reserved=%q squatter=%v", i, ls[i].Reserved, ls[i].Squatter)
		}
	}
	var none *RepoConfig
	none.Annotate(ls) // must not panic
}

func TestDiffAndFlaps(t *testing.T) {
	now := time.Now()
	prev := Snapshot([]Listener{{Proto: "tcp", Port: 3000, Name: "node"}, {Proto: "tcp", Port: 5432, Name: "postgres"}})
	cur := Snapshot([]Listener{{Proto: "tcp", Port: 3000, Name: "node"}, {Proto: "tcp", Port: 5173, Name: "node"}})
	ev := Diff(prev, cur, now)
	if len(ev) != 2 || ev[0].Port != 5173 || ev[0].Kind != "taken" || ev[1].Port != 5432 || ev[1].Kind != "freed" {
		t.Fatalf("events: %+v", ev)
	}
	f := NewFlapTracker()
	n := 0
	for i := 0; i < 4; i++ {
		n = f.Add(5173, now.Add(time.Duration(i)*time.Minute), 10*time.Minute)
	}
	if n != 4 {
		t.Errorf("flap count = %d, want 4", n)
	}
	if n = f.Add(5173, now.Add(30*time.Minute), 10*time.Minute); n != 1 {
		t.Errorf("old events should expire, got %d", n)
	}
}

func TestTunnelsAndExposure(t *testing.T) {
	if got := detectTunnel(Listener{Name: "ssh", Argv: []string{"ssh", "-N", "-L", "5432:db.internal:5432", "bastion"}}); got != "ssh > db.internal:5432" {
		t.Errorf("ssh: %q", got)
	}
	if got := detectTunnel(Listener{Name: "kubectl", Cmdline: "kubectl port-forward svc/api 8080:80 -n prod"}); got != "kubectl > svc/api" {
		t.Errorf("kubectl: %q", got)
	}
	for addr, want := range map[string]bool{"*": true, "127.0.0.1": false, "::1": false, "127.0.0.1,::1": false, "192.168.1.5": true} {
		if got := exposedAddr(addr); got != want {
			t.Errorf("exposedAddr(%q) = %v", addr, got)
		}
	}
}

func TestFreePortAndEvents(t *testing.T) {
	p, err := FreePort(20000)
	if err != nil || p < 20000 {
		t.Fatalf("FreePort: %d %v", p, err)
	}
	if !portFree(p) {
		t.Errorf("port %d should be free", p)
	}
}

func TestSortByMem(t *testing.T) {
	ls := []Listener{{Port: 1, RSS: 10}, {Port: 2, RSS: 30}, {Port: 3, RSS: 20}}
	SortBy(ls, "mem")
	if ls[0].Port != 2 || ls[2].Port != 1 {
		t.Errorf("got %+v", ls)
	}
}

func TestProtectList(t *testing.T) {
	uc = UserConfig{Protect: []string{"Postgres", ":6379"}}
	ucOnce.Do(func() {}) // keep the injected config
	if !onProtectList(Listener{Name: "postgres", Port: 5432}) || !onProtectList(Listener{Name: "x", Port: 6379}) {
		t.Error("protect list should match names (case-insensitive) and :ports")
	}
	if onProtectList(Listener{Name: "node", Port: 3000}) {
		t.Error("node must not be protected")
	}
}
