package server

import "testing"

func TestRegisteredCallbacks(t *testing.T) {
	for _, uri := range []string{"https://chatgpt.com/connector/oauth/id", "https://claude.ai/api/mcp/auth_callback", "http://localhost:3214/callback", "http://[::1]:1982/agent"} {
		if !validCallback(uri) {
			t.Errorf("refused %q", uri)
		}
	}
	for _, uri := range []string{"http://localhost.attacker.test:80/", "http://127.0.0.1:99999/", "http://127.0.0.1/", "https://x/?code=test", "https://u:p@x/", "https://x/?state=x", "https://x/?iss=example", "https://x/#", "https://.bad/", "file:///callback", "https://x/\\@evil"} {
		if validCallback(uri) {
			t.Errorf("accepted %q", uri)
		}
	}
	for _, s := range []string{"client_id=x&client_id=y", "state=x&st%61te=y", "resource=a;redirect_uri=b", "foo=%XX"} {
		if _, ok := params(s); ok {
			t.Errorf("accepted ambiguous parameters: %q", s)
		}
	}
}
