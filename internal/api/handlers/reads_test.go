package handlers

// UC1025: shared reads. No vehicle and no Bluetooth: the BLE queue is the real one, the car is
// internal/ble/fakecar, and the dialer decides when a connection attempt ends.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/fakecar"
	"github.com/wimaha/TeslaBleHttpProxy/internal/tesla/commands"
)

// waitFor polls cond for up to 5 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// useReadGroup installs a new group of shared reads for one test.
func useReadGroup(t *testing.T) *readGroup {
	t.Helper()
	previous := queuedReads
	g := newReadGroup(maxQueuedReads)
	queuedReads = g
	t.Cleanup(func() {
		waitNoReadInFlight(t, g)
		queuedReads = previous
	})
	return g
}

// serve serves one request through the routes of the read and command handlers.
func serve(ctx context.Context, method, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	commandRouter().ServeHTTP(rec, req)
	return rec
}

func bcsTarget(vin string) string { return "/api/1/vehicles/" + vin + "/body_controller_state" }

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) models.Response {
	t.Helper()
	var ret models.Ret
	if err := json.Unmarshal(rec.Body.Bytes(), &ret); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return ret.Response
}

// readProxy is the real BLE queue of the proxy in front of one simulated car.
type readProxy struct {
	bc  *control.BleControl
	car *fakecar.Car

	mu     sync.Mutex
	dialed []string
}

// startReadProxy starts the loop. The first connection attempt waits for gate (when not nil);
// the vehicles other than carVIN are out of range.
func startReadProxy(t *testing.T, carVIN string, gate <-chan struct{}) *readProxy {
	t.Helper()
	useCacheMaxAge(t, 0)
	p := &readProxy{car: fakecar.New(carVIN)}
	p.bc = control.New(fakecar.PrivateKey(), func(ctx context.Context, vin string) (control.Car, bool, error) {
		p.mu.Lock()
		p.dialed = append(p.dialed, vin)
		first := len(p.dialed) == 1
		p.mu.Unlock()
		if gate != nil && first {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		if vin != carVIN {
			return nil, false, fmt.Errorf("vehicle %s is not in range", vin)
		}
		c, retry, err := p.car.Dial(ctx, vin)
		if err != nil {
			return nil, retry, err
		}
		return c, false, nil
	})
	p.bc.Timing = control.Timing{LoopDelay: time.Millisecond, RetryDelay: time.Millisecond, ConnectionTimeout: 200 * time.Millisecond}
	loopDone := make(chan struct{})
	go func() { defer close(loopDone); p.bc.Loop() }()
	previous := control.Replace(p.bc)
	t.Cleanup(func() {
		control.Replace(previous)
		p.bc.Stop()
		select {
		case <-loopDone:
		case <-time.After(5 * time.Second):
			t.Error("the BLE loop did not stop")
		}
		waitNoReadInFlight(t, queuedReads)
	})
	return p
}

func (p *readProxy) dials() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.dialed...)
}

// done is a run that ends at once.
func done(outcome readOutcome) (readOutcome, <-chan struct{}) {
	c := make(chan struct{})
	close(c)
	return outcome, c
}

func TestReadGroupSharesOneRun(t *testing.T) {
	g := newReadGroup(maxQueuedReads)
	release := make(chan struct{})
	var runs atomic.Int32
	run := func(context.Context) (readOutcome, <-chan struct{}) {
		runs.Add(1)
		<-release
		return done(readOutcome{result: true, response: json.RawMessage(`{"a":1}`)})
	}
	const clients = 20
	outcomes := make([]readOutcome, clients)
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, err := g.read(context.Background(), "k", nil, time.Minute, run)
			if err != nil {
				t.Errorf("read: %v", err)
			}
			outcomes[i] = o
		}()
	}
	waitFor(t, "20 waiters", func() bool { return g.waiters("k") == clients })
	close(release)
	wg.Wait()

	if n := runs.Load(); n != 1 {
		t.Errorf("run executed %d times, want 1", n)
	}
	for i, o := range outcomes {
		if !o.result || string(o.response) != `{"a":1}` {
			t.Errorf("client %d: %+v", i, o)
		}
	}
	waitFor(t, "no flight left", func() bool { return g.inFlight() == 0 })
}

func TestReadGroupRunsAtMostPlafondAtOnce(t *testing.T) {
	g := newReadGroup(maxQueuedReads)
	var current, peak atomic.Int32
	run := func(context.Context) (readOutcome, <-chan struct{}) {
		n := current.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		current.Add(-1)
		return done(readOutcome{result: true})
	}
	var wg sync.WaitGroup
	for i := 0; i < maxPendingReads; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if o, err := g.read(context.Background(), fmt.Sprint("k", i), nil, time.Minute, run); err != nil || !o.result {
				t.Errorf("read %d: %+v %v", i, o, err)
			}
		}()
	}
	wg.Wait()
	if p := peak.Load(); p != maxQueuedReads {
		t.Errorf("%d runs at once, want %d", p, maxQueuedReads)
	}
}

