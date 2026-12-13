package gorged

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

// fetch returns url's status and body.
func fetch(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// TestPprofAddrServesProfilesApartFromGame drives a real server with
// -pprof-addr: the profiles are served on their own listener, the game
// listener does not serve them, and the profile listener serves nothing of
// the game's.
func TestPprofAddrServesProfilesApartFromGame(t *testing.T) {
	t.Parallel()
	bound := make(chan net.Addr, 1)
	url, cancel, done := startServe(t, config{tables: 1, seats: 2, pace: 0,
		pprofAddr: "127.0.0.1:0", pprofBound: func(a net.Addr) { bound <- a }})
	defer cancel()
	waitTables(t, url, 1)
	pp := "http://" + (<-bound).String()

	if code, body := fetch(t, pp+"/debug/pprof/goroutine?debug=1"); code != http.StatusOK || !strings.HasPrefix(body, "goroutine profile:") {
		t.Fatalf("pprof listener: status %d, body %.40q; want the goroutine profile", code, body)
	}
	if code, body := fetch(t, url+"/debug/pprof/goroutine?debug=1"); strings.HasPrefix(body, "goroutine profile:") {
		t.Fatalf("game listener served the goroutine profile (status %d)", code)
	}
	if code, body := fetch(t, url+"/debug/pprof/"); strings.Contains(body, "Types of profiles available") {
		t.Fatalf("game listener served the profile index (status %d)", code)
	}
	for _, path := range []string{"/healthz", "/api/tables", "/"} {
		if code, _ := fetch(t, pp+path); code != http.StatusNotFound {
			t.Errorf("pprof listener %s: status %d, want 404 (it serves profiles only)", path, code)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
}

// TestPprofAddrRefusesNonLoopback: serve fails before anything is loaded
// when -pprof-addr is not a loopback host:port. There is no override.
func TestPprofAddrRefusesNonLoopback(t *testing.T) {
	ln := &fakeListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}}
	for _, addr := range []string{":6060", "0.0.0.0:6060", "[::]:6060", "192.0.2.1:6060", "example.com:6060", "127.0.0.1"} {
		err := serve(context.Background(), config{pprofAddr: addr}, ln)
		if err == nil || !strings.Contains(err.Error(), "-pprof-addr") {
			t.Errorf("serve with -pprof-addr %q = %v, want the refusal", addr, err)
		}
	}
	for _, addr := range []string{"", "127.0.0.1:6060", "[::1]:6060", "localhost:6060"} {
		if err := checkPprofAddr(addr); err != nil {
			t.Errorf("checkPprofAddr(%q) = %v, want nil", addr, err)
		}
	}
}

// TestPprofAddrListenerServesOnlyProfiles checks startPprof alone: a loopback
// bind serves the index, and an unset flag opens nothing.
func TestPprofAddrListenerServesOnlyProfiles(t *testing.T) {
	srv, errc, err := config{}.startPprof()
	if srv != nil || errc != nil || err != nil {
		t.Fatalf("startPprof with no -pprof-addr = %v, %v, %v; want nothing", srv, errc, err)
	}
	bound := make(chan net.Addr, 1)
	srv, _, err = config{pprofAddr: "127.0.0.1:0", pprofBound: func(a net.Addr) { bound <- a }}.startPprof()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	pp := "http://" + (<-bound).String()
	if code, body := fetch(t, pp+"/debug/pprof/"); code != http.StatusOK || !strings.Contains(body, "goroutine") {
		t.Fatalf("index: status %d, want 200 listing the profiles", code)
	}
}

func TestServeFlagPprofAddrDefaultsOff(t *testing.T) {
	fs, c := serveFlags()
	if c.pprofAddr != "" {
		t.Fatalf("-pprof-addr default %q, want off", c.pprofAddr)
	}
	if err := fs.Parse([]string{"-pprof-addr=127.0.0.1:6060"}); err != nil {
		t.Fatal(err)
	}
	if c.pprofAddr != "127.0.0.1:6060" {
		t.Fatalf("-pprof-addr = %q", c.pprofAddr)
	}
}
