package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) Container {
	t.Helper()
	var x inspect
	data := `{"Id":"abc","Name":"/demo","Config":{"Image":"test","Labels":{"com.docker.compose.project":"stack","com.docker.compose.service":"app","com.docker.compose.container-number":"1"},"ExposedPorts":{"80/tcp":{},"53/udp":{},"9999/tcp":{}}},"State":{"Status":"running"},"HostConfig":{"NetworkMode":"bridge"},"NetworkSettings":{"Ports":{"80/tcp":[{"HostIp":"0.0.0.0","HostPort":"8080"},{"HostIp":"::","HostPort":"8080"}],"53/udp":[{"HostIp":"127.0.0.1","HostPort":"5353"}],"9999/tcp":null},"Networks":{"bridge":{"IPAddress":"172.17.0.2","GlobalIPv6Address":"fd00::2"}}}}`
	if e := json.Unmarshal([]byte(data), &x); e != nil {
		t.Fatal(e)
	}
	return makeContainer(x, []Address{{"192.168.1.2", "eth0"}, {"100.64.0.2", "tailscale0"}, {"127.0.0.1", "lo"}, {"fd00::1", "eth0"}}, map[string]string{"bridge": "bridge"})
}
func TestDiscovery(t *testing.T) {
	c := fixture(t)
	if len(c.Endpoints) != 11 {
		t.Fatalf("expected 11 endpoints, got %d: %+v", len(c.Endpoints), c.Endpoints)
	}
	for _, e := range c.Endpoints {
		if e.Port == "5353" && (e.IP != "127.0.0.1" || e.Scheme != "none") {
			t.Fatal(e)
		}
		if e.Port == "9999" && e.Kind != "internal" {
			t.Fatal(e)
		}
		if e.Port == "8080" && e.Kind != "published" {
			t.Fatal(e)
		}
	}
	if c.Identity != "compose:stack:app:1:" {
		t.Fatal(c.Identity)
	}
}
func TestFiltering(t *testing.T) {
	c := fixture(t)
	s := emptySettings()
	s.GlobalIPs["100.64.0.2"] = true
	p := Pref{Name: "Renamed", IPs: map[string]bool{"172.17.0.2": true}, Ports: map[string]bool{"53/udp": true}, Endpoints: map[string]bool{}, Schemes: map[string]string{}, Paths: map[string]string{}}
	for _, e := range c.Endpoints {
		if e.IP == "192.168.1.2" && e.Port == "8080" {
			p.Default = e.Key
			p.Schemes[e.Key] = "https"
			p.Paths[e.Key] = "/app"
		}
		if e.IP == "fd00::1" {
			p.Endpoints[e.Key] = true
		}
	}
	s.Containers[c.Identity] = p
	d := dashboard(Snapshot{Containers: []Container{c}}, s, netip.Addr{})
	if len(d) != 1 || d[0].Name != "Renamed" || d[0].Default != p.Default {
		t.Fatal(d)
	}
	for _, e := range d[0].Endpoints {
		if s.GlobalIPs[e.IP] || p.IPs[e.IP] || p.Ports[e.Target+"/"+e.Protocol] || p.Endpoints[e.Key] {
			t.Fatal(e)
		}
		if e.Key == p.Default && e.Scheme != "https" {
			t.Fatal(e)
		}
	}
	p.Endpoints[p.Default] = true
	s.Containers[c.Identity] = p
	d = dashboard(Snapshot{Containers: []Container{c}}, s, netip.Addr{})
	if d[0].Default == p.Default {
		t.Fatal("hidden default was retained")
	}
	p.Hidden = true
	s.Containers[c.Identity] = p
	if len(dashboard(Snapshot{Containers: []Container{c}}, s, netip.Addr{})) != 0 {
		t.Fatal("hidden container leaked")
	}
}

