package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kxngHADES/asg-harness/internal/agent"
	"github.com/kxngHADES/asg-harness/internal/config"
)

func testDesktopApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("ASG_HOME", t.TempDir())
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	a := NewApp(agent.NewApp(cfg))
	if err := a.store.Init(); err != nil {
		t.Fatalf("store.Init: %v", err)
	}
	return a
}

// testBridge serves a bridge for a, pairs one device and returns its token.
func testBridge(t *testing.T, a *App) (*networkBridge, *httptest.Server, string) {
	t.Helper()
	nb := newNetworkBridge(a, a.mobile, "127.0.0.1:0")
	a.netBridge = nb
	ts := httptest.NewServer(nb.routes())
	t.Cleanup(ts.Close)
	pc, err := a.mobile.startPairing()
	if err != nil {
		t.Fatalf("startPairing: %v", err)
	}
	return nb, ts, pairDevice(t, ts.URL, pc.Code)
}

func pairDevice(t *testing.T, base, code string) string {
	t.Helper()
	resp, err := http.Post(base+"/api/pair", "application/json", strings.NewReader(`{"code":"`+code+`","name":"Test phone"}`))
	if err != nil {
		t.Fatalf("POST /api/pair: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pair status = %d, want 200", resp.StatusCode)
	}
	var pr pairResponse
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil || pr.Token == "" {
		t.Fatalf("decode pair response: %v %+v", err, pr)
	}
	return pr.Token
}

// do sends a request with an optional bearer token and extra headers.
func do(t *testing.T, method, url, token, body string, hdr map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}

func TestNetworkBridgeInfoAndRPC(t *testing.T) {
	a := testDesktopApp(t)
	_, ts, token := testBridge(t, a)

	// GET /api/info
	resp, err := http.Get(ts.URL + "/api/info")
	if err != nil {
		t.Fatalf("GET /api/info: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("info status = %d, want 200", resp.StatusCode)
	}
	var info networkInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decode info: %v", err)
	}
	if info.App != "asg-desktop" {
		t.Fatalf("info.App = %q, want asg-desktop", info.App)
	}

	// Local-only methods are rejected with 403, even for a paired device.
	for _, m := range []string{"QuitApp", "SaveConfig", "SetMobileAccess", "StartMobilePairing", "RevokeMobileDevice", "MobileStatus"} {
		resp2 := do(t, http.MethodPost, ts.URL+"/api/call/"+m, token, "[]", nil)
		resp2.Body.Close()
		if resp2.StatusCode != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403", m, resp2.StatusCode)
		}
	}

	// Allowed method: NewSession + ListSessions round-trip.
	body := `[{"kind":"chat","mode":"build","title":"From mobile"}]`
	resp3 := do(t, http.MethodPost, ts.URL+"/api/call/NewSession", token, body, nil)
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("NewSession status = %d, want 200", resp3.StatusCode)
	}
	var created SessionMeta
	if err := json.NewDecoder(resp3.Body).Decode(&created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.Title != "From mobile" || created.ID == "" {
		t.Fatalf("unexpected session: %+v", created)
	}

	resp4 := do(t, http.MethodPost, ts.URL+"/api/call/ListSessions", token, "[]", nil)
	defer resp4.Body.Close()
	var list []SessionMeta
	if err := json.NewDecoder(resp4.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("ListSessions = %+v, want session %s", list, created.ID)
	}

	// Model info endpoint is callable over the network.
	resp5 := do(t, http.MethodPost, ts.URL+"/api/call/GetModel", token, "[]", nil)
	defer resp5.Body.Close()
	if resp5.StatusCode != http.StatusOK {
		t.Fatalf("GetModel status = %d, want 200", resp5.StatusCode)
	}
}

func TestNetworkBridgeSSEBroadcast(t *testing.T) {
	a := testDesktopApp(t)
	_, ts, token := testBridge(t, a)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer resp.Body.Close()

	sc := bufio.NewScanner(resp.Body)
	// First line is ": connected"
	if !sc.Scan() || !strings.HasPrefix(sc.Text(), ": connected") {
		t.Fatalf("expected connected comment, got %q", sc.Text())
	}

	a.emit("asg:turn", map[string]any{"session": "s1", "type": "user", "text": "hello from mobile"})

	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") {
			var ev struct {
				Name string         `json:"name"`
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
				t.Fatalf("unmarshal sse: %v", err)
			}
			if ev.Name == "asg:turn" && ev.Data["text"] == "hello from mobile" {
				return
			}
		}
	}
	t.Fatalf("did not receive broadcast event: %v", sc.Err())
}

// GHSA-w4c3-w5h7-cp59: the bridge must not trust a caller for being able to
// reach the port.

func TestNetworkBridgeOffByDefault(t *testing.T) {
	a := testDesktopApp(t)
	if a.settings.MobileAccess {
		t.Fatal("phone access is on in fresh settings")
	}
	a.startMobileIfEnabled()
	defer a.stopNetwork()
	if st := a.MobileStatus(); st.Running || st.Enabled {
		t.Fatalf("bridge started without opt-in: %+v", st)
	}
}

