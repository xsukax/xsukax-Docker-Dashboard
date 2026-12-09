package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Address struct {
	IP        string `json:"ip"`
	Interface string `json:"interface"`
}
type Endpoint struct {
	Key      string `json:"key"`
	IP       string `json:"ip"`
	Port     string `json:"port"`
	Target   string `json:"target"`
	Protocol string `json:"protocol"`
	Kind     string `json:"kind"`
	Network  string `json:"network"`
	Scheme   string `json:"scheme"`
}
type Container struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Image     string     `json:"image"`
	State     string     `json:"state"`
	Health    string     `json:"health"`
	Mode      string     `json:"mode"`
	Identity  string     `json:"identity"`
	Addresses []Address  `json:"addresses"`
	Ports     []string   `json:"ports"`
	Endpoints []Endpoint `json:"endpoints"`
	Warning   string     `json:"warning,omitempty"`
}
type Snapshot struct {
	Updated         time.Time   `json:"updated"`
	IntervalSeconds int         `json:"intervalSeconds,omitempty"`
	Hosts           []Address   `json:"hosts"`
	Containers      []Container `json:"containers"`
	Warnings        []string    `json:"warnings"`
}

func (s Snapshot) stale(now time.Time) bool {
	maxAge := time.Minute
	if s.IntervalSeconds >= 3 && s.IntervalSeconds <= 3600 {
		maxAge = max(maxAge, 2*time.Duration(s.IntervalSeconds)*time.Second)
	}
	return s.Updated.IsZero() || now.Sub(s.Updated) > maxAge
}

type binding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}
type inspect struct {
	ID     string `json:"Id"`
	Name   string
	Config struct {
		Image        string
		Labels       map[string]string
		ExposedPorts map[string]any
	}
	State struct {
		Status string
		Health *struct{ Status string }
	}
	HostConfig      struct{ NetworkMode string }
	NetworkSettings struct {
		Ports    map[string][]binding
		Networks map[string]struct {
			IPAddress string
		}
	}
}