func TestPublishedWebEndpoint(t *testing.T) {
	var x inspect
	x.Name = "/web"
	x.NetworkSettings.Ports = map[string][]binding{
		"80/tcp": {{HostIP: "0.0.0.0", HostPort: "8443"}},
	}
	container := makeContainer(x, []Address{{"172.17.0.1", "docker0"}, {"192.0.2.10", "eth0"}}, nil)
	if len(container.Endpoints) != 2 {
		t.Fatalf("expected both published endpoints, got %+v", container.Endpoints)
	}
	for _, e := range container.Endpoints {
		if e.Scheme != "http" {
			t.Fatalf("published port changed the protocol for %+v", e)
		}
	}
	settings := emptySettings()
	snapshot := Snapshot{Containers: []Container{container}}
	host := requestIP("192.0.2.10:8787")
	bridge, lan := container.Endpoints[0], container.Endpoints[1]
	if got := dashboard(snapshot, settings, host)[0].Default; got != lan.Key {
		t.Fatalf("default = %q, want LAN endpoint %q", got, lan.Key)
	}
	settings.Containers[container.Identity] = Pref{Default: bridge.Key}
	if got := dashboard(snapshot, settings, host)[0].Default; got != bridge.Key {
		t.Fatalf("default = %q, want configured endpoint %q", got, bridge.Key)
	}
	settings.GlobalIPs[lan.IP] = true
	delete(settings.Containers, container.Identity)
	if got := dashboard(snapshot, settings, host)[0].Default; got != bridge.Key {
		t.Fatalf("default = %q, want only visible endpoint %q", got, bridge.Key)
	}
}

func TestCustomEndpoints(t *testing.T) {
	container := Container{
		Ports: []string{"443/tcp", "53/udp", "80/tcp"},
		Endpoints: []Endpoint{
			{IP: "192.0.2.10", Port: "8080", Target: "80", Protocol: "tcp", Kind: "published"},
			{IP: "192.0.2.11", Port: "8080", Target: "80", Protocol: "tcp", Kind: "published"},
			{IP: "192.0.2.10", Port: "5353", Target: "53", Protocol: "udp", Kind: "published"},
		},
	}
	addresses := []string{"app.example.com", "2001:db8::10", "192.0.2.10"}
	endpoints := serviceEndpoints(container, addresses)
	if len(endpoints) != 7 {
		t.Fatalf("expected four custom endpoints in addition to the three published endpoints, got %+v", endpoints)
	}
	for _, e := range endpoints[3:] {
		if e.Kind != "custom" || (e.Port != "8080" && e.Port != "5353") {
			t.Fatalf("unexpected custom endpoint: %+v", e)
		}
	}
	pref := Pref{CustomAddresses: addresses, Ports: map[string]bool{"80/tcp": true}}
	for _, e := range visible(container, pref, map[string]bool{"app.example.com": true}) {
		if e.IP == "app.example.com" || e.Port == "8080" {
			t.Fatalf("custom endpoint bypassed a visibility rule: %+v", e)
		}
	}
	declared := serviceEndpoints(Container{Ports: []string{"443/tcp"}}, []string{"fallback.example.com"})
	if len(declared) != 1 || declared[0].Port != "443" || declared[0].Scheme != "https" {
		t.Fatalf("expected an HTTPS endpoint on the declared port, got %+v", declared)
	}
}

func TestInvalidCustomAddresses(t *testing.T) {
	settings := emptySettings()
	for _, address := range []string{"", "https://app.example.com", "app.example.com:443", "app.example.com/path", "admin@app.example.com", "fe80::1%eth0", "0.0.0.0"} {
		settings.Containers["app"] = Pref{CustomAddresses: []string{address}}
		if validate(settings) {
			t.Errorf("accepted invalid custom address %q", address)
		}
	}
}

