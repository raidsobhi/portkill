// Package web serves a local-only UI. A kill endpoint on localhost is a real
// attack surface, so every request is checked for Host (DNS rebinding), a
// per-run token in a non-simple header (CSRF), and Origin on writes.
package web

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"portkill/internal/core"
)

//go:embed index.html
var indexHTML string

type killReq struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Proto string `json:"proto"`
	Force bool   `json:"force"`
}

type killResp struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Serve blocks, serving the UI on addr. addr must be a loopback address.
func Serve(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	switch host {
	case "127.0.0.1", "localhost", "::1":
	default:
		return fmt.Errorf("refusing to bind %q: the web UI is local-only (use 127.0.0.1)", host)
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := hex.EncodeToString(raw)
	allowed := map[string]bool{
		"127.0.0.1:" + port: true, "localhost:" + port: true, "[::1]:" + port: true,
	}

	guard := func(needToken bool, next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !allowed[r.Host] {
				http.Error(w, "forbidden host", http.StatusForbidden)
				return
			}
			if needToken && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Portkill-Token")), []byte(token)) != 1 {
				http.Error(w, "bad token", http.StatusForbidden)
				return
			}
			if r.Method == http.MethodPost {
				if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
					http.Error(w, "bad origin", http.StatusForbidden)
					return
				}
				if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
					http.Error(w, "json only", http.StatusUnsupportedMediaType)
					return
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			next(w, r)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", guard(false, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'")
		io.WriteString(w, strings.Replace(indexHTML, "{{TOKEN}}", token, 1))
	}))
	mux.HandleFunc("/api/listeners", guard(true, func(w http.ResponseWriter, r *http.Request) {
		ls, err := core.Scan()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, ls)
	}))
	mux.HandleFunc("/api/kill", guard(true, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req killReq
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		// Look the target up again so we act on fresh data, never on what the browser claims.
		ls, err := core.Scan()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for _, l := range ls {
			if l.PID != req.PID || l.Port != req.Port || l.Proto != req.Proto {
				continue
			}
			res, err := core.Kill(l, core.KillOpts{Force: req.Force, Grace: 2 * time.Second})
			switch {
			case err != nil:
				writeJSON(w, killResp{false, err.Error()})
			case res.Exited:
				writeJSON(w, killResp{true, fmt.Sprintf("%s sent to %s (pid %d). Port %d is free.", res.Signal, l.Name, l.PID, l.Port)})
			default:
				writeJSON(w, killResp{false, fmt.Sprintf("%s is still running after %s. Try Force kill.", l.Name, res.Signal)})
			}
			return
		}
		writeJSON(w, killResp{false, "That listener is already gone."})
	}))

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	fmt.Printf("portkill web: http://%s/  (local only, ctrl-c to stop)\n", addr)
	return srv.ListenAndServe()
}
