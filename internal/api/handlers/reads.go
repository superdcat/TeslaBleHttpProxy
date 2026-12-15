package handlers

// Shared reads (superdcat fork, UC1025). body_controller_state and connection_status are
// unauthenticated GET routes that each take a place of the BLE queue. Reads of the same kind
// for the same VIN made while one is in progress share its outcome instead of queuing again,
// at most maxQueuedReads reads are in the queue at any time, and at most maxPendingReads wait
// for their turn: a command never waits behind a burst of reads.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

const (
	// maxQueuedReads is the number of reads allowed in the BLE queue at once, all VINs together.
	// The BLE loop is serial, so no throughput is lost and a command waits behind one read at most.
	maxQueuedReads = 1
	// maxPendingReads is the number of reads allowed to wait for a place. A read out of range lasts
	// about 6 s for a budget of 15 s: a third waiting read could not end in time.
	maxPendingReads = 2
	// queueFullReason is the reason of the BLE queue when it is full (internal/ble/control).
	queueFullReason = "command queue is full, the vehicle is not reachable at the moment"
	// readPanicReason is what every client waiting for a read gets when the read panicked (UC1026).
	readPanicReason = "internal error of the proxy during the read, please retry"
	// maxLoggedStackBytes bounds the stack of a panic in the log.
	maxLoggedStackBytes = 2048
)

// readOutcome is what a shared read gives to every client that waited for it.
type readOutcome struct {
	result   bool
	reason   string
	response json.RawMessage
	// expired: the budget of the read ended before it could finish. A client that joined late
	// still has time left and may ask again (see readShared).
	expired bool
}

// readFlight is one read in progress.
type readFlight struct {
	done    chan struct{} // closed once outcome is written
	outcome readOutcome
	waiters int // clients waiting for the outcome, under readGroup.mu
	owner   any // the BleControl the read goes through: reads never join across instances
	cancel  context.CancelFunc
}

// readGroup shares the reads in progress by key.
type readGroup struct {
	mu      sync.Mutex
	flights map[string]*readFlight
	slots   chan struct{}
	pending int // flights that wait for a place
	running int // flight goroutines alive
}

func newReadGroup(slots int) *readGroup {
	return &readGroup{flights: map[string]*readFlight{}, slots: make(chan struct{}, slots)}
}

// queuedReads is the group of the proxy.
var queuedReads = newReadGroup(maxQueuedReads)

// readKey is the key of a read: the same command for the same VIN.
func readKey(command, vin string) string { return command + "/" + vin }

// read gives the outcome of the read key, starting it with run if none is in progress for the
// same owner. run receives a context that ends after budget, or when every client stopped
// waiting, and returns the outcome with a channel closed once the BLE queue released the command
// (processed, skipped or refused): the place is kept until then, so that abandoned reads cannot
// pile up in the queue. It returns ctx.Err() if ctx ends first; the outcome is then not valid.
func (g *readGroup) read(ctx context.Context, key string, owner any, budget time.Duration, run func(context.Context) (readOutcome, <-chan struct{})) (readOutcome, error) {
	g.mu.Lock()
	f := g.flights[key]
	if f == nil || f.owner != owner {
		if g.pending >= maxPendingReads {
			g.mu.Unlock()
			return readOutcome{reason: queueFullReason}, nil
		}
		fctx, cancel := context.WithTimeout(context.Background(), budget)
		f = &readFlight{done: make(chan struct{}), owner: owner, cancel: cancel}
		g.flights[key] = f
		g.pending++
		g.running++
		go g.fly(fctx, key, f, run)
	}
	f.waiters++
	g.mu.Unlock()

	var outcome readOutcome
	var err error
	select {
	case <-f.done:
		outcome = f.outcome
	case <-ctx.Done():
		select {
		case <-f.done: // finished at the same time: keep the outcome
			outcome = f.outcome
		default:
			err = ctx.Err()
		}
	}
	g.leave(key, f)
	return outcome, err
}