func TestAPI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SNAPSHOT_PATH", filepath.Join(dir, "snapshot.json"))
	snap := Snapshot{Updated: time.Now(), Containers: []Container{fixture(t)}}
	if e := atomicJSON(os.Getenv("SNAPSHOT_PATH"), snap, 0644); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "state.json")
	s, e := newServer(path)
	if e != nil {
		t.Fatal(e)
	}
	h := s.handler()
	var cookie *http.Cookie
	csrf := ""
	req := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Dashboard-Request", "1")
		if auth && cookie != nil {
			r.AddCookie(cookie)
			r.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := req("GET", "/api/dashboard", "", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := req("POST", "/api/setup", `{"username":"admin","password":"short"}`, false); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := req("POST", "/api/setup", `{"username":"admin","password":"long-test-password"}`, false)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	cookie = w.Result().Cookies()[0]
	var response map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	csrf = response["csrf"]
	if w = req("GET", "/api/admin", "", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	settings := emptySettings()
	settings.Public = true
	settings.GlobalIPs["192.168.1.2"] = true
	b, _ := json.Marshal(settings)
	if w = req("PUT", "/api/settings", string(b), true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = req("GET", "/api/dashboard", "", false); w.Code != 200 || strings.Contains(w.Body.String(), "192.168.1.2") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = req("GET", "/api/admin", "", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w = req("PUT", "/api/settings", string(b), false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	other, e := newServer(path)
	if e != nil || !other.store.Settings.Public || !other.store.Settings.GlobalIPs["192.168.1.2"] {
		t.Fatal("persistence failure", e)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "long-test-password") {
		t.Fatal("plaintext password")
	}
	r := httptest.NewRequest("PUT", "/api/settings", bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Dashboard-Request", "1")
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("CSRF check failed", w.Code)
	}
	h = other.handler()
	if w = req("POST", "/api/setup", `{"username":"another-admin","password":"other-test-password"}`, false); w.Code != 409 {
		t.Fatal("setup reopened after restart", w.Code, w.Body.String())
	}
	if w = req("POST", "/api/login", `{"username":"admin","password":"long-test-password"}`, false); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestHostNetwork(t *testing.T) {
	var x inspect
	x.Name = "/host"
	x.HostConfig.NetworkMode = "host"
	x.Config.ExposedPorts = map[string]any{"80/tcp": nil}
	c := makeContainer(x, []Address{{"192.168.1.2", "eth0"}}, nil)
	if len(c.Endpoints) != 1 || c.Endpoints[0].Kind != "host-hint" || c.Warning == "" {
		t.Fatal(c)
	}
}

func TestSnapshotFreshness(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name     string
		snapshot Snapshot
		stale    bool
	}{
		{"missing", Snapshot{}, true},
		{"older snapshot format", Snapshot{Updated: now.Add(-45 * time.Second)}, false},
		{"stale older snapshot", Snapshot{Updated: now.Add(-2 * time.Minute)}, true},
		{"between slow polls", Snapshot{Updated: now.Add(-4 * time.Minute), IntervalSeconds: 300}, false},
		{"missed slow polls", Snapshot{Updated: now.Add(-11 * time.Minute), IntervalSeconds: 300}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.snapshot.stale(now); got != tt.stale {
				t.Fatalf("stale = %v, want %v", got, tt.stale)
			}
		})
	}
}

func TestRateLimitUsesRollingWindow(t *testing.T) {
	s := Server{attempts: map[string][]time.Time{}}
	r := httptest.NewRequest("POST", "/api/login", nil)
	first := time.Now()
	if !s.rateOK(r, first) {
		t.Fatal("first attempt blocked")
	}
	for i := 0; i < 7; i++ {
		if !s.rateOK(r, first.Add(9*time.Minute)) {
			t.Fatalf("attempt %d blocked before the limit", i+2)
		}
	}
	if s.rateOK(r, first.Add(9*time.Minute)) {
		t.Fatal("ninth attempt allowed within the window")
	}
	if !s.rateOK(r, first.Add(10*time.Minute)) {
		t.Fatal("oldest attempt did not expire")
	}
	if s.rateOK(r, first.Add(10*time.Minute)) {
		t.Fatal("remaining attempts stopped counting")
	}
}

func TestInternationalSettings(t *testing.T) {
	settings := emptySettings()
	settings.Title = strings.Repeat("界", 100)
	settings.Containers["name:demo"] = Pref{
		Name:     strings.Repeat("容", 160),
		Category: strings.Repeat("類", 100),
		Icon:     strings.Repeat("🐳", 8),
	}
	if !validate(settings) {
		t.Fatal("settings within character limits were rejected")
	}
	settings.Title += "界"
	if validate(settings) {
		t.Fatal("title over the character limit was accepted")
	}
}