func hostAddresses() ([]Address, error) {
	out := []Address{}
	ifs, e := net.Interfaces()
	if e != nil {
		return out, e
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 {
			continue
		}
		as, e := i.Addrs()
		if e != nil {
			continue
		}
		for _, a := range as {
			prefix, e := netip.ParsePrefix(a.String())
			ip := prefix.Addr()
			if e != nil || !ip.Is4() || ip.IsUnspecified() {
				continue
			}
			out = append(out, Address{ip.String(), i.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Interface == out[j].Interface {
			return out[i].IP < out[j].IP
		}
		return out[i].Interface < out[j].Interface
	})
	return out, nil
}
func dockerClient(socket string) *http.Client {
	return &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func dockerGet(c *http.Client, path string, out any) error {
	r, e := c.Get("http://docker" + path)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("Docker API %s: %s", path, r.Status)
	}
	return json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(out)
}
func validPort(s string) bool { n, e := strconv.Atoi(s); return e == nil && n > 0 && n <= 65535 }
func validIPv4(address string) bool {
	ip, err := netip.ParseAddr(address)
	return err == nil && ip.Is4() && !ip.IsUnspecified()
}
func guessScheme(target, proto string) string {
	if proto != "tcp" {
		return "none"
	}
	// Publishing changes the port number without changing the service protocol.
	switch target {
	case "443", "8443", "9443":
		return "https"
	case "21", "22", "23", "25", "53", "110", "143", "445", "465", "587", "993", "995", "1883", "3306", "5432", "6379", "27017", "3389":
		return "none"
	}
	return "http"
}
func makeContainer(x inspect, hosts []Address, drivers map[string]string) Container {
	c := Container{ID: x.ID, Name: strings.TrimPrefix(x.Name, "/"), Image: x.Config.Image, State: x.State.Status, Mode: x.HostConfig.NetworkMode, Addresses: []Address{}, Ports: []string{}, Endpoints: []Endpoint{}}
	if x.State.Health != nil {
		c.Health = x.State.Health.Status
	}
	c.Identity = "name:" + c.Name
	l := x.Config.Labels
	if l["com.docker.compose.project"] != "" && l["com.docker.compose.service"] != "" && l["com.docker.compose.container-number"] != "" {
		c.Identity = "compose:" + l["com.docker.compose.project"] + ":" + l["com.docker.compose.service"] + ":" + l["com.docker.compose.container-number"] + ":" + l["com.docker.compose.oneoff"]
		if strings.EqualFold(l["com.docker.compose.oneoff"], "true") {
			c.Identity = "name:" + c.Name
		}
	}
	seen := map[string]bool{}
	add := func(ip, port, target, proto, kind, nw string) {
		if !validIPv4(ip) || !validPort(port) {
			return
		}
		key := kind + "|" + ip + "|" + port + "|" + target + "|" + proto + "|" + nw
		if seen[key] {
			return
		}
		seen[key] = true
		c.Endpoints = append(c.Endpoints, Endpoint{key, ip, port, target, proto, kind, nw, guessScheme(target, proto)})
	}
	all := map[string]bool{}
	for p := range x.Config.ExposedPorts {
		all[p] = true
	}
	for p := range x.NetworkSettings.Ports {
		all[p] = true
	}
	for p := range all {
		c.Ports = append(c.Ports, p)
	}
	sort.Strings(c.Ports)
	for n, a := range x.NetworkSettings.Networks {
		if !validIPv4(a.IPAddress) {
			continue
		}
		c.Addresses = append(c.Addresses, Address{a.IPAddress, n})
		kind := "internal"
		if drivers[n] == "macvlan" || drivers[n] == "ipvlan" {
			kind = "direct"
		}
		for _, p := range c.Ports {
			target, proto, ok := strings.Cut(p, "/")
			if ok {
				add(a.IPAddress, target, target, proto, kind, n)
			}
		}
	}
	if c.Mode == "host" {
		c.Warning = "Host networking: declared ports are only hints; actual listeners cannot be attributed through Docker metadata."
		for _, h := range hosts {
			for _, p := range c.Ports {
				t, proto, ok := strings.Cut(p, "/")
				if ok {
					add(h.IP, t, t, proto, "host-hint", h.Interface)
				}
			}
		}
	} else if strings.HasPrefix(c.Mode, "container:") {
		c.Warning = "Shared network namespace: Docker may not report this container's own addresses or mappings."
	}
	for p, bs := range x.NetworkSettings.Ports {
		target, proto, ok := strings.Cut(p, "/")
		if !ok {
			continue
		}
		for _, b := range bs {
			if !validPort(b.HostPort) {
				continue
			}
			ip := b.HostIP
			if ip == "" || ip == "0.0.0.0" {
				for _, h := range hosts {
					add(h.IP, b.HostPort, target, proto, "published", h.Interface)
				}
			} else {
				add(ip, b.HostPort, target, proto, "published", "")
			}
		}
	}
	sort.Slice(c.Addresses, func(i, j int) bool {
		return c.Addresses[i].Interface+c.Addresses[i].IP < c.Addresses[j].Interface+c.Addresses[j].IP
	})
	sort.Slice(c.Endpoints, func(i, j int) bool {
		a, b := c.Endpoints[i], c.Endpoints[j]
		rank := func(e Endpoint) int {
			ip, _ := netip.ParseAddr(e.IP)
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				return 4
			}
			if e.Kind == "published" {
				return 0
			}
			if e.Kind == "direct" {
				return 1
			}
			if e.Kind == "internal" {
				return 2
			}
			return 3
		}
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		return a.Key < b.Key
	})
	return c
}
func collect(client *http.Client) (Snapshot, error) {
	s := Snapshot{Hosts: []Address{}, Containers: []Container{}, Warnings: []string{}}
	h, e := hostAddresses()
	if e != nil {
		s.Warnings = append(s.Warnings, "Host interface discovery failed")
	} else {
		s.Hosts = h
	}
	var list []struct {
		ID string `json:"Id"`
	}
	if e = dockerGet(client, "/containers/json?all=1", &list); e != nil {
		return s, e
	}
	var networks []struct{ Name, Driver string }
	drivers := map[string]string{}
	if dockerGet(client, "/networks", &networks) == nil {
		for _, n := range networks {
			drivers[n.Name] = n.Driver
		}
	} else {
		s.Warnings = append(s.Warnings, "Network driver lookup failed")
	}
	for _, item := range list {
		if len(item.ID) != 64 || strings.IndexFunc(item.ID, func(r rune) bool { return !strings.ContainsRune("0123456789abcdef", r) }) != -1 {
			continue
		}
		var x inspect
		if e = dockerGet(client, "/containers/"+item.ID+"/json", &x); e != nil {
			s.Warnings = append(s.Warnings, "One container disappeared or could not be inspected")
			continue
		}
		s.Containers = append(s.Containers, makeContainer(x, s.Hosts, drivers))
	}
	sort.Slice(s.Containers, func(i, j int) bool { return s.Containers[i].Name < s.Containers[j].Name })
	s.Updated = time.Now().UTC()
	return s, nil
}
func collector() {
	client := dockerClient(env("DOCKER_SOCKET", "/var/run/docker.sock"))
	path := env("SNAPSHOT_PATH", "/snapshot/discovery.json")
	interval := 10 * time.Second
	if n, e := strconv.Atoi(env("DISCOVERY_SECONDS", "10")); e == nil && n >= 3 && n <= 3600 {
		interval = time.Duration(n) * time.Second
	}
	for {
		snap, e := collect(client)
		snap.IntervalSeconds = int(interval / time.Second)
		if e != nil {
			log.Printf("discovery failed; retaining prior snapshot: %v", e)
		} else if e = atomicJSON(path, snap, 0644); e != nil {
			log.Printf("snapshot write: %v", e)
		}
		time.Sleep(interval)
	}
}
func loadSnapshot() Snapshot {
	s := Snapshot{Hosts: []Address{}, Containers: []Container{}, Warnings: []string{}}
	b, e := os.ReadFile(env("SNAPSHOT_PATH", "/snapshot/discovery.json"))
	if e != nil || json.Unmarshal(b, &s) != nil {
		return Snapshot{Hosts: []Address{}, Containers: []Container{}, Warnings: []string{"Waiting for a valid discovery snapshot"}}
	}
	// A collector from an earlier version may have left an IPv6 snapshot behind.
	ignoreAddress := func(a Address) bool { return !validIPv4(a.IP) }
	s.Hosts = slices.DeleteFunc(s.Hosts, ignoreAddress)
	for i := range s.Containers {
		c := &s.Containers[i]
		c.Addresses = slices.DeleteFunc(c.Addresses, ignoreAddress)
		c.Endpoints = slices.DeleteFunc(c.Endpoints, func(e Endpoint) bool { return !validIPv4(e.IP) })
	}
	return s
}
