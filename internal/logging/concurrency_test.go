package logging

// UC1025 AC5: CaptureLog is called from concurrent handlers, the first calls included. These
// tests only mean something under the race detector (go test -race, CI job "race"); without it
// they still check that nothing is lost nor deadlocked.

import (
	"fmt"
	"sync"
	"testing"
)

func TestConcurrentCaptureLog(t *testing.T) {
	const writers, perWriter = 16, 50
	before := len(GetStorage().GetRecentEntries(MaxLogEntries))
	if before+writers*perWriter >= MaxLogEntries {
		t.Skipf("log store too full (%d entries) to count the new ones", before)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < perWriter; i++ {
				CaptureLog("info", "concurrent", "Writer", w, "Seq", i, "Error", fmt.Errorf("e%d", i))
				_ = GetStorage().GetRecentEntries(10)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := len(GetStorage().GetRecentEntries(MaxLogEntries)) - before; got != writers*perWriter {
		t.Errorf("%d entries stored, want %d", got, writers*perWriter)
	}
}