func TestReadGroupLastClientLeavingCancelsRun(t *testing.T) {
	g := newReadGroup(maxQueuedReads)
	var runs, canceled atomic.Int32
	started := make(chan struct{}, 2)
	run := func(ctx context.Context) (readOutcome, <-chan struct{}) {
		runs.Add(1)
		started <- struct{}{}
		<-ctx.Done()
		canceled.Add(1)
		return done(readOutcome{reason: ctx.Err().Error()})
	}
	ctx, hangUp := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := g.read(ctx, "k", nil, time.Minute, run)
		errc <- err
	}()
	<-started
	hangUp()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("read = %v, want context canceled", err)
	}
	waitFor(t, "run canceled", func() bool { return canceled.Load() == 1 })
	waitFor(t, "no flight left", func() bool { return g.inFlight() == 0 })

	// A new request starts a new read.
	ctx2, cancel2 := context.WithCancel(context.Background())
	errc2 := make(chan error, 1)
	go func() {
		_, err := g.read(ctx2, "k", nil, time.Minute, run)
		errc2 <- err
	}()
	<-started
	cancel2()
	<-errc2
	if n := runs.Load(); n != 2 {
		t.Errorf("run executed %d times, want 2", n)
	}
}

func TestReadGroupKeepsReadWhileOneClientStays(t *testing.T) {
	g := newReadGroup(maxQueuedReads)
	release := make(chan struct{})
	var canceled atomic.Bool
	run := func(ctx context.Context) (readOutcome, <-chan struct{}) {
		select {
		case <-release:
			return done(readOutcome{result: true})
		case <-ctx.Done():
			canceled.Store(true)
			return done(readOutcome{reason: ctx.Err().Error()})
		}
	}
	leaver, hangUp := context.WithCancel(context.Background())
	leaverErr := make(chan error, 1)
	go func() {
		_, err := g.read(leaver, "k", nil, time.Minute, run)
		leaverErr <- err
	}()
	stayerOut := make(chan readOutcome, 1)
	go func() {
		o, _ := g.read(context.Background(), "k", nil, time.Minute, run)
		stayerOut <- o
	}()
	waitFor(t, "2 waiters", func() bool { return g.waiters("k") == 2 })
	hangUp()
	if err := <-leaverErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("leaver = %v", err)
	}
	if g.waiters("k") != 1 || canceled.Load() {
		t.Fatalf("waiters = %d, canceled = %t, want the read kept for the other client", g.waiters("k"), canceled.Load())
	}
	close(release)
	if o := <-stayerOut; !o.result {
		t.Errorf("stayer: %+v", o)
	}
}

func TestReadGroupSlotWaitCountsInBudget(t *testing.T) {
	g := newReadGroup(maxQueuedReads)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	go func() {
		_, _ = g.read(context.Background(), "first", nil, time.Minute, func(context.Context) (readOutcome, <-chan struct{}) {
			<-release
			return done(readOutcome{result: true})
		})
	}()
	waitFor(t, "first read holds the place", func() bool { return len(g.slots) == 1 })

	var ran atomic.Bool
	begin := time.Now()
	o, err := g.read(context.Background(), "second", nil, 100*time.Millisecond, func(context.Context) (readOutcome, <-chan struct{}) {
		ran.Store(true)
		return done(readOutcome{result: true})
	})
	if err != nil || o.result || o.reason != context.DeadlineExceeded.Error() || !o.expired {
		t.Errorf("outcome %+v, err %v, want context deadline exceeded after waiting for a place", o, err)
	}
	if elapsed := time.Since(begin); elapsed < 90*time.Millisecond || elapsed > 3*time.Second {
		t.Errorf("answered after %v, want at the budget", elapsed)
	}
	if ran.Load() {
		t.Error("the read ran without a place")
	}
}

func TestReadGroupDoesNotJoinAcrossOwners(t *testing.T) {
	g := newReadGroup(2)
	release := make(chan struct{})
	var runs atomic.Int32
	run := func(context.Context) (readOutcome, <-chan struct{}) {
		runs.Add(1)
		<-release
		return done(readOutcome{result: true})
	}
	ownerA, ownerB := new(int), new(int)
	var wg sync.WaitGroup
	for _, owner := range []*int{ownerA, ownerB} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.read(context.Background(), "k", owner, time.Minute, run); err != nil {
				t.Error(err)
			}
		}()
		waitFor(t, "owner started", func() bool { return runs.Load() >= 1 })
		time.Sleep(20 * time.Millisecond) // the second request arrives while the first read is in progress
	}
	waitFor(t, "two runs", func() bool { return runs.Load() == 2 })
	close(release)
	wg.Wait()
}

