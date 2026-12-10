package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultNetworkPort is the LAN port the desktop app listens on for mobile
	// clients (HTTP JSON/SSE API + UDP discovery).
	DefaultNetworkPort = 7789
	discoverProbe      = "ASG_DISCOVER"
)

// maxCallBody caps a POST /api/call body (images sent from the phone included).
const maxCallBody = 64 << 20

// networkBridge exposes the live desktop App to paired mobile clients on the
// local network so chats, streaming turns, approvals, and sessions stay in
// sync. It is off until the user turns on phone access, and every API call and
// the event stream need a device token issued by pairing (pairing.go).
type networkBridge struct {
	app  *App
	auth *mobileAuth
	addr string
	port int

	srv *http.Server
	udp *net.UDPConn

	mu      sync.Mutex
	clients map[*sseClient]struct{}
}

type sseClient struct {
	ch     chan []byte
	device string
	kick   chan struct{} // closed when the device is unpaired
}

// allowedRemoteMethods restricts which exported App methods a paired network
// client may invoke via POST /api/call/{name}. Native OS dialogs, QuitApp,
// settings, config and the phone-access / pairing controls stay local.
var allowedRemoteMethods = map[string]bool{
	"Bootstrap":            true,
	"ListSessions":         true,
	"NewSession":           true,
	"OpenSession":          true,
	"Send":                 true,
	"Stop":                 true,
	"Approve":              true,
	"Answer":               true,
	"RenameSession":        true,
	"PinSession":           true,
	"SetSessionMode":       true,
	"MoveSessionToProject": true,
	"DeleteSession":        true,
	"ListProjects":         true,
	"ListArtifacts":        true,
	"ArtifactView":         true,
	"GetModel":             true,
	"SetModel":             true,
	"ListModels":           true,
	"RenderMarkdown":       true,
	"ListDomains":          true,
	"SetSessionTrack":      true,
	"SetDefaultTrack":      true,
	// The phone can watch and stop computer use, but not change its settings.
	"ComputerInfo":   true,
	"ComputerPause":  true,
	"ComputerResume": true,
	"ComputerStop":   true,
}

type networkInfo struct {
	App       string   `json:"app"`
	Hostname  string   `json:"hostname"`
	OS        string   `json:"os"`
	Version   string   `json:"version"`
	Port      int      `json:"port"`
	Provider  string   `json:"provider"`
	Model     string   `json:"model"`
	Addresses []string `json:"addresses"`
	// Pairing tells clients the API needs a device token from /api/pair.
	Pairing bool `json:"pairing"`
}

func newNetworkBridge(app *App, auth *mobileAuth, addr string) *networkBridge {
	if addr == "" {
		addr = fmt.Sprintf(":%d", DefaultNetworkPort)
	}
	if auth == nil {
		auth = newMobileAuth("")
	}
	return &networkBridge{
		app:     app,
		auth:    auth,
		addr:    addr,
		clients: map[*sseClient]struct{}{},
	}
}

func (n *networkBridge) start() error {
	ln, err := net.Listen("tcp", n.addr)
	if err != nil {
		return err
	}
	if ta, ok := ln.Addr().(*net.TCPAddr); ok {
		n.port = ta.Port
	}
	n.srv = &http.Server{
		Handler:           n.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		_ = n.srv.Serve(ln)
	}()
	n.startUDP()
	return nil
}

func (n *networkBridge) stop() {
	if n.udp != nil {
		_ = n.udp.Close()
	}
	// End open event streams first: Shutdown does not cancel them.
	n.mu.Lock()
	for c := range n.clients {
		close(c.kick)
		delete(n.clients, c)
	}
	n.mu.Unlock()
	if n.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := n.srv.Shutdown(ctx); err != nil {
			_ = n.srv.Close()
		}
	}
}

func (n *networkBridge) startUDP() {
	if n.port == 0 {
		return
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: n.port})
	if err != nil {
		return
	}
	n.udp = conn
	go func() {
		buf := make([]byte, 512)
		for {
			k, raddr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if strings.TrimSpace(string(buf[:k])) != discoverProbe {
				continue
			}
			b, err := json.Marshal(n.info())
			if err == nil {
				_, _ = conn.WriteToUDP(b, raddr)
			}
		}
	}()
}

func (n *networkBridge) broadcast(name string, data any) {
	b, err := json.Marshal(map[string]any{"name": name, "data": data})
	if err != nil {
		return
	}
	n.mu.Lock()
	for c := range n.clients {
		select {
		case c.ch <- b:
		default:
		}
	}
	n.mu.Unlock()
}

// disconnect drops the live event streams of an unpaired device.
func (n *networkBridge) disconnect(device string) {
	n.mu.Lock()
	for c := range n.clients {
		if c.device == device {
			close(c.kick)
			delete(n.clients, c)
		}
	}
	n.mu.Unlock()
}

