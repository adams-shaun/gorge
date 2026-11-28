package gorged

import (
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
)

// Go runtime profiles (net/http/pprof). Two ways to serve them, both opt-in:
//
//   - -pprof mounts them on the main listener's mux. serve refuses it unless
//     -addr is loopback, but anything that forwards the main port (a reverse
//     proxy, a tunnel, a Kubernetes Service) forwards /debug/pprof/ with it.
//   - -pprof-addr serves them on a listener of their own, with a mux that
//     holds nothing else, and never on the game mux. The address must be
//     loopback, and there is no override: on a box an operator reaches it over
//     ssh, and in a Kubernetes pod `kubectl port-forward` dials the pod's own
//     loopback, so no deployment needs a wider bind, and a wider one would put
//     process internals (cmdline, heap, goroutine stacks) and on-demand CPU
//     burn (/profile, /trace) one Service or proxy rule away from the public.
//
// net/http/pprof's init also registers its handlers on http.DefaultServeMux,
// which gorged never serves (every listener has its own mux), so the import
// alone publishes nothing.

// mountPprof registers the profile handlers on mux. The patterns are the
// route literals the OpenAPI test reads (server/host/httpapi openapi_test.go).
func mountPprof(mux *http.ServeMux) {
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("POST /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
}

// checkPprofAddr refuses a -pprof-addr that is not host:port on a loopback
// host: "localhost" or a loopback IP literal. An empty host (":6060") is a
// wildcard bind and is refused. It runs before anything is loaded, so a bad
// address fails startup. startPprof checks the bound address again, since
// "localhost" is resolved at listen time.
func checkPprofAddr(addr string) error {
	if addr == "" {
		return nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("-pprof-addr %q: %w", addr, err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("-pprof-addr %q: want a loopback host (127.0.0.1, ::1 or localhost); reach it with ssh or kubectl port-forward", addr)
	}
	return nil
}

// startPprof opens the -pprof-addr listener and serves the profiles on it. It
// returns nil server and channel when the flag is empty. A bound address that
// is not loopback is closed unserved and refused.
func (c config) startPprof() (*http.Server, chan error, error) {
	if c.pprofAddr == "" {
		return nil, nil, nil
	}
	if err := checkPprofAddr(c.pprofAddr); err != nil {
		return nil, nil, err
	}
	ln, err := net.Listen("tcp", c.pprofAddr)
	if err != nil {
		return nil, nil, fmt.Errorf("pprof: listening on %s: %w", c.pprofAddr, err)
	}
	if !isLoopbackListener(ln) {
		_ = ln.Close()
		return nil, nil, fmt.Errorf("-pprof-addr %q bound %s, which is not loopback", c.pprofAddr, ln.Addr())
	}
	mux := http.NewServeMux()
	mountPprof(mux)
	srv := &http.Server{Handler: mux}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	fmt.Fprintf(os.Stderr, "gorged: runtime profiles served on %s/debug/pprof/ (loopback only)\n", ln.Addr())
	if c.pprofBound != nil {
		c.pprofBound(ln.Addr())
	}
	return srv, errc, nil
}
