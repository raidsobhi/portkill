// Package daemon keeps watching in the background: it records port events,
// raises notifications and serves a read-only JSON API on a Unix socket
// (0600), so editors and other tools can share one backend. It cannot kill.
package daemon

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"portkill/internal/core"
)

// APIVersion is bumped on breaking changes to the JSON shapes below.
const APIVersion = 1

func DefaultSocket() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "portkill.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("portkill-%d.sock", os.Getuid()))
}

// Run blocks, serving GET /v1/listeners and GET /v1/events on sock.
func Run(sock string, notify bool) error {
	if sock == "" {
		sock = DefaultSocket()
	}
	if st, err := os.Lstat(sock); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("%s exists and is not a socket", sock)
		}
		_ = os.Remove(sock)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer os.Remove(sock)
	_ = os.Chmod(sock, 0o600)

	var (
		mu  sync.RWMutex
		cur = []core.Listener{}
		evs = []core.Event{}
	)
	go func() {
		flaps := core.NewFlapTracker()
		var prev map[string]core.Listener
		for range time.Tick(time.Second) {
			ls, err := core.Scan()
			if err != nil {
				continue
			}
			snap := core.Snapshot(ls)
			var fresh []core.Event
			if prev != nil {
				fresh = core.Diff(prev, snap, time.Now())
			}
			prev = snap
			mu.Lock()
			cur = ls
			evs = append(evs, fresh...)
			if len(evs) > 500 {
				evs = evs[len(evs)-500:]
			}
			mu.Unlock()
			for _, e := range fresh {
				core.AppendEvent(e)
				if !notify {
					continue
				}
				if e.Kind == "taken" {
					core.Notify("Port taken", fmt.Sprintf(":%d by %s", e.Port, e.Name))
					if n := flaps.Add(e.Port, e.Time, 10*time.Minute); n >= 4 {
						core.Notify("Port flapping", fmt.Sprintf(":%d came back %d times in 10 minutes (crash loop?)", e.Port, n))
					}
				} else {
					core.Notify("Port freed", fmt.Sprintf(":%d is free", e.Port))
				}
			}
		}
	}()

	reply := func(w http.ResponseWriter, key string, v interface{}) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"version": APIVersion, key: v})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/listeners", func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		defer mu.RUnlock()
		reply(w, "listeners", cur)
	})
	mux.HandleFunc("/v1/events", func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		defer mu.RUnlock()
		reply(w, "events", evs)
	})
	fmt.Printf("portkill daemon: unix:%s (read-only, GET /v1/listeners, /v1/events)\n", sock)
	return http.Serve(ln, mux)
}
