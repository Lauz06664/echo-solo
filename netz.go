package main

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "golang.org/x/crypto/x509roots/fallback" // aktuelle Stammzertifikate: die des Echo sind von 2018
)

// transport hält die Verbindungen offen, das spart bei der nächsten Frage den Aufbau.
func transport() *http.Transport {
	d := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 20 * time.Second}
	dial := d.DialContext
	if androidDNS() != nil {
		dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ip, err := lookup(ctx, host, androidDNS(), "53") // jedes Mal neu: das WLAN kann gewechselt haben
			if err != nil {
				return nil, err
			}
			return d.DialContext(ctx, network, net.JoinHostPort(ip, port))
		}
	}
	return &http.Transport{DialContext: dial, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 4,
		IdleConnTimeout: 4 * time.Minute, TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 30 * time.Second}
}

// lookup fragt die Namensserver der Reihe nach, jeden höchstens 2 Sekunden: einer allein kann ausgefallen sein.
func lookup(ctx context.Context, host string, servers []string, port string) (string, error) {
	var last error
	for _, s := range servers {
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(s, port))
		}}
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		ips, err := r.LookupNetIP(c, "ip4", host)
		cancel()
		if err == nil && len(ips) > 0 {
			return ips[0].Unmap().String(), nil
		}
		last = err
	}
	return "", last
}

// uptime sagt, wie lange das Gerät schon läuft.
func uptime() time.Duration {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Hour
	}
	f, _, _ := strings.Cut(string(b), " ")
	s, _ := strconv.ParseFloat(f, 64)
	return time.Duration(s * float64(time.Second))
}

// androidDNS nennt die Namensserver, die das WLAN dem Echo gegeben hat; nil auf einem gewöhnlichen Rechner.
func androidDNS() []string {
	const getprop = "/system/bin/getprop"
	if _, err := os.Stat(getprop); err != nil {
		return nil
	}
	var out []string
	for _, p := range []string{"dhcp.wlan0.dns1", "dhcp.wlan0.dns2", "net.dns1", "net.dns2"} {
		b, _ := exec.Command(getprop, p).Output()
		if s := strings.TrimSpace(string(b)); net.ParseIP(s) != nil && !strings.Contains(s, ":") {
			out = append(out, s)
		}
	}
	if out == nil {
		out = []string{"9.9.9.9"}
	}
	return out
}

// homeAssistantLinked sieht nach, ob ein anderes Gerät mit dem Anschluss des Echo verbunden ist. Das ist Home Assistant.
func homeAssistantLinked(procTCP string, port int) bool {
	f, err := os.Open(procTCP)
	if err != nil {
		return false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		w := strings.Fields(s.Text()) // Nr, eigene Adresse, fremde Adresse, Zustand (01: verbunden)
		if len(w) < 4 || w[3] != "01" {
			continue
		}
		_, p, _ := strings.Cut(w[1], ":")
		if n, err := strconv.ParseInt(p, 16, 32); err != nil || int(n) != port {
			continue
		}
		if ip, _, _ := strings.Cut(w[2], ":"); !strings.HasSuffix(ip, "7F") { // nicht 127.x.x.x, also nicht wir selbst
			return true
		}
	}
	return false
}

// restartHassmic beendet den Dienst; main.sh startet ihn nach 3 Sekunden neu.
func restartHassmic() {
	dirs, _ := os.ReadDir("/proc")
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		if name, _ := os.ReadFile("/proc/" + d.Name() + "/comm"); strings.TrimSpace(string(name)) != "hassmic" {
			continue
		}
		if p, err := os.FindProcess(pid); err == nil {
			p.Signal(syscall.SIGTERM)
		}
	}
}
