package models

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestApiResponseFinish(t *testing.T) {
	t.Run("closes Done once, further calls are ignored", func(t *testing.T) {
		r := NewApiResponse(context.Background())
		select {
		case <-r.Done():
			t.Fatal("Done is ready before Finish")
		default:
		}
		r.Finish()
		r.Finish() // must not panic
		select {
		case <-r.Done():
		case <-time.After(time.Second):
			t.Fatal("Done not closed after Finish")
		}
	})

	t.Run("keeps the request context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if r := NewApiResponse(ctx); r.Ctx != ctx {
			t.Fatal("Ctx is not the request context")
		}
	})

	// fork: UC1024 (lazy done channel): a literal response can be finished and waited for, as the
	// handlers of wimaha 2.5.0 and their tests build it.
	t.Run("zero value: Finish is safe twice and closes Done", func(t *testing.T) {
		var r ApiResponse
		r.Finish()
		r.Finish() // must not panic
		select {
		case <-r.Done():
		case <-time.After(time.Second):
			t.Fatal("Done not closed after Finish of a zero value")
		}
	})

	t.Run("releases the Wait group exactly once", func(t *testing.T) {
		wg := &sync.WaitGroup{}
		wg.Add(1)
		r := &ApiResponse{Wait: wg}
		r.Finish()
		r.Finish() // a second Done would panic with a negative counter
		released := make(chan struct{})
		go func() { wg.Wait(); close(released) }()
		select {
		case <-released:
		case <-time.After(time.Second):
			t.Fatal("Wait group not released by Finish")
		}
		select {
		case <-r.Done():
		default:
			t.Fatal("Done not closed after Finish")
		}
	})
}