func TestNetworkBridgeRequiresToken(t *testing.T) {
	a := testDesktopApp(t)
	_, ts, _ := testBridge(t, a)
	for _, tok := range []string{"", "not-a-real-token"} {
		for _, r := range []struct{ method, path, body string }{
			{http.MethodGet, "/api/events", ""},
			{http.MethodPost, "/api/call/NewSession", `[{"kind":"chat"}]`},
			{http.MethodPost, "/api/call/Send", `["x","run calc",[],""]`},
			{http.MethodPost, "/api/call/Approve", `["x","y","allow"]`},
		} {
			resp := do(t, r.method, ts.URL+r.path, tok, r.body, nil)
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("%s %s with token %q: status %d, want 401", r.method, r.path, tok, resp.StatusCode)
			}
		}
	}
	if n := len(a.store.ListSessions()); n != 0 {
		t.Fatalf("unauthenticated NewSession created %d sessions", n)
	}
}

func TestNetworkBridgeRejectsBrowsers(t *testing.T) {
	a := testDesktopApp(t)
	_, ts, token := testBridge(t, a)
	for _, hdr := range []map[string]string{
		{"Origin": "https://evil.example"},
		{"Origin": "null"},
		{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors"},
	} {
		// Even a request that somehow carries a valid token is refused.
		resp := do(t, http.MethodPost, ts.URL+"/api/call/ListSessions", token, "[]", hdr)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("headers %v: status %d, want 403", hdr, resp.StatusCode)
		}
		if v := resp.Header.Get("Access-Control-Allow-Origin"); v != "" {
			t.Fatalf("CORS header sent: %q", v)
		}
	}
	resp := do(t, http.MethodOptions, ts.URL+"/api/call/Send", "", "", nil)
	resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("preflight answered: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestNetworkBridgeNoGlobalApprovalFromNetwork(t *testing.T) {
	a := testDesktopApp(t)
	_, ts, token := testBridge(t, a)
	resp := do(t, http.MethodPost, ts.URL+"/api/call/Approve", token, `["s","r","always_global"]`, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("always_global from network: status %d, want 403", resp.StatusCode)
	}
}

func TestPairingCode(t *testing.T) {
	a := testDesktopApp(t)
	nb := newNetworkBridge(a, a.mobile, "127.0.0.1:0")
	ts := httptest.NewServer(nb.routes())
	defer ts.Close()
	post := func(code string) int {
		resp := do(t, http.MethodPost, ts.URL+"/api/pair", "", `{"code":"`+code+`","name":"p"}`, nil)
		resp.Body.Close()
		return resp.StatusCode
	}

	// No pairing window open.
	if s := post("000000"); s != http.StatusConflict {
		t.Fatalf("pair with no window: %d, want 409", s)
	}

	// Wrong guesses close the window, after which even the right code fails.
	pc, _ := a.mobile.startPairing()
	wrong := "000000"
	if pc.Code == wrong {
		wrong = "111111"
	}
	for i := 0; i < pairingMaxTries; i++ {
		if s := post(wrong); s != http.StatusForbidden {
			t.Fatalf("wrong code %d: %d, want 403", i, s)
		}
	}
	if s := post(pc.Code); s == http.StatusOK {
		t.Fatal("right code accepted after too many wrong guesses")
	}

	// A code works once.
	pc, _ = a.mobile.startPairing()
	pairDevice(t, ts.URL, pc.Code)
	if s := post(pc.Code); s == http.StatusOK {
		t.Fatal("pairing code accepted twice")
	}

	// An expired code does not work.
	pc, _ = a.mobile.startPairing()
	a.mobile.now = func() time.Time { return time.Now().Add(pairingCodeTTL + time.Second) }
	if s := post(pc.Code); s == http.StatusOK {
		t.Fatal("expired pairing code accepted")
	}
}

func TestPairedTokensStoredHashed(t *testing.T) {
	a := testDesktopApp(t)
	_, _, token := testBridge(t, a)
	data, err := os.ReadFile(mobileDevicesPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), token) {
		t.Fatal("device token stored in clear")
	}
	// A fresh load of the file still accepts the token.
	if _, ok := newMobileAuth(mobileDevicesPath()).check(token); !ok {
		t.Fatal("token not accepted after reload")
	}
}

func TestRevokeDropsAccess(t *testing.T) {
	a := testDesktopApp(t)
	_, ts, token := testBridge(t, a)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	stream, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	sc := bufio.NewScanner(stream.Body)
	sc.Scan() // ": connected"

	devs := a.mobile.list()
	if len(devs) != 1 {
		t.Fatalf("devices = %+v", devs)
	}
	if _, err := a.RevokeMobileDevice(devs[0].ID); err != nil {
		t.Fatal(err)
	}
	for sc.Scan() {
	}
	if ctx.Err() != nil {
		t.Fatal("event stream stayed open after unpairing")
	}
	resp := do(t, http.MethodPost, ts.URL+"/api/call/ListSessions", token, "[]", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token: status %d, want 401", resp.StatusCode)
	}
}
