package connector

import (
	"errors"

	"github.com/tyro668/avora/internal/lmbp/client"
)

// UpdateStatus never exposes task or connection identities.
type UpdateStatus struct {
	Ready          bool `json:"ready"`
	Active         int  `json:"active"`
	PendingResults int  `json:"pendingResults"`
}

// Protected by Connector.mu (except the shared session gate itself).
type updateBarrier struct {
	sessions client.DrainGate
	draining bool
	requests int // includes early rejection and audit, even if the session vanished
	local    int // direct requests not counted in the session ledger
	writes   int
	unsafe   bool
}

var (
	errUpdating = errors.New("update_in_progress")
	errUnsafe   = errors.New("update_unsafe")
)

func (x *Connector) BeginUpdate() (<-chan struct{}, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.closed {
		return nil, errCoreStopped
	}
	x.update.draining = true
	return x.update.sessions.Begin(), nil
}

func (x *Connector) CancelUpdate() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.closed && x.update.draining {
		x.update.sessions.Cancel()
		x.update.draining = false
		x.update.unsafe = false
	}
}

// CheckUpdate(true) is the commit point, not a promise based on an earlier
// poll. No request, mutation or task.run may cross a successful seal.
func (x *Connector) CheckUpdate(commit bool) (UpdateStatus, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	u := &x.update
	if !u.draining || x.closed || u.unsafe || x.adaptersBlocked != nil || x.storageWarning != "" || (x.base != nil && x.base.Err() != nil) {
		return UpdateStatus{}, errUnsafe
	}
	idle := u.requests == 0 && u.writes == 0
	active, pending, safe := u.sessions.Check(commit && idle)
	if !safe {
		return UpdateStatus{}, errUnsafe
	}
	s := UpdateStatus{Active: max(u.requests, u.local+active), PendingResults: pending, Ready: idle && active == 0 && pending == 0}
	if commit && s.Ready {
		x.closed = true
	}
	return s, nil
}

func (x *Connector) endRequest(local bool) {
	x.mu.Lock()
	x.update.requests--
	if local {
		x.update.local--
	}
	x.mu.Unlock()
	x.reqs.Done()
}

func (x *Connector) endMutation() {
	x.mu.Lock()
	x.update.writes--
	x.mu.Unlock()
	x.muts.Done()
}
