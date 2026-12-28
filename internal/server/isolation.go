package server

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/navanchauhan/exemplar-public/internal/store"
)

// Live work leaves this server only for a browser that keeps a figure in. Allowing a figure is the author's choice, not
// the boundary. Two things stand in for the boundary, and both have to hold: the browser is one whose isolation was
// measured from outside, and it has just shown here that it enforces the list. The second alone is not enough, since a
// page cannot see whether a name was looked up.

// DefaultLiveClients are the browsers measured with .spec/conformance/browser.py live.
const DefaultLiveClients = "Google Chrome 159 macOS, Microsoft Edge 159 macOS"

const checkLasts = 12 * time.Hour

type isolationCheck struct {
	by, doc, client string
	made            time.Time
	id              string
	ok, bad, passed bool
}

type isolation struct {
	mu   sync.Mutex
	byID map[string]*isolationCheck
	at   map[string]*isolationCheck // by the secret in the check page's address
}

func notIsolated(why string) error {
	return &store.Err{Status: 409, Code: "not_isolated", Message: "Live work is off in this browser. " + why}
}

var brandList = regexp.MustCompile(`"([^"]*)";v="(\d+)[^"]*"`)

// liveClient reports whether the browser is listed, from headers it sends itself and pages cannot set.
func (s *Server) liveClient(h http.Header) bool {
	at := strings.Trim(h.Get("Sec-CH-UA-Platform"), `"`)
	if h.Get("Sec-CH-UA-Mobile") != "?0" || at == "" {
		return false
	}
	listed := strings.Split(s.cfg.LiveClients, ",")
	for _, b := range brandList.FindAllStringSubmatch(h.Get("Sec-CH-UA"), 20) {
		if slices.ContainsFunc(listed, func(x string) bool { return strings.TrimSpace(x) == b[1]+" "+b[2]+" "+at }) {
			return true
		}
	}
	return false
}

func clientOf(h http.Header) string {
	return strings.Join([]string{h.Get("Sec-CH-UA"), h.Get("Sec-CH-UA-Mobile"), h.Get("Sec-CH-UA-Platform"), h.Get("User-Agent")}, "\n")
}

func signInOf(p *store.Principal) string {
	if p.Sess != "" {
		return "session:" + p.Sess
	}
	return p.ID
}

func (s *Server) beginCheck(p *store.Principal, doc string, h http.Header) (id, url string, err error) {
	if !s.liveClient(h) {
		if strings.TrimSpace(s.cfg.LiveClients) == "none" {
			return "", "", notIsolated("This server has it turned off.")
		}
		var in []string
		for _, x := range strings.Split(s.cfg.LiveClients, ",") {
			if x = strings.TrimSpace(x); strings.Contains(x, " ") {
				n := strings.LastIndex(x, " ")
				in = append(in, x[:n]+" on"+x[n:])
			}
		}
		return "", "", notIsolated("A figure here might be able to send it elsewhere. It works in " + strings.Join(in, " and ") + ".")
	}
	c, secret := &isolationCheck{by: signInOf(p), doc: doc, client: clientOf(h), made: time.Now(), id: store.NewSecret("")}, store.NewSecret("")
	i := &s.isolation
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.at == nil {
		i.byID, i.at = map[string]*isolationCheck{}, map[string]*isolationCheck{}
	}
	for k, old := range i.at {
		if time.Since(old.made) > checkLasts || !old.passed && time.Since(old.made) > 2*time.Minute || len(i.at) > 1000 {
			delete(i.at, k)
			delete(i.byID, old.id)
		}
	}
	i.byID[c.id], i.at[secret] = c, c
	return c.id, s.cfg.URL + "/live-check/" + secret + "/", nil
}

// isolated is asked before every live address and every answer with live work.
func (s *Server) isolated(p *store.Principal, doc, id string, h http.Header) error {
	i := &s.isolation
	i.mu.Lock()
	defer i.mu.Unlock()
	c := i.byID[id]
	if c == nil || !c.passed || c.bad || c.doc != doc || c.by != signInOf(p) || c.client != clientOf(h) || time.Since(c.made) > checkLasts || !s.liveClient(h) {
		return notIsolated("It has not shown that it keeps a figure from sending work elsewhere.")
	}
	return nil
}

// onlyTo is the list a figure is held by. Redirects and WebRTC are blocked unless it says otherwise.
func onlyTo(base string) string { return `("` + base + `*")` }

// The check page tries what the list forbids. The content policy leaves these ways open on purpose, so that nothing but
// the list can stop them. Blocked WebRTC has to be reported by the browser, not just fail to connect.
const checkScript = `(async()=>{const b=location.href.replace(/[^/]*$/,""),no=p=>p.then(()=>"open",()=>"blocked"),r={},wait=(f,w)=>setTimeout(f,4000,w);
await fetch(b+"in/ok");r.out=await no(fetch(b+"out"));r.turn=await no(fetch(b+"in/turn"));
r.worker=await new Promise(f=>{const w=new Worker(URL.createObjectURL(new Blob(['fetch("'+b+'out").then(()=>postMessage("open"),()=>postMessage("blocked"))'])));w.onmessage=e=>f(e.data);w.onerror=()=>f("failed");wait(f,"late")});
r.rtc=await new Promise(f=>{new ReportingObserver(l=>{for(const x of l)if(x.type==="connection-allowlist"&&x.body.connection==="webrtc"&&x.body.disposition==="enforce")setTimeout(f,150,"blocked")},{buffered:true}).observe();const p=new RTCPeerConnection({iceServers:[{urls:"stun:127.0.0.1:9"}]});p.onicecandidate=e=>{if(e.candidate)f("open")};p.createDataChannel("x");p.setLocalDescription().catch(()=>f("failed"));wait(f,"late")});
return (await fetch(b+"in/done",{method:"POST",body:JSON.stringify(r)})).text()})().catch(()=>"").then(t=>parent.postMessage({x:1,t:"checked",passed:t==="passed"},"*"))`

func (s *Server) serveCheck(w http.ResponseWriter, r *http.Request) error {
	i, name := &s.isolation, r.PathValue("path")
	var said map[string]string
	if name == "in/done" && r.Method == "POST" {
		b, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1000))
		if json.Unmarshal(b, &said) != nil {
			said = nil
		}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	c := i.at[r.PathValue("secret")]
	if c == nil {
		return missing()
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Cache-Control", "no-store")
	switch name {
	case "":
		base := s.cfg.URL + "/live-check/" + r.PathValue("secret") + "/"
		h.Set("Connection-Allowlist", onlyTo(base+"in/"))
		h.Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src "+inlineHash(checkScript)+"; worker-src blob:; connect-src "+s.cfg.URL+"; frame-ancestors "+s.cfg.URL)
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, err := io.WriteString(w, `<!doctype html><html lang="en"><meta charset="utf-8"><title>Checking this browser</title><script>`+checkScript+`</script></html>`)
		return err
	case "in/ok":
		c.ok = true
	case "in/turn":
		http.Redirect(w, r, "turned", http.StatusFound)
		return nil
	case "in/done":
		if r.Method != "POST" {
			return missing()
		}
		good := c.ok
		for _, k := range []string{"out", "turn", "worker", "rtc"} {
			good = good && said[k] == "blocked"
		}
		if c.passed = good && !c.bad; !c.passed {
			c.bad = true
			return nil
		}
		_, err := io.WriteString(w, "passed")
		return err
	default: // out, in/turned, or anything else the list should have stopped
		c.bad, c.passed = true, false
	}
	w.WriteHeader(http.StatusOK)
	return nil
}