func TestLateJoinerGetsItsOwnBudget(t *testing.T) {
	useReadGroup(t)
	var runs atomic.Int32
	run := func(ctx context.Context) (readOutcome, <-chan struct{}) {
		if runs.Add(1) == 1 {
			<-ctx.Done() // the first read ends by its budget
			return done(readOutcome{reason: ctx.Err().Error()})
		}
		return done(readOutcome{result: true, response: json.RawMessage(`{}`)})
	}
	go func() { _, _ = readShared(context.Background(), "k", nil, 150*time.Millisecond, run) }()
	waitFor(t, "first read started", func() bool { return runs.Load() == 1 })
	time.Sleep(60 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	o, err := readShared(ctx, "k", nil, 5*time.Second, run)
	if err != nil || !o.result {
		t.Errorf("late joiner: %+v, %v, want the success of its own read", o, err)
	}
	if n := runs.Load(); n != 2 {
		t.Errorf("run executed %d times, want 2", n)
	}
}

// The reason of a full read queue is the one of the BLE queue, which clients know.
func TestQueueFullReasonMatchesControl(t *testing.T) {
	bc := control.New(nil, nil) // no loop: nothing leaves the queue
	for i := 0; i < 50; i++ {
		if err := bc.PushCommand("door_lock", testVIN, nil, nil, true); err != nil {
			t.Fatalf("push %d: %v", i, err)
		}
	}
	err := bc.PushCommand("door_lock", testVIN, nil, nil, true)
	if err == nil || err.Error() != queueFullReason {
		t.Errorf("51st push = %v, want %q", err, queueFullReason)
	}
}

// AC1: a burst of reads of one vehicle makes one read, and the command that follows it waits
// behind that read only.
func TestBodyControllerStateBurstReadsOnce(t *testing.T) {
	gate := make(chan struct{})
	p := startReadProxy(t, testVIN, gate)
	key := readKey(commands.BodyControllerStateCommand, testVIN)

	const clients = 20
	recs := make([]*httptest.ResponseRecorder, clients)
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recs[i] = serve(context.Background(), http.MethodGet, bcsTarget(testVIN))
		}()
	}
	waitFor(t, "20 waiters", func() bool { return queuedReads.waiters(key) == clients })
	waitFor(t, "the connection attempt", func() bool { return len(p.dials()) == 1 })

	cmd := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		cmd <- serve(context.Background(), http.MethodPost, "/api/1/vehicles/"+testVIN+"/command/flash_lights?wait=true")
	}()
	waitFor(t, "the command in the queue", func() bool { return p.bc.QueueLength() == 1 })
	if n := len(p.dials()); n != 1 {
		t.Fatalf("%d connection attempts before the release, want 1", n)
	}
	close(gate)
	wg.Wait()
	cmdRec := <-cmd

	if n := p.car.Count("BodyControllerState"); n != 1 {
		t.Errorf("the car was read %d times, want 1", n)
	}
	for i, rec := range recs {
		if rec.Code != http.StatusOK || rec.Body.String() != recs[0].Body.String() || !decodeEnvelope(t, rec).Result {
			t.Errorf("client %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if cmdRec.Code != http.StatusOK || !decodeEnvelope(t, cmdRec).Result {
		t.Errorf("command: %d %s", cmdRec.Code, cmdRec.Body.String())
	}
	read, flash := -1, -1
	for i, m := range p.car.Methods() {
		switch m {
		case "BodyControllerState":
			read = i
		case "FlashLights":
			flash = i
		}
	}
	if read < 0 || flash < 0 || read > flash {
		t.Errorf("order of the calls %v, want the read before FlashLights", p.car.Methods())
	}
}

// A burst of reads of many vehicles never puts more than one read before a command.
func TestReadBurstNeverDelaysCommand(t *testing.T) {
	gate := make(chan struct{})
	p := startReadProxy(t, testVIN, gate)

	const reads = 20
	var finished atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < reads; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			serve(context.Background(), http.MethodGet, bcsTarget(fmt.Sprintf("5YJ3E1EB1JF%06d", i)))
			finished.Add(1)
		}()
	}
	waitFor(t, "the connection attempt", func() bool { return len(p.dials()) == 1 })
	waitFor(t, "the surplus refused", func() bool { return finished.Load() >= reads-1-maxPendingReads })

	cmd := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		cmd <- serve(context.Background(), http.MethodPost, "/api/1/vehicles/"+testVIN+"/command/flash_lights?wait=true")
	}()
	waitFor(t, "the command in the queue", func() bool { return p.bc.QueueLength() == 1 })
	close(gate)
	wg.Wait()
	if rec := <-cmd; rec.Code != http.StatusOK {
		t.Errorf("command: %d %s", rec.Code, rec.Body.String())
	}
	index := -1
	for i, vin := range p.dials() {
		if vin == testVIN {
			index = i
			break
		}
	}
	if index < 0 || index > maxQueuedReads {
		t.Errorf("the command was the connection attempt number %d (dialed %v), want at most %d reads before it", index, p.dials(), maxQueuedReads)
	}
}

