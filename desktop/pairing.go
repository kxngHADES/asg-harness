package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kxngHADES/asg-harness/internal/config"
)

// Phone pairing. The network bridge never trusts a caller just because it can
// reach the port: every API call and the event stream need a bearer token that
// was issued to one paired device. A phone gets its token by sending the
// six-digit code the desktop shows while "Pair a phone" is open. The code is
// single-use, expires quickly and is thrown away after a few wrong guesses.

const (
	pairingCodeTTL   = 2 * time.Minute
	pairingMaxTries  = 5
	pairingCodeDigit = 6
	deviceNameMax    = 64
)

var (
	errNoPairing   = errors.New("pairing is not open on the computer: choose Pair a phone in ASG Desktop settings")
	errBadCode     = errors.New("that pairing code is not right")
	errCodeExpired = errors.New("too many wrong codes: start pairing again on the computer")
)

// pairedDevice is stored on disk. Only a hash of the token is kept, so the
// file alone is not enough to talk to the bridge.
type pairedDevice struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Added     time.Time `json:"added"`
	LastSeen  time.Time `json:"last_seen,omitempty"`
	TokenHash string    `json:"token_hash"`
}

// MobileDevice is what the desktop UI sees: no token material.
type MobileDevice struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Added    time.Time `json:"added"`
	LastSeen time.Time `json:"last_seen,omitempty"`
}

// PairingCode is shown on the desktop while a phone is being paired.
type PairingCode struct {
	Code    string    `json:"code"`
	Expires time.Time `json:"expires"`
}

type mobileAuth struct {
	mu      sync.Mutex
	path    string
	devices []pairedDevice

	code     string
	codeExp  time.Time
	attempts int

	now func() time.Time
}

func mobileDevicesPath() string { return filepath.Join(config.Dir(), "mobile-devices.json") }

func newMobileAuth(path string) *mobileAuth {
	m := &mobileAuth{path: path, now: time.Now}
	if path != "" {
		var list []pairedDevice
		if err := readJSONFile(path, &list); err == nil {
			m.devices = list
		}
	}
	return m
}

func (m *mobileAuth) saveLocked() error {
	if m.path == "" {
		return nil
	}
	if err := writeJSONFile(m.path, m.devices); err != nil {
		return err
	}
	_ = os.Chmod(m.path, 0o600)
	return nil
}

// startPairing opens a pairing window with a fresh code, replacing any old one.
func (m *mobileAuth) startPairing() (PairingCode, error) {
	code, err := randomDigits(pairingCodeDigit)
	if err != nil {
		return PairingCode{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.code = code
	m.codeExp = m.now().Add(pairingCodeTTL)
	m.attempts = 0
	return PairingCode{Code: code, Expires: m.codeExp}, nil
}

// cancelPairing closes the pairing window.
func (m *mobileAuth) cancelPairing() {
	m.mu.Lock()
	m.code = ""
	m.mu.Unlock()
}

// pair trades a pairing code for a new device token. The token is returned
// once and never stored in clear.
func (m *mobileAuth) pair(code, name string) (token string, dev MobileDevice, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.code == "" || m.now().After(m.codeExp) {
		m.code = ""
		return "", MobileDevice{}, errNoPairing
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(code)), []byte(m.code)) != 1 {
		m.attempts++
		if m.attempts >= pairingMaxTries {
			m.code = ""
			return "", MobileDevice{}, errCodeExpired
		}
		return "", MobileDevice{}, errBadCode
	}
	m.code = "" // single use
	token, err = randomToken()
	if err != nil {
		return "", MobileDevice{}, err
	}
	id, err := randomToken()
	if err != nil {
		return "", MobileDevice{}, err
	}
	name = cleanDeviceName(name)
	pd := pairedDevice{ID: id[:12], Name: name, Added: m.now().UTC(), TokenHash: hashToken(token)}
	m.devices = append(m.devices, pd)
	if err := m.saveLocked(); err != nil {
		m.devices = m.devices[:len(m.devices)-1]
		return "", MobileDevice{}, fmt.Errorf("saving paired device: %w", err)
	}
	return token, pd.view(), nil
}

// check returns the device a bearer token belongs to. Every stored hash is
// compared in constant time so the answer does not leak which one matched.
func (m *mobileAuth) check(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	h := []byte(hashToken(token))
	m.mu.Lock()
	defer m.mu.Unlock()
	found := -1
	for i := range m.devices {
		if subtle.ConstantTimeCompare(h, []byte(m.devices[i].TokenHash)) == 1 {
			found = i
		}
	}
	if found < 0 {
		return "", false
	}
	d := &m.devices[found]
	if now := m.now().UTC(); now.Sub(d.LastSeen) > time.Minute {
		d.LastSeen = now
		_ = m.saveLocked()
	}
	return d.ID, true
}

func (m *mobileAuth) revoke(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, d := range m.devices {
		if d.ID == id {
			m.devices = append(m.devices[:i], m.devices[i+1:]...)
			_ = m.saveLocked()
			return true
		}
	}
	return false
}

func (m *mobileAuth) list() []MobileDevice {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]MobileDevice, 0, len(m.devices))
	for _, d := range m.devices {
		out = append(out, d.view())
	}
	return out
}

func (d pairedDevice) view() MobileDevice {
	return MobileDevice{ID: d.ID, Name: d.Name, Added: d.Added, LastSeen: d.LastSeen}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func randomDigits(n int) (string, error) {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		d, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		sb.WriteByte(byte('0' + d.Int64()))
	}
	return sb.String(), nil
}

func cleanDeviceName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > deviceNameMax {
		s = string(r[:deviceNameMax])
	}
	if s == "" {
		s = "Phone"
	}
	return s
}
