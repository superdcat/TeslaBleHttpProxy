package models

import (
	"context"
	"encoding/json"
	"sync"
)

// ApiResponse carries the outcome of a queued command back to the HTTP handler waiting for it.
// The BLE queue writes Result, Error and Response, then calls Finish; the handler reads them
// only after Done is closed (or Wait returns).
//
// Two ways to wait coexist: Done, which also ends when the client stops waiting (UC1005), and the
// Wait group of wimaha 2.5.0. Finish serves both; a literal such as &ApiResponse{Wait: &wg} is safe.
type ApiResponse struct {
	Result   bool
	Error    string
	Response json.RawMessage
	// Ctx is the context of the HTTP request waiting for the command (nil: nobody waits).
	Ctx context.Context
	// Wait, when set, is released by Finish (wimaha 2.5.0). The caller does wg.Add(1) before queuing.
	Wait *sync.WaitGroup

	done     chan struct{}
	initOnce sync.Once
	finished sync.Once
}

// NewApiResponse returns the response of a command an HTTP handler waits for; ctx is the
// request context.
func NewApiResponse(ctx context.Context) *ApiResponse {
	r := &ApiResponse{Ctx: ctx}
	r.init()
	return r
}

func (r *ApiResponse) init() {
	r.initOnce.Do(func() { r.done = make(chan struct{}) })
}

// Done is closed by Finish. The channel is created on first use, so that a response built as a
// literal (without NewApiResponse) can be finished and waited for too.
func (r *ApiResponse) Done() <-chan struct{} {
	r.init()
	return r.done
}

// Finish releases the handler waiting for the command: it closes Done and releases Wait. Calls
// after the first are ignored.
func (r *ApiResponse) Finish() {
	r.finished.Do(func() {
		r.init()
		close(r.done)
		if r.Wait != nil {
			r.Wait.Done()
		}
	})
}
