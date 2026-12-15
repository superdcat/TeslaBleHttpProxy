package handlers

import "time"

// ReadsInFlight is the number of shared reads alive in the group of the proxy (UC1025), for the
// tests of package handlers_test.
func ReadsInFlight() int { return queuedReads.inFlight() }

// WaitNoReadInFlight waits until the group of the proxy has no shared read left.
func WaitNoReadInFlight(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for queuedReads.inFlight() > 0 {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return true
}

// SetRefreshStatusTimeout shortens the wait of RefreshStatus (UC1026) and returns the function
// that restores it.
func SetRefreshStatusTimeout(d time.Duration) (restore func()) {
	previous := refreshStatusTimeout
	refreshStatusTimeout = d
	return func() { refreshStatusTimeout = previous }
}
