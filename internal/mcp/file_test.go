package mcp

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestPublic(t *testing.T) {
	for ip, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.15.1": false, "172.17.0.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.0.0.0": false, "224.0.0.1": false, "255.255.255.255": false,
		"::1": false, "fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false, "64:ff9b::7f00:1": false, "2002:7f00:1::": false,
	} {
		if public(netip.MustParseAddr(ip)) != want {
			t.Errorf("public(%s) = %v", ip, !want)
		}
	}
}

func TestFetchFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ir":
			http.Redirect(w, r, "/nota.pdf", http.StatusFound)
		case "/nota.pdf":
			_, _ = w.Write([]byte("%PDF-1.4"))
		case "/login":
			_, _ = w.Write([]byte("<html>entre</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if name, b, err := fetchFile(t.Context(), srv.Client(), srv.URL+"/ir"); err != nil || name != "nota.pdf" || string(b) != "%PDF-1.4" {
		t.Errorf("%q %q %v", name, b, err)
	}
	for path, want := range map[string]string{"/login": "uma página", "/nada": "404"} {
		if _, _, err := fetchFile(t.Context(), srv.Client(), srv.URL+path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if _, _, err := fetchFile(t.Context(), publicClient, srv.URL+"/nota.pdf"); err == nil || !strings.Contains(err.Error(), "fora da internet pública") {
		t.Errorf("endereço local: %v", err)
	}
}
