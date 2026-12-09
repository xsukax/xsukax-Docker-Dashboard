package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed web/*
var assets embed.FS

//go:embed VERSION
var version string

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func atomicJSON(path string, v any, mode os.FileMode) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(mode); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	if d, e := os.Open(filepath.Dir(path)); e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
func token() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}

// PBKDF2-HMAC-SHA256, 600,000 iterations, 32-byte output.
func derive(password, salt string) string {
	m := hmac.New(sha256.New, []byte(password))
	m.Write([]byte(salt))
	m.Write([]byte{0, 0, 0, 1})
	u := m.Sum(nil)
	out := append([]byte(nil), u...)
	for i := 1; i < 600000; i++ {
		m.Reset()
		m.Write(u)
		u = m.Sum(u[:0])
		for j := range out {
			out[j] ^= u[j]
		}
	}
	return hex.EncodeToString(out)
}
func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

type Pref struct {
	Name            string            `json:"name"`
	Hidden          bool              `json:"hidden"`
	IPs             map[string]bool   `json:"ips"`
	Ports           map[string]bool   `json:"ports"`
	Endpoints       map[string]bool   `json:"endpoints"`
	Schemes         map[string]string `json:"schemes"`
	Paths           map[string]string `json:"paths"`
	Default         string            `json:"default"`
	DefaultAddress  string            `json:"defaultAddress,omitempty"`
	Category        string            `json:"category"`
	Icon            string            `json:"icon"`
	CustomAddresses []string          `json:"customAddresses,omitempty"`
}
type Settings struct {
	GlobalIPs    map[string]bool `json:"globalIps"`
	Containers   map[string]Pref `json:"containers"`
	Public       bool            `json:"public"`
	Title        string          `json:"title"`
	Theme        string          `json:"theme"`
	ServiceOrder []string        `json:"serviceOrder,omitempty"`
}
type Store struct {
	Username string   `json:"username"`
	Salt     string   `json:"salt"`
	Hash     string   `json:"hash"`
	Settings Settings `json:"settings"`
}
type Session struct {
	CSRF    string
	Expires time.Time
}
type Server struct {
	mu       sync.Mutex
	store    Store
	path     string
	sessions map[string]Session
	attempts map[string][]time.Time
	secure   bool
	authGate chan struct{}
}

func emptySettings() Settings {
	return Settings{GlobalIPs: map[string]bool{}, Containers: map[string]Pref{}, Title: "xsukax Docker Dashboard", Theme: "auto"}
}
func newServer(path string) (*Server, error) {
	s := &Server{path: path, sessions: map[string]Session{}, attempts: map[string][]time.Time{}, secure: env("SECURE_COOKIES", "false") == "true", authGate: make(chan struct{}, 2)}
	b, e := os.ReadFile(path)
	if e == nil {
		if e = json.Unmarshal(b, &s.store); e != nil {
			return nil, e
		}
		if s.store.Username == "" || s.store.Salt == "" || s.store.Hash == "" {
			return nil, errors.New("invalid persisted credentials")
		}
		removeIPv6Settings(&s.store.Settings)
	} else if os.IsNotExist(e) {
		s.store.Settings = emptySettings()
	} else {
		return nil, e
	}
	return s, nil
}
func (s *Server) save(next Store) error {
	if e := atomicJSON(s.path, next, 0600); e != nil {
		return e
	}
	s.store = next
	return nil
}
func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	jsonOut(w, status, map[string]string{"error": msg})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		fail(w, 415, "JSON required")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid JSON")
		return false
	}
	return true
}
func originOK(r *http.Request) bool {
	if r.Header.Get("X-Dashboard-Request") != "1" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, e := url.Parse(o)
		if e != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}
func (s *Server) session(r *http.Request) (Session, bool) {
	c, e := r.Cookie("xsukax_session")
	if e != nil {
		return Session{}, false
	}
	v, ok := s.sessions[c.Value]
	if !ok || time.Now().After(v.Expires) {
		delete(s.sessions, c.Value)
		return Session{}, false
	}
	return v, true
}
func (s *Server) newSession(w http.ResponseWriter) {
	for k, v := range s.sessions {
		if time.Now().After(v.Expires) {
			delete(s.sessions, k)
		}
	}
	id := token()
	v := Session{token(), time.Now().Add(12 * time.Hour)}
	s.sessions[id] = v
	http.SetCookie(w, &http.Cookie{Name: "xsukax_session", Value: id, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode, MaxAge: 43200})
	jsonOut(w, 200, map[string]string{"csrf": v.CSRF})
}
func (s *Server) rateOK(r *http.Request, now time.Time) bool {
	ip, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		ip = r.RemoteAddr
	}
	cutoff := now.Add(-10 * time.Minute)
	for key, arr := range s.attempts {
		if len(arr) == 0 || !arr[len(arr)-1].After(cutoff) {
			delete(s.attempts, key)
		}
	}
	arr := s.attempts[ip]
	for len(arr) > 0 && !arr[0].After(cutoff) {
		arr = arr[1:]
	}
	if len(arr) >= 8 {
		return false
	}
	s.attempts[ip] = append(arr, now)
	return true
}
func (s *Server) credentials(w http.ResponseWriter, r *http.Request, setup bool) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if utf8.RuneCountInString(in.Password) > 1024 || utf8.RuneCountInString(in.Username) > 100 {
		fail(w, 400, "Credentials too long")
		return
	}
	select {
	case s.authGate <- struct{}{}:
		defer func() { <-s.authGate }()
	default:
		fail(w, 429, "Authentication busy")
		return
	}
	s.mu.Lock()
	if !s.rateOK(r, time.Now()) {
		s.mu.Unlock()
		fail(w, 429, "Too many attempts; retry in 10 minutes")
		return
	}
	old := s.store
	s.mu.Unlock()
	if setup {
		if old.Username != "" {
			fail(w, 409, "Already configured")
			return
		}
		if in.Username == "" || utf8.RuneCountInString(in.Password) < 12 {
			fail(w, 400, "Enter a username and a password of at least 12 characters")
			return
		}
		salt := token()
		hash := derive(in.Password, salt)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.store.Username != "" {
			fail(w, 409, "Already configured")
			return
		}
		if e := s.save(Store{in.Username, salt, hash, old.Settings}); e != nil {
			log.Print(e)
			fail(w, 500, "Cannot save configuration")
			return
		}
		s.newSession(w)
		return
	}
	if old.Username == "" {
		fail(w, 409, "Setup required")
		return
	}
	hash := derive(in.Password, old.Salt)
	if !equal(in.Username, old.Username) || !equal(hash, old.Hash) {
		fail(w, 401, "Invalid username or password")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newSession(w)
}

type Display struct {
	Name      string            `json:"name"`
	State     string            `json:"state"`
	Health    string            `json:"health"`
	Category  string            `json:"category"`
	Icon      string            `json:"icon"`
	Endpoints []Endpoint        `json:"endpoints"`
	Default   string            `json:"default"`
	Paths     map[string]string `json:"paths"`
}

var hostnameLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validCustomAddress(address string) bool {
	if ip, err := netip.ParseAddr(address); err == nil {
		return ip.Is4() && !ip.IsUnspecified()
	}
	if len(address) > 253 {
		return false
	}
	for _, label := range strings.Split(address, ".") {
		if !hostnameLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func isIPv6Address(address string) bool {
	ip, err := netip.ParseAddr(address)
	return err == nil && ip.Is6()
}

func isIPv6Endpoint(key string) bool {
	_, rest, _ := strings.Cut(key, "|")
	address, _, ok := strings.Cut(rest, "|")
	return ok && isIPv6Address(address)
}

func removeIPv6Settings(settings *Settings) {
	maps.DeleteFunc(settings.GlobalIPs, func(address string, _ bool) bool { return isIPv6Address(address) })
	for id, p := range settings.Containers {
		p.CustomAddresses = slices.DeleteFunc(p.CustomAddresses, isIPv6Address)
		maps.DeleteFunc(p.IPs, func(address string, _ bool) bool { return isIPv6Address(address) })
		maps.DeleteFunc(p.Endpoints, func(key string, _ bool) bool { return isIPv6Endpoint(key) })
		maps.DeleteFunc(p.Schemes, func(key string, _ string) bool { return isIPv6Endpoint(key) })
		maps.DeleteFunc(p.Paths, func(key string, _ string) bool { return isIPv6Endpoint(key) })
		if isIPv6Endpoint(p.Default) {
			p.Default = ""
		}
		if isIPv6Address(p.DefaultAddress) {
			p.DefaultAddress = ""
		}
		settings.Containers[id] = p
	}
}

func serviceEndpoints(c Container, customAddresses []string) []Endpoint {
	if len(customAddresses) == 0 {
		return c.Endpoints
	}
	var ports []Endpoint
	seen := make(map[string]bool)
	for _, e := range c.Endpoints {
		seen[e.IP+"|"+e.Port+"/"+e.Protocol] = true
		if e.Kind == "published" {
			ports = append(ports, e)
		}
	}
	if len(ports) == 0 {
		for _, p := range c.Ports {
			port, protocol, ok := strings.Cut(p, "/")
			if ok && validPort(port) {
				ports = append(ports, Endpoint{Port: port, Target: port, Protocol: protocol})
			}
		}
	}
	out := append([]Endpoint(nil), c.Endpoints...)
	for _, address := range customAddresses {
		if !validCustomAddress(address) {
			continue
		}
		for _, e := range ports {
			socket := address + "|" + e.Port + "/" + e.Protocol
			if seen[socket] {
				continue
			}
			seen[socket] = true
			key := strings.Join([]string{"custom", address, e.Port, e.Target, e.Protocol, ""}, "|")
			out = append(out, Endpoint{Key: key, IP: address, Port: e.Port, Target: e.Target, Protocol: e.Protocol,
				Kind: "custom", Scheme: guessScheme(e.Target, e.Protocol)})
		}
	}
	return out
}

func visible(c Container, p Pref, global map[string]bool) []Endpoint {
	out := []Endpoint{}
	for _, e := range serviceEndpoints(c, p.CustomAddresses) {
		if global[e.IP] || p.IPs[e.IP] || p.Ports[e.Port+"/"+e.Protocol] || p.Ports[e.Target+"/"+e.Protocol] || p.Endpoints[e.Key] {
			continue
		}
		if v := p.Schemes[e.Key]; v != "" && e.Protocol == "tcp" {
			e.Scheme = v
		}
		out = append(out, e)
	}
	return out
}
func requestIP(host string) netip.Addr {
	if address, _, err := net.SplitHostPort(host); err == nil {
		host = address
	}
	ip, _ := netip.ParseAddr(strings.TrimPrefix(strings.TrimSuffix(host, "]"), "["))
	return ip.Unmap()
}

func defaultEndpoint(endpoints []Endpoint, preferred, preferredAddress string, host netip.Addr) string {
	if len(endpoints) == 0 {
		return ""
	}
	if preferredAddress != "" {
		var matches []Endpoint
		for _, e := range endpoints {
			if e.IP == preferredAddress {
				matches = append(matches, e)
			}
		}
		if len(matches) > 0 {
			endpoints = matches
		}
	}
	var firstWeb, onDashboardHost string
	for _, e := range endpoints {
		if e.Key == preferred {
			return e.Key
		}
		if e.Scheme != "http" && e.Scheme != "https" {
			continue
		}
		if firstWeb == "" {
			firstWeb = e.Key
		}
		if onDashboardHost == "" && host.IsValid() && (e.Kind == "published" || e.Kind == "host-hint") {
			if ip, err := netip.ParseAddr(e.IP); err == nil && ip.Unmap() == host {
				onDashboardHost = e.Key
			}
		}
	}
	if onDashboardHost != "" {
		return onDashboardHost
	}
	if firstWeb != "" {
		return firstWeb
	}
	return endpoints[0].Key
}

func orderedContainers(containers []Container, order []string) []Container {
	if len(order) == 0 {
		return containers
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i + 1
	}
	out := slices.Clone(containers)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := rank[out[i].Identity], rank[out[j].Identity]
		return a > 0 && (b == 0 || a < b)
	})
	return out
}

func dashboard(snap Snapshot, settings Settings, host netip.Addr) []Display {
	out := []Display{}
	for _, c := range orderedContainers(snap.Containers, settings.ServiceOrder) {
		p := settings.Containers[c.Identity]
		if p.Hidden {
			continue
		}
		name := p.Name
		if strings.TrimSpace(name) == "" {
			name = c.Name
		}
		es := visible(c, p, settings.GlobalIPs)
		d := Display{Name: name, State: c.State, Health: c.Health, Category: p.Category, Icon: p.Icon, Endpoints: es, Default: defaultEndpoint(es, p.Default, p.DefaultAddress, host), Paths: map[string]string{}}
		for _, e := range es {
			if path := p.Paths[e.Key]; path != "" {
				d.Paths[e.Key] = path
			}
		}
		out = append(out, d)
	}
	return out
}
func validate(v Settings) bool {
	if utf8.RuneCountInString(v.Title) > 100 || (v.Theme != "auto" && v.Theme != "light" && v.Theme != "dark") || len(v.Containers) > 20000 || len(v.ServiceOrder) > 20000 {
		return false
	}
	seen := make(map[string]bool, len(v.ServiceOrder))
	for _, id := range v.ServiceOrder {
		if id == "" || seen[id] {
			return false
		}
		seen[id] = true
	}
	for _, p := range v.Containers {
		if utf8.RuneCountInString(p.Name) > 160 || utf8.RuneCountInString(p.Category) > 100 || utf8.RuneCountInString(p.Icon) > 16 {
			return false
		}
		if p.DefaultAddress != "" && !validCustomAddress(p.DefaultAddress) {
			return false
		}
		for _, address := range p.CustomAddresses {
			if !validCustomAddress(address) {
				return false
			}
		}
		for _, scheme := range p.Schemes {
			if scheme != "http" && scheme != "https" && scheme != "none" && scheme != "" {
				return false
			}
		}
		for _, path := range p.Paths {
			if utf8.RuneCountInString(path) > 1024 || (path != "" && (!strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\\\r\n\t"))) {
				return false
			}
		}
	}
	return true
}
func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	write := r.Method == "POST" || r.Method == "PUT"
	if write && !originOK(r) {
		fail(w, 403, "Invalid request origin")
		return
	}
	if r.Method == "POST" && (path == "/api/setup" || path == "/api/login") {
		s.credentials(w, r, path == "/api/setup")
		return
	}
	s.mu.Lock()
	sess, auth := s.session(r)
	settings := s.store.Settings
	configured := s.store.Username != ""
	if path == "/api/status" && r.Method == "GET" {
		s.mu.Unlock()
		jsonOut(w, 200, map[string]any{"configured": configured, "authenticated": auth, "csrf": sess.CSRF, "public": settings.Public})
		return
	}
	if path == "/api/dashboard" && r.Method == "GET" {
		s.mu.Unlock()
		if !configured || (!auth && !settings.Public) {
			fail(w, 401, "Login required")
			return
		}
		snap := loadSnapshot()
		jsonOut(w, 200, map[string]any{"services": dashboard(snap, settings, requestIP(r.Host)), "updated": snap.Updated, "stale": snap.stale(time.Now()), "title": settings.Title, "theme": settings.Theme})
		return
	}
	if !auth {
		s.mu.Unlock()
		fail(w, 401, "Login required")
		return
	}
	if write && !equal(r.Header.Get("X-CSRF-Token"), sess.CSRF) {
		s.mu.Unlock()
		fail(w, 403, "Invalid CSRF token")
		return
	}
	switch {
	case path == "/api/admin" && r.Method == "GET":
		s.mu.Unlock()
		snapshot := loadSnapshot()
		snapshot.Containers = orderedContainers(snapshot.Containers, settings.ServiceOrder)
		for i, c := range snapshot.Containers {
			snapshot.Containers[i].Endpoints = serviceEndpoints(c, settings.Containers[c.Identity].CustomAddresses)
		}
		jsonOut(w, 200, map[string]any{"snapshot": snapshot, "settings": settings})
	case path == "/api/settings" && r.Method == "PUT":
		s.mu.Unlock()
		var v Settings
		if !decode(w, r, &v) {
			return
		}
		if !validate(v) {
			fail(w, 400, "Invalid settings")
			return
		}
		removeIPv6Settings(&v)
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, active := s.session(r); !active {
			fail(w, 401, "Login required")
			return
		}
		next := s.store
		next.Settings = v
		if e := s.save(next); e != nil {
			log.Print(e)
			fail(w, 500, "Cannot save settings")
			return
		}
		jsonOut(w, 200, map[string]bool{"ok": true})
	case path == "/api/logout" && r.Method == "POST":
		if c, e := r.Cookie("xsukax_session"); e == nil {
			delete(s.sessions, c.Value)
		}
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "xsukax_session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode})
		jsonOut(w, 200, map[string]bool{"ok": true})
	default:
		s.mu.Unlock()
		fail(w, 404, "Unknown API endpoint")
	}
}
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", s.api)
	sub, _ := fs.Sub(assets, "web")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}
func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "collect":
			collector()
			return
		case "--version":
			fmt.Println(strings.TrimSpace(version))
			return
		}
	}
	s, e := newServer(env("STATE_PATH", "/data/settings.json"))
	if e != nil {
		log.Fatal(e)
	}
	addr := env("LISTEN_ADDR", ":8787")
	log.Printf("Dashboard listening on %s", addr)
	srv := &http.Server{Addr: addr, Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	if e = srv.ListenAndServe(); e != nil {
		log.Fatal(fmt.Errorf("server: %w", e))
	}
}
