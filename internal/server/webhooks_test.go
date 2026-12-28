package server

import (
	"net"
	"testing"
)

func TestCallbackBoundary(t *testing.T) {
	for _, ip := range []string{"0.0.0.1", "192.0.2.1", "203.0.113.2", "198.51.100.6", "198.18.0.1", "127.0.0.1", "192.168.1.1", "169.254.169.254", "100.100.100.100", "224.0.0.1", "::1", "::ffff:10.0.0.1", "fe80::1", "fd7a:115c:a1e0::1", "2001:db8::1", "64:ff9b::7f00:1", "2002:7f00:0001::"} {
		if publicDestination(net.ParseIP(ip)) {
			t.Errorf("non-public destination %s", ip)
		}
	}
	for _, ip := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !publicDestination(net.ParseIP(ip)) {
			t.Errorf("public address refused: %s", ip)
		}
	}
	s := &Server{cfg: Config{URL: "https://exemplar.example", Addr: "0.0.0.0:8090", EventTwin: "http://127.0.0.1:9313"}}
	for _, u := range []string{"http://127.0.0.1:9313/test", "https://localhost/", "https://example.net:8080", "http://example.net", "https://x.ts.net/path", "https://example.net/#no", "https://example.net@127.0.0.1/"} {
		if _, ok := s.callback(u); ok {
			t.Errorf("allowed %s", u)
		}
	}
	if _, ok := s.callback("https://chatgpt.com/connector/event"); !ok {
		t.Error("valid HTTPS URL refused")
	}
}