// readShared is read with one more attempt for a client that joined a read whose budget was
// nearly spent: it gets its own remaining time instead of the expiry of someone else's.
func readShared(ctx context.Context, key string, owner any, budget time.Duration, run func(context.Context) (readOutcome, <-chan struct{})) (readOutcome, error) {
	outcome, err := queuedReads.read(ctx, key, owner, budget, run)
	if err != nil || !outcome.expired || ctx.Err() != nil {
		return outcome, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return outcome, err
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return outcome, err
	}
	return queuedReads.read(ctx, key, owner, remaining, run)
}

// fly runs one read. It never reads a variable of the package: everything it needs was captured
// before the goroutine started. It logs only a panic of the read (UC1026).
func (g *readGroup) fly(ctx context.Context, key string, f *readFlight, run func(context.Context) (readOutcome, <-chan struct{})) {
	var outcome readOutcome
	var drained <-chan struct{}
	acquired := false
	select {
	case g.slots <- struct{}{}:
		acquired = true
	case <-ctx.Done():
		outcome = readOutcome{reason: ctx.Err().Error()}
	}
	g.mu.Lock()
	g.pending--
	g.mu.Unlock()

	if acquired {
		outcome, drained = runRecovered(ctx, key, run) // fork: UC1026
		if outcome.reason == readPanicReason {
			// The read is over: nobody must run it again, and the queue skips what it may still hold.
			f.cancel()
		}
	}
	if !outcome.result && outcome.reason != readPanicReason && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		outcome.expired = true
	}

	g.mu.Lock()
	if g.flights[key] == f {
		delete(g.flights, key)
	}
	f.outcome = outcome
	g.mu.Unlock()
	close(f.done)

	if acquired {
		if drained != nil {
			<-drained
		}
		<-g.slots
	}
	f.cancel()
	g.mu.Lock()
	g.running--
	g.mu.Unlock()
}

// runRecovered runs a read and turns a panic of it into the outcome readPanicReason (superdcat
// fork, UC1026), so that the goroutine of the flight still answers its clients and releases its
// place: a panic there would stop the whole proxy. The panic is logged at Error level with its
// type and a bounded value, the stack (bounded too) at Debug level.
func runRecovered(ctx context.Context, key string, run func(context.Context) (readOutcome, <-chan struct{})) (outcome readOutcome, drained <-chan struct{}) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		stack := debug.Stack()
		if len(stack) > maxLoggedStackBytes {
			stack = stack[:maxLoggedStackBytes]
		}
		logging.Error("Shared read panicked, its clients get an error", "Read", key, "Panic", describePanic(p))
		logging.Debug("Stack of the panic of a shared read", "Read", key, "Stack", string(stack))
		outcome, drained = readOutcome{reason: readPanicReason}, nil
	}()
	return run(ctx)
}

// describePanic is the type and the bounded value of a panic. A value whose String or Error
// method panics itself is not formatted.
func describePanic(p any) (text string) {
	defer func() {
		if recover() != nil {
			text = fmt.Sprintf("%T (value cannot be formatted)", p)
		}
	}()
	return fmt.Sprintf("%T: %s", p, boundRunes(fmt.Sprint(p), maxLoggedURLRunes))
}

// leave records that a client stopped waiting; the last one to leave abandons the read in
// progress, which the BLE queue then skips (UC1005), and a new request starts a new read.
func (g *readGroup) leave(key string, f *readFlight) {
	g.mu.Lock()
	f.waiters--
	last := f.waiters == 0
	if last && g.flights[key] == f {
		delete(g.flights, key)
	}
	g.mu.Unlock()
	if last {
		f.cancel()
	}
}

// waiters is the number of clients waiting for the read key (tests).
func (g *readGroup) waiters(key string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if f := g.flights[key]; f != nil {
		return f.waiters
	}
	return 0
}

// inFlight is the number of flight goroutines alive (tests).
func (g *readGroup) inFlight() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running
}
