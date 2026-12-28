package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/navanchauhan/exemplar-public/internal/porter"
	"github.com/navanchauhan/exemplar-public/internal/store"
	webhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
)

func (s *Server) deliveryRoutes() {
	s.mux.HandleFunc("GET /api/v1/subscriptions", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		out, err := s.st.Webhooks("", string(s.key))
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"subscriptions": out})
	}))
	s.mux.HandleFunc("DELETE /api/v1/subscriptions/{subscription}", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("subscription")
		defer s.keys.lock("hook:" + id)()
		if err := s.st.StopWebhook(id, ""); err != nil {
			return err
		}
		return reply(w, 200, map[string]bool{"ok": true})
	}))
}

// A loopback test receiver can only be enabled for a local-only server.
// No DNS, redirects, environment proxy or implicit local exceptions.
func (s *Server) twinURL(u *url.URL) bool {
	a, _, err := net.SplitHostPort(s.cfg.Addr)
	return err == nil && a == "127.0.0.1" && s.cfg.URL == "http://"+s.cfg.Addr &&
		u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "" && s.cfg.EventTwin == "http://"+u.Host
}

var extraReserved = []netip.Prefix{
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("3fff::/20"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"), netip.MustParsePrefix("fec0::/10"),
}

func publicDestination(ip net.IP) bool {
	if ip == nil || !porter.Public(ip) {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	for _, block := range extraReserved {
		if block.Contains(addr) {
			return false
		}
	}
	if addr.Is6() && addr.As16()[0]&0xe0 != 0x20 {
		return false
	}
	return true
}
func (s *Server) callback(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || u.User != nil || u.Hostname() == "" || strings.ContainsAny(raw, "#\\\t\r\n ") {
		return nil, false
	}
	if s.twinURL(u) {
		return u, true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if u.Scheme != "https" || u.Port() != "" && u.Port() != "443" || strings.Contains(host, "%") ||
		host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".ts.net") {
		return nil, false
	}
	if ip := net.ParseIP(host); ip != nil {
		if !publicDestination(ip) {
			return nil, false
		}
	} else if !hostPart.MatchString(host) || !strings.Contains(host, ".") {
		return nil, false
	}
	return u, true
}
func signedRequest(r *http.Request, sub, ident string, body []byte, keys []string) error {
	now := time.Now()
	var sigs []string
	for _, secret := range keys {
		h, err := webhooks.NewWebhook(secret)
		if err != nil {
			return err
		}
		sig, err := h.Sign(ident, now, body)
		if err != nil {
			return err
		}
		sigs = append(sigs, sig)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("webhook-id", ident)
	r.Header.Set("webhook-timestamp", strconv.FormatInt(now.Unix(), 10))
	r.Header.Set("webhook-signature", strings.Join(sigs, " "))
	r.Header.Set("X-MCP-Subscription-Id", sub)
	return nil
}

func (s *Server) postEvent(ctx context.Context, v *store.Webhook, ident string, body []byte) (int, []byte, error) {
	u, ok := s.callback(v.Delivery.URL)
	if !ok || len(body) > 256<<10 {
		return 413, nil, errors.New("invalid destination or size")
	}
	local := s.twinURL(u)
	dial := &net.Dialer{Timeout: 3 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return err
		}
		if local && addr == u.Host {
			return nil
		}
		if !local && port == "443" && publicDestination(net.ParseIP(host)) {
			return nil
		}
		return errors.New("non-public address")
	}}
	// Check the actual resolved socket address before connect and keep TLS
	// verification bound to the original URL. Never reuse a prior connection.
	transport := &http.Transport{DialContext: dial.DialContext, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384, TLSHandshakeTimeout: 3 * time.Second}
	client := &http.Client{Timeout: 5 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	keys := []string{v.Delivery.Secret}
	if v.Delivery.Previous != "" && time.Now().Before(v.Delivery.RotateUntil) {
		keys = append(keys, v.Delivery.Previous)
	}
	if err = signedRequest(r, v.ID, ident, body, keys); err != nil {
		return 0, nil, err
	}
	res, err := client.Do(r)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	return res.StatusCode, data, err
}
func (s *Server) challenge(ctx context.Context, v *store.Webhook) *rpcFault {
	nonce := store.NewSecret("")
	body, _ := json.Marshal(map[string]string{"type": "verification", "challenge": nonce})
	status, data, err := s.postEvent(ctx, v, "verify_"+store.NewID(), body)
	var response struct {
		Challenge string `json:"challenge"`
	}
	if err == nil && status >= 200 && status < 300 && json.Unmarshal(data, &response) == nil && subtle.ConstantTimeCompare([]byte(nonce), []byte(response.Challenge)) == 1 {
		return nil
	}
	reason := "challenge_failed"
	if errors.Is(err, context.DeadlineExceeded) {
		reason = "timeout"
	}
	return &rpcFault{-32015, "CallbackEndpointError", map[string]any{"reason": reason}}
}
func (s *Server) subscription(ctx context.Context, p *store.Principal, f store.Feed, in eventArgs, stop bool, position int64, truncated bool) (any, *rpcFault) {
	d := in.Delivery
	_, ok := s.callback(d.URL)
	if !ok || d.Mode != "webhook" {
		return nil, badParams
	}
	identity, _ := json.Marshal([]any{p.ID, f, d.URL})
	id := "sub_" + store.SHA(identity)
	defer s.keys.lock("hook:" + id)()
	token := strings.TrimPrefix(p.ID, "token:")
	if stop {
		if err := s.st.StopWebhook(id, token); err != nil {
			return nil, eventFailure
		}
		return struct{}{}, nil
	}
	secret, prefix := strings.CutPrefix(d.Secret, "whsec_")
	raw, err := base64.StdEncoding.DecodeString(secret)
	if !prefix || err != nil || len(raw) < 24 || len(raw) > 64 || strings.ContainsAny(secret, "\r\n") {
		return nil, badParams
	}
	life := 24 * time.Hour
	if in.TTL != nil {
		if *in.TTL < 1 {
			return nil, badParams
		}
		life = time.Duration(min(*in.TTL, (7*24*time.Hour).Milliseconds())) * time.Millisecond
	}
	v := store.Webhook{ID: id, Feed: f, Agent: p.Agent, Token: token, Position: position, Delivery: store.Destination{Feed: f, URL: d.URL, Secret: d.Secret}}
	prior, err := s.st.Webhooks(id, string(s.key))
	if err != nil {
		return nil, eventFailure
	}
	if len(prior) > 0 {
		old := prior[0]
		v.Position = min(position, old.Position)
		v.Delivery.Verified = old.Delivery.Verified
		if old.Delivery.Secret != d.Secret {
			v.Delivery.Previous, v.Delivery.RotateUntil = old.Delivery.Secret, time.Now().Add(2*time.Minute)
		} else if old.Delivery.RotateUntil.After(time.Now()) {
			v.Delivery.Previous, v.Delivery.RotateUntil = old.Delivery.Previous, old.Delivery.RotateUntil
		}
	}
	if time.Since(v.Delivery.Verified) > 5*time.Minute {
		if !s.verifyLimit.Allow() {
			return nil, quota
		}
		if fault := s.challenge(ctx, &v); fault != nil {
			return nil, fault
		}
		v.Delivery.Verified = time.Now()
	}
	v.Expires = time.Now().UTC().Add(life).Format("2006-01-02T15:04:05.000Z")
	if err = s.st.SaveWebhook(p, &v, string(s.key)); err != nil {
		if e, ok := err.(*store.Err); ok && e.Status == 429 {
			return nil, quota
		}
		return nil, notAllowed
	}
	return map[string]any{"id": id, "refreshBefore": v.Expires, "cursor": s.eventCursor(p, f, v.Position), "truncated": truncated}, nil
}

// RunDeliveries is tied to the serving process lifetime. At most four
// outbound requests run at once, without holding database transactions.
func (s *Server) RunDeliveries(ctx context.Context) {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		ids, err := s.st.DueSubscriptions()
		if err != nil {
			continue
		}
		var workers sync.WaitGroup
		jobs := make(chan string, len(ids))
		for _, id := range ids {
			jobs <- id
		}
		close(jobs)
		for range min(4, len(ids)) {
			workers.Go(func() {
				for id := range jobs {
					if ctx.Err() != nil {
						return
					}
					s.deliver(ctx, id)
				}
			})
		}
		workers.Wait()
	}
}
func (s *Server) deliver(ctx context.Context, id string) {
	defer s.keys.lock("hook:" + id)()
	hooks, err := s.st.Webhooks(id, string(s.key))
	if err != nil {
		return
	}
	if len(hooks) == 0 {
		s.st.StopWebhook(id, "")
		return
	}
	v := hooks[0]
	p := v.Principal
	batch, err := s.st.Signals(p, v.Feed, v.Position, 10, "")
	if err != nil {
		return
	}
	for _, x := range batch.Rows {
		if ctx.Err() != nil || v.Expires <= store.Now() || s.st.Enter(p, x.Place) != nil {
			return
		}
		if strings.HasPrefix(x.Kind, "order.") {
			if _, err := s.st.Order(p, x.Ref); err != nil {
				return
			}
		}
		body, err := json.Marshal(s.occurrence(p, v.Feed, x))
		if err != nil {
			return
		}
		status, _, err := s.postEvent(ctx, &v, x.ID, body)
		if ctx.Err() != nil {
			return
		}
		if err != nil || status < 200 || status >= 300 {
			if status == 410 || status == 413 || v.Failures >= 4 {
				s.st.StopWebhook(id, v.Token)
			} else {
				wait := time.Second << v.Failures
				s.st.AdvanceWebhook(id, v.Position, v.Failures+1, time.Now().Add(wait))
			}
			return
		}
		if err := s.st.AdvanceWebhook(id, x.Number, 0, time.Now()); err != nil {
			return
		}
		v.Position, v.Failures = x.Number, 0
	}
	if v.Position < batch.Cursor {
		s.st.AdvanceWebhook(id, batch.Cursor, 0, time.Now())
	}
}
