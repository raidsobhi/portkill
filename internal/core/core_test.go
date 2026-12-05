package core

import (
	"testing"
	"time"
)

func TestMatch(t *testing.T) {
	l := Listener{Port: 3000, Proto: "tcp", Name: "node", User: "alice", Cmdline: "node next dev", Project: "shop/web"}
	for q, want := range map[string]bool{
		"": true, ":3000": true, ":30": true, ":4": false, "node": true,
		"alice next": true, "alice vite": false, "SHOP": true,
	} {
		if got := Match(l, q); got != want {
			t.Errorf("Match(%q) = %v, want %v", q, got, want)
		}
	}
}

func TestDedupeDualStack(t *testing.T) {
	in := []Listener{
		{Proto: "tcp", Port: 3000, PID: 7, Addr: "0.0.0.0"},
		{Proto: "tcp", Port: 3000, PID: 7, Addr: "::"},
		{Proto: "tcp", Port: 5432, PID: 9, Addr: "127.0.0.1"},
		{Proto: "tcp", Port: 5432, PID: 9, Addr: "::1"},
	}
	out := dedupe(in)
	if len(out) != 2 || out[0].Addr != "*" || out[1].Addr != "127.0.0.1,::1" {
		t.Fatalf("unexpected: %+v", out)
	}
}

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		5 * time.Second: "5s", 3 * time.Minute: "3m",
		3*time.Hour + 12*time.Minute: "3h12m", 50 * time.Hour: "2d2h",
	} {
		if got := FormatDuration(d); got != want {
			t.Errorf("FormatDuration(%v) = %s, want %s", d, got, want)
		}
	}
}

func TestFrameworkDetection(t *testing.T) {
	cases := map[string]Listener{
		"Next.js":    {Name: "next-server (v14.1.0)", Port: 3000},
		"Vite":       {Name: "node", Cmdline: "node /app/node_modules/.bin/vite", Port: 5173},
		"PostgreSQL": {Name: "postgres", Port: 5432},
		"Node.js":    {Name: "node", Port: 9999},
	}
	for want, l := range cases {
		if got := detectFramework(l); got != want {
			t.Errorf("detectFramework(%+v) = %q, want %q", l, got, want)
		}
	}
}

func TestProtection(t *testing.T) {
	if protection(Listener{PID: 1, Name: "systemd", User: "me"}, "me", nil) == "" {
		t.Error("PID 1 must be protected")
	}
	if protection(Listener{PID: 500, Name: "node", User: "me"}, "me", map[int]bool{}) != "" {
		t.Error("own node process should be killable")
	}
	if protection(Listener{PID: 500, Name: "node", User: "me"}, "me", map[int]bool{500: true}) == "" {
		t.Error("ancestor must be protected")
	}
}

func TestPrecheckDocker(t *testing.T) {
	if Precheck(Listener{PID: 5, Port: 5432, Container: "db"}, KillOpts{}) == nil {
		t.Error("docker-published ports must not be killed directly")
	}
}
