package main

import (
	"errors"
	"os"
)

// Phone access controls. None of these are in allowedRemoteMethods: only the
// desktop window can turn the bridge on, pair a phone or unpair one.

// MobileStatus is what the Phone access settings page shows.
type MobileStatus struct {
	Enabled   bool           `json:"enabled"`
	Running   bool           `json:"running"`
	Disabled  bool           `json:"disabled"` // ASG_MOBILE_ADDR=off
	Error     string         `json:"error,omitempty"`
	Port      int            `json:"port"`
	Addresses []string       `json:"addresses"`
	Devices   []MobileDevice `json:"devices"`
}

func mobileAddr() string { return os.Getenv("ASG_MOBILE_ADDR") }

// startMobileIfEnabled starts the bridge at launch only if the user turned
// phone access on; it is never on by default.
func (a *App) startMobileIfEnabled() {
	a.setMu.Lock()
	on := a.settings.MobileAccess
	a.setMu.Unlock()
	if on {
		_ = a.startNetwork()
	}
}

// startNetwork starts the bridge if it is not running.
func (a *App) startNetwork() error {
	a.netMu.Lock()
	defer a.netMu.Unlock()
	if a.netBridge != nil {
		return nil
	}
	addr := mobileAddr()
	if addr == "off" {
		a.netErr = "Phone access is turned off by ASG_MOBILE_ADDR=off."
		return errors.New(a.netErr)
	}
	nb := newNetworkBridge(a, a.mobile, addr)
	if err := nb.start(); err != nil {
		a.netErr = "Could not listen for phones: " + err.Error()
		return errors.New(a.netErr)
	}
	a.netErr = ""
	a.netBridge = nb
	return nil
}

func (a *App) stopNetwork() {
	a.netMu.Lock()
	nb := a.netBridge
	a.netBridge = nil
	a.netMu.Unlock()
	if nb != nil {
		nb.stop()
	}
	if a.mobile != nil {
		a.mobile.cancelPairing()
	}
}

func (a *App) MobileStatus() MobileStatus {
	a.setMu.Lock()
	on := a.settings.MobileAccess
	a.setMu.Unlock()
	a.netMu.Lock()
	nb, netErr := a.netBridge, a.netErr
	a.netMu.Unlock()
	st := MobileStatus{Enabled: on, Running: nb != nil, Disabled: mobileAddr() == "off", Error: netErr, Devices: a.mobile.list(), Addresses: []string{}}
	if nb != nil {
		st.Port = nb.port
		st.Addresses = localIPv4s(nb.port)
	}
	return st
}

// SetMobileAccess turns phone access on or off and remembers the choice.
func (a *App) SetMobileAccess(on bool) (MobileStatus, error) {
	a.setMu.Lock()
	a.settings.MobileAccess = on
	s := a.settings
	a.setMu.Unlock()
	if err := saveSettings(s); err != nil {
		return a.MobileStatus(), err
	}
	var err error
	if on {
		err = a.startNetwork()
	} else {
		a.stopNetwork()
		a.netMu.Lock()
		a.netErr = ""
		a.netMu.Unlock()
	}
	return a.MobileStatus(), err
}

// StartMobilePairing shows a fresh one-time code for a phone to enter.
func (a *App) StartMobilePairing() (PairingCode, error) {
	a.netMu.Lock()
	running := a.netBridge != nil
	a.netMu.Unlock()
	if !running {
		return PairingCode{}, errors.New("turn on phone access first")
	}
	return a.mobile.startPairing()
}

func (a *App) CancelMobilePairing() { a.mobile.cancelPairing() }

// RevokeMobileDevice unpairs a phone and drops its open connections.
func (a *App) RevokeMobileDevice(id string) (MobileStatus, error) {
	if !a.mobile.revoke(id) {
		return a.MobileStatus(), errors.New("that phone is not paired")
	}
	a.netMu.Lock()
	nb := a.netBridge
	a.netMu.Unlock()
	if nb != nil {
		nb.disconnect(id)
	}
	return a.MobileStatus(), nil
}