// Beyond maxPendingReads waiting reads, a new read is refused at once.
func TestPendingReadsBounded(t *testing.T) {
	gate := make(chan struct{})
	p := startReadProxy(t, testVIN, gate)

	const reads = 50
	type result struct {
		rec     *httptest.ResponseRecorder
		elapsed time.Duration
	}
	results := make(chan result, reads)
	for i := 0; i < reads; i++ {
		go func() {
			begin := time.Now()
			rec := serve(context.Background(), http.MethodGet, bcsTarget(fmt.Sprintf("5YJ3E1EB1JF%06d", i)))
			results <- result{rec, time.Since(begin)}
		}()
	}
	waitFor(t, "the connection attempt", func() bool { return len(p.dials()) == 1 })
	refused := 0
	for refused < reads-1-maxPendingReads {
		select {
		case r := <-results:
			if got := decodeEnvelope(t, r.rec); r.rec.Code != http.StatusServiceUnavailable || got.Reason != queueFullReason {
				t.Errorf("refused read: %d %s", r.rec.Code, r.rec.Body.String())
			}
			if r.elapsed > time.Second {
				t.Errorf("refused after %v, want at once", r.elapsed)
			}
			refused++
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d reads refused", refused)
		}
	}
	if n := queuedReads.inFlight(); n > 1+maxPendingReads {
		t.Errorf("%d reads in flight, want at most %d", n, 1+maxPendingReads)
	}
	close(gate)
	for refused < reads {
		select {
		case <-results:
			refused++
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d reads answered", refused)
		}
	}
}

// Reads abandoned by their clients never pile up in the BLE queue while the loop is busy.
func TestAbandonedReadsNeverPileUp(t *testing.T) {
	gate := make(chan struct{})
	p := startReadProxy(t, testVIN, gate)
	key := readKey(commands.BodyControllerStateCommand, testVIN)

	cmd := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		cmd <- serve(context.Background(), http.MethodPost, "/api/1/vehicles/"+testVIN+"/command/flash_lights?wait=true")
	}()
	waitFor(t, "the busy loop", func() bool { return len(p.dials()) == 1 })

	for i := 0; i < 30; i++ {
		ctx, hangUp := context.WithCancel(context.Background())
		answered := make(chan struct{})
		go func() {
			defer close(answered)
			serve(ctx, http.MethodGet, bcsTarget(testVIN))
		}()
		waitFor(t, "the waiting client", func() bool { return queuedReads.waiters(key) == 1 })
		hangUp()
		<-answered
		if n := p.bc.QueueLength(); n > 1 {
			t.Fatalf("cycle %d: %d commands in the queue, want at most 1", i, n)
		}
		waitFor(t, "only the place holder left", func() bool { return queuedReads.inFlight() <= 1 })
	}
	close(gate)
	if rec := <-cmd; rec.Code != http.StatusOK {
		t.Errorf("command: %d %s", rec.Code, rec.Body.String())
	}
	waitFor(t, "no read in flight", func() bool { return queuedReads.inFlight() == 0 })
	if n := p.car.Count("BodyControllerState"); n != 0 {
		t.Errorf("the car was read %d times, abandoned reads must be skipped", n)
	}
}

func TestConnectionStatusBurstScansOnce(t *testing.T) {
	var enqueued atomic.Int32
	queued := make(chan *models.ApiResponse, 4)
	useQueue(t, func(_ context.Context, command string, vin string, _ map[string]interface{}, response *models.ApiResponse, _ bool) error {
		if command != commands.ConnectionStatusCommand || vin != testVIN {
			t.Errorf("queued %s for %s", command, vin)
		}
		enqueued.Add(1)
		queued <- response
		return nil
	})
	key := readKey(commands.ConnectionStatusCommand, testVIN)

	const clients = 20
	recs := make([]*httptest.ResponseRecorder, clients)
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recs[i] = serve(context.Background(), http.MethodGet, "/api/proxy/1/vehicles/"+testVIN+"/connection_status")
		}()
	}
	waitFor(t, "20 waiters", func() bool { return queuedReads.waiters(key) == clients })
	response := receive(t, queued)
	response.Result, response.Response = true, json.RawMessage(`{"connectable":true}`)
	response.Finish()
	wg.Wait()

	if n := enqueued.Load(); n != 1 {
		t.Errorf("%d scans queued, want 1", n)
	}
	for i, rec := range recs {
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"connectable":true`) || rec.Body.String() != recs[0].Body.String() {
			t.Errorf("client %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
}
