package native

import (
	"errors"
	"regexp"
	"sync"
	"time"

	"github.com/tyro668/avora/internal/connector"
	"github.com/tyro668/avora/internal/lmbp"
)

// Ordinary calls take this read lock before runtime.Lock, including paths
// that release runtime.Lock for network or disk I/O. Commit joins them
// without holding runtime.Lock, then revalidates ownership and readiness.
var ffi sync.RWMutex

// Lifecycle/configuration calls cannot straddle a successful prepare. Only
// known read operations may continue during a drain (including live polling).
func enterCall(action string) (leave func(), ok bool) {
	ffi.RLock()
	switch action {
	case "status", "connections_list", "audit_list", "usage_stats", "list_adapters", "pair_status", "backends", "live_tasks":
		return ffi.RUnlock, true
	}
	runtime.Lock()
	defer runtime.Unlock()
	if runtime.update != nil {
		ffi.RUnlock()
		return nil, false
	}
	runtime.writers++
	return func() {
		runtime.Lock()
		runtime.writers--
		runtime.Unlock()
		ffi.RUnlock()
	}, true
}

const drainTimeout = 10 * time.Minute

var transactionID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Machine-readable reason codes; presentation belongs to the caller.
var (
	errInvalidUpdate = errors.New("update_invalid_transaction")
	errUpdateBusy    = errors.New("update_busy")
	errUpdateUnsafe  = errors.New("update_unsafe")
	errUpdateExpired = errors.New("update_expired")
	errUpdateStop    = errors.New("update_stop_failed")
)

type updateLease struct {
	id       string
	deadline time.Time
	done     chan struct{}
}

func updateCall(raw, action string) string {
	var req map[string]string
	if lmbp.DecodeJSON([]byte(raw), &req) != nil || len(req) != 2 || req["action"] != action || !transactionID.MatchString(req["transaction"]) {
		return result(nil, errInvalidUpdate)
	}
	if action == "commit_update_stop" {
		ffi.Lock()
		defer ffi.Unlock()
	}
	runtime.Lock()
	defer runtime.Unlock()
	id := req["transaction"]
	if runtime.update == nil {
		if action == "commit_update_stop" && runtime.committed == id && runtime.core == nil {
			return result(connector.UpdateStatus{Ready: true}, nil)
		}
		if prior, used := runtime.retired[id]; used {
			if action == "cancel_update" && prior == nil {
				return result(connector.UpdateStatus{}, nil)
			}
			if prior != nil {
				return result(nil, prior)
			}
			return result(nil, errInvalidUpdate)
		}
		if action != "prepare_update" {
			return result(nil, errInvalidUpdate)
		}
		if err := prepareLocked(id); err != nil {
			return result(nil, err)
		}
	}
	lease := runtime.update
	if lease.id != id {
		return result(nil, errInvalidUpdate)
	}
	if action == "cancel_update" {
		abandonLocked(nil)
		return result(connector.UpdateStatus{}, nil)
	}
	if !time.Now().Before(lease.deadline) {
		abandonLocked(errUpdateExpired)
		return result(nil, errUpdateExpired)
	}
	commit := action == "commit_update_stop"
	status, err := runtime.core.CheckUpdate(commit)
	if err != nil {
		abandonLocked(errUpdateUnsafe)
		return result(nil, errUpdateUnsafe)
	}
	if commit {
		if !status.Ready {
			return result(nil, errors.New("update_not_ready"))
		}
		close(lease.done)
		runtime.update = nil
		runtime.retired[id] = errUpdateStop
		if !stopForUpdateLocked() {
			return result(nil, errUpdateStop)
		}
		runtime.retired[id] = errInvalidUpdate // committed transactions cannot be cancelled
		runtime.committed = id
	}
	return result(status, nil)
}

func prepareLocked(id string) error {
	if runtime.core == nil || runtime.cancel == nil || runtime.lock == nil || runtime.audit == nil || runtime.auditStop == nil || runtime.uncertain || runtime.storageWarn != "" {
		return errUpdateUnsafe
	}
	if runtime.writers != 0 || runtime.prepareCancel != nil || runtime.login != nil {
		return errUpdateBusy
	}
	for _, p := range runtime.pairs {
		switch p.state {
		case "consent", "approving", "pending":
			return errUpdateBusy
		}
	}
	failed, err := runtime.core.BeginUpdate()
	if err != nil {
		return errUpdateUnsafe
	}
	lease := &updateLease{id: id, deadline: time.Now().Add(drainTimeout), done: make(chan struct{})}
	runtime.update = lease
	if runtime.retired == nil {
		runtime.retired = make(map[string]error)
	}
	go watchLeaseUntil(lease, failed, lease.deadline)
	return nil
}

// Never leave a service fenced if the updater disappears. Pointer identity
// prevents a late timer or disconnect from cancelling a later transaction.
func watchLeaseUntil(lease *updateLease, failed <-chan struct{}, deadline time.Time) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	var reason error
	select {
	case <-lease.done:
		return
	case <-timer.C:
		reason = errUpdateExpired
	case <-failed:
		reason = errUpdateUnsafe
	}
	runtime.Lock()
	defer runtime.Unlock()
	if runtime.update == lease {
		abandonLocked(reason)
	}
}

func abandonLocked(reason error) {
	lease := runtime.update
	close(lease.done)
	runtime.retired[lease.id] = reason
	runtime.update = nil
	runtime.core.CancelUpdate()
}

// No ordinary stop fallback. The connector is already sealed. Retain the
// directory lock on audit failure; the caller must not switch installations.
func stopForUpdateLocked() bool {
	runtime.cancel()
	runtime.core.Shutdown()
	runtime.core, runtime.cancel = nil, nil
	runtime.auditStop()
	err := runtime.audit.Close()
	runtime.audit, runtime.auditStop = nil, nil
	if err != nil {
		return false
	}
	err = runtime.lock.releaseChecked()
	runtime.lock = nil
	return err == nil
}