func (n *networkBridge) info() networkInfo {
	host, _ := os.Hostname()
	mi := n.app.modelInfo()
	return networkInfo{
		App:       "asg-desktop",
		Hostname:  host,
		OS:        osName(),
		Version:   version,
		Port:      n.port,
		Provider:  mi.Provider,
		Model:     mi.Model,
		Addresses: localIPv4s(n.port),
		Pairing:   true,
	}
}

func (n *networkBridge) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(n.info())
	})
	mux.HandleFunc("POST /api/pair", n.handlePair)
	mux.HandleFunc("GET /api/events", n.requireDevice(n.handleEvents))
	mux.HandleFunc("POST /api/call/{name}", n.requireDevice(n.handleCall))
	return rejectBrowsers(mux)
}

type deviceKey struct{}

// requireDevice lets a request through only with a valid paired-device token
// in "Authorization: Bearer <token>".
func (n *networkBridge) requireDevice(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		var device string
		if ok {
			device, ok = n.auth.check(token)
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="asg-desktop"`)
			http.Error(w, "this device is not paired with ASG Desktop", http.StatusUnauthorized)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), deviceKey{}, device)))
	}
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(h[len(prefix):]), true
}

type pairRequest struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type pairResponse struct {
	Token  string       `json:"token"`
	Device MobileDevice `json:"device"`
}

func (n *networkBridge) handlePair(w http.ResponseWriter, r *http.Request) {
	var req pairRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "bad pairing request", http.StatusBadRequest)
		return
	}
	token, dev, err := n.auth.pair(req.Code, req.Name)
	if err != nil {
		status := http.StatusForbidden
		if errors.Is(err, errNoPairing) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	n.app.emitLocal("asg:mobile", n.app.MobileStatus())
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(pairResponse{Token: token, Device: dev})
}

func (n *networkBridge) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	device, _ := r.Context().Value(deviceKey{}).(string)
	c := &sseClient{ch: make(chan []byte, 256), device: device, kick: make(chan struct{})}
	n.mu.Lock()
	n.clients[c] = struct{}{}
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.clients, c)
		n.mu.Unlock()
	}()

	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c.kick:
			return
		case <-ping.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case b := <-c.ch:
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}

func (n *networkBridge) handleCall(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !allowedRemoteMethods[name] {
		http.Error(w, fmt.Sprintf("method %q is not available over the network", name), http.StatusForbidden)
		return
	}
	var raw []json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCallBody)).Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := checkRemoteArgs(name, raw); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	out, err := invokeRemote(n.app, name, raw)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

// checkRemoteArgs holds back what a phone may not decide on its own. A
// permission gate answered from the network covers this session at most:
// "always allow everywhere" has to be chosen at the computer.
func checkRemoteArgs(name string, raw []json.RawMessage) error {
	if name == "Approve" && len(raw) == 3 {
		var decision string
		if err := json.Unmarshal(raw[2], &decision); err == nil && decision == "always_global" {
			return errors.New("allowing a tool everywhere can only be chosen on the computer")
		}
	}
	return nil
}

// rejectBrowsers refuses anything a web page could send. The phone app is a
// native HTTP client and sends neither Origin nor Sec-Fetch-* headers;
// browsers add them to cross-site requests, so a page on the internet (or a
// DNS-rebinding page) cannot drive the bridge. No CORS headers are ever sent.
func rejectBrowsers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Sec-Fetch-Mode") != "" {
			http.Error(w, "browser requests are not accepted", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodOptions {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func invokeRemote(app *App, name string, raw []json.RawMessage) ([]byte, error) {
	m := reflect.ValueOf(app).MethodByName(name)
	if !m.IsValid() {
		return nil, fmt.Errorf("no method %s", name)
	}
	t := m.Type()
	if len(raw) != t.NumIn() {
		return nil, fmt.Errorf("%s takes %d arguments, got %d", name, t.NumIn(), len(raw))
	}
	args := make([]reflect.Value, t.NumIn())
	for i := range args {
		v := reflect.New(t.In(i))
		if err := json.Unmarshal(raw[i], v.Interface()); err != nil {
			return nil, fmt.Errorf("argument %d: %w", i, err)
		}
		args[i] = v.Elem()
	}
	res := m.Call(args)
	var values []any
	for _, v := range res {
		if v.Type() == reflect.TypeOf((*error)(nil)).Elem() {
			if !v.IsNil() {
				return nil, v.Interface().(error)
			}
			continue
		}
		values = append(values, v.Interface())
	}
	switch len(values) {
	case 0:
		return []byte("null"), nil
	case 1:
		return json.Marshal(values[0])
	default:
		if len(values) > 1 {
			return json.Marshal(values)
		}
	}
	return nil, errors.New("unreachable")
}

func localIPv4s(port int) []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, fmt.Sprintf("%s:%d", ip.String(), port))
		}
	}
	return out
}

func osName() string {
	return os.Getenv("OS")
}
