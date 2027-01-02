package httpserver

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTaskExecutionPoolDefaultsToFiveAndBoundsMixedWork(t *testing.T) {
	p := newTaskExecutionPool(0)
	limit, _ := p.snapshot()
	if limit != 5 {
		t.Fatal("default must be five")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	gate := make(chan struct{})
	started := make(chan struct{}, 12)
	var group sync.WaitGroup
	var active, peak atomic.Int32
	for i := 0; i < 12; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			release, err := p.acquire(ctx)
			if err != nil {
				return
			}
			defer release()
			n := active.Add(1)
			for old := peak.Load(); n > old; old = peak.Load() {
				if peak.CompareAndSwap(old, n) {
					break
				}
			}
			started <- struct{}{}
			<-gate
			active.Add(-1)
		}()
	}
	for i := 0; i < 5; i++ {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("five tasks did not start")
		}
	}
	select {
	case <-started:
		t.Fatal("sixth task bypassed shared limit")
	case <-time.After(30 * time.Millisecond):
	}
	close(gate)
	group.Wait()
	if peak.Load() != 5 {
		t.Fatalf("peak=%d", peak.Load())
	}
	_, n := p.snapshot()
	if n != 0 {
		t.Fatal("permits leaked")
	}
}
func TestTaskExecutionPoolResizeDrainsWithoutCancelling(t *testing.T) {
	p := newTaskExecutionPool(2)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a, _ := p.acquire(ctx)
	b, _ := p.acquire(ctx)
	p.setLimit(1)
	acquired := make(chan func(), 1)
	go func() {
		release, err := p.acquire(ctx)
		if err == nil {
			acquired <- release
		}
	}()
	a()
	a() // release is idempotent
	select {
	case release := <-acquired:
		release()
		t.Fatal("reduction admitted work before draining")
	case <-time.After(30 * time.Millisecond):
	}
	b()
	var next func()
	select {
	case next = <-acquired:
	case <-ctx.Done():
		t.Fatal("drained pool did not resume")
	}
	blockedCtx, stop := context.WithCancel(ctx)
	stop()
	if _, err := p.acquire(blockedCtx); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled acquire accepted")
	}
	p.setLimit(3)
	c, err := p.acquire(ctx)
	if err != nil {
		t.Fatal("raising limit did not take effect")
	}
	c()
	next()
}
