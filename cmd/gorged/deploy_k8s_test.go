package main

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/adams-shaun/gorge/server/gorged"
)

// k8sArgs returns the gorged container's args list from
// deploy/k8s/deployment.yaml: the "- value" lines after "          args:".
func k8sArgs(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "k8s", "deployment.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	item := regexp.MustCompile(`^\s+- (\S+)$`)
	var args []string
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		if !in {
			in = line == "          args:"
			continue
		}
		m := item.FindStringSubmatch(line)
		if m == nil {
			break
		}
		args = append(args, m[1])
	}
	if len(args) < 8 {
		t.Fatalf("found %d args in deploy/k8s/deployment.yaml (%q); want the full gorged command", len(args), args)
	}
	return args
}

// TestK8sManifestArgs keeps the Kubernetes Deployment running four
// four-seat Commander tables: its args parse with gorged's flag set and
// carry the values the site depends on.
func TestK8sManifestArgs(t *testing.T) {
	args := k8sArgs(t)
	if args[0] != "gorged" {
		t.Fatalf("args[0] = %q, want gorged (entrypoint.sh execs its arguments)", args[0])
	}
	fs := gorged.ServeFlagSetFor(extensions())
	if err := fs.Parse(args[1:]); err != nil {
		t.Fatalf("parse %q: %v", args[1:], err)
	}
	if rest := fs.Args(); len(rest) != 0 {
		t.Fatalf("args left unparsed: %q", rest)
	}
	for name, want := range map[string]string{
		"format":          "commander",
		"tables":          "4",
		"seats":           "4",
		"commander-seats": "4",
		"vsbot":           "true",
		"events":          "true",
		"dir":             "/data",
		"cards":           "/cards",

		"rate-limit":           "10",
		"rate-burst":           "10",
		"trusted-proxy-header": "CF-Connecting-IP",
		"site-name":            "master-edh.net",
		"metrics":              "true",

		// A vs-bot game defaults to the closed-list max^n search, guessing its
		// opponents' lists from the image's own decks over five reused deals
		// a decision (operator, 11-28). The always-on spectator tables and the
		// draft events keep lethal-pressure: sixteen searching seats would
		// queue every human's bot behind them on the pod's two cores.
		"bot-policy":        "az-closed-maxn",
		"pod-bot-decks":     "/app/decks",
		"pod-bot-sims":      "64",
		"pod-bot-worlds":    "5",
		"tables-bot-policy": "lethal-pressure",
		"events-bot-policy": "lethal-pressure",

		// Bot tables prune old finished matches: without it the local pod kept
		// 9.8 GB of them and ran out of its 2 GiB at startup (11-28).
		"keep-matches": "200",
	} {
		// A value equal to the flag's default parses the same with the manifest
		// line gone, so the manifest must pass each of these itself.
		if !slices.ContainsFunc(args, func(a string) bool {
			return a == "-"+name || strings.HasPrefix(a, "-"+name+"=")
		}) {
			t.Errorf("the manifest does not pass -%s", name)
		}
		f := fs.Lookup(name)
		if f == nil {
			t.Errorf("gorged registers no -%s", name)
			continue
		}
		if got := f.Value.String(); got != want {
			t.Errorf("-%s = %q, want %q", name, got, want)
		}
	}
}

// TestK8sProbesReadHealthz keeps all three probes on the dedicated health
// route rather than the capabilities read they used before it existed.
func TestK8sProbesReadHealthz(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "k8s", "deployment.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if n := strings.Count(s, "path: /healthz"); n != 3 {
		t.Errorf("path: /healthz appears %d times, want 3 (startup, readiness, liveness)", n)
	}
	if n := strings.Count(s, "path: /api/capabilities"); n != 0 {
		t.Errorf("path: /api/capabilities appears %d times, want 0", n)
	}
}

// k8sFile reads deploy/k8s/<name>.
func k8sFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "k8s", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// k8sPorts returns every port, targetPort and containerPort value in s,
// whether written "port: 8080" or inline as "{... port: http}".
func k8sPorts(s string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`\b(?:port|targetPort|containerPort):\s*([A-Za-z0-9-]+)`).FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

// TestK8sPprofIsPrivate keeps the runtime profiles off the public path: the
// Deployment serves them on their own loopback listener (-pprof-addr) and
// declares that port, and neither the Service nor the HTTPRoute (the only
// way the public reaches the pod) names it, by number or by name. The main
// listener does not mount them (-pprof is off).
func TestK8sPprofIsPrivate(t *testing.T) {
	fs := gorged.ServeFlagSetFor(extensions())
	if err := fs.Parse(k8sArgs(t)[1:]); err != nil {
		t.Fatal(err)
	}
	if got := fs.Lookup("pprof").Value.String(); got != "false" {
		t.Fatalf("-pprof = %s: the profiles would be on the main listener, which the Service exposes", got)
	}
	addr := fs.Lookup("pprof-addr").Value.String()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("-pprof-addr %q: %v", addr, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		t.Fatalf("-pprof-addr %q: want a loopback IP literal, reached by kubectl port-forward only", addr)
	}
	if port == "8080" {
		t.Fatalf("-pprof-addr %q shares the game port", addr)
	}

	dep := k8sFile(t, "deployment.yaml")
	if !regexp.MustCompile(`- name: pprof\n\s+containerPort: ` + regexp.QuoteMeta(port) + `\n`).MatchString(dep) {
		t.Errorf("deployment.yaml declares no containerPort %s named pprof", port)
	}
	for _, p := range k8sPorts(dep) {
		if p == "pprof" {
			t.Errorf("deployment.yaml refers to the pprof port by name (a probe?); only its declaration may")
		}
	}
	for _, name := range []string{"service.yaml", "httproute.yaml"} {
		s := k8sFile(t, name)
		ports := k8sPorts(s)
		if len(ports) == 0 {
			t.Errorf("%s names no port; the check would prove nothing", name)
		}
		for _, p := range ports {
			if p == port || p == "pprof" {
				t.Errorf("%s exposes the pprof port (%s)", name, p)
			}
		}
	}
}
