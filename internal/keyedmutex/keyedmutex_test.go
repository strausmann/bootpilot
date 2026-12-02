// SPDX-License-Identifier: AGPL-3.0-or-later

package keyedmutex

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const settle = 50 * time.Millisecond

func TestLockSameKeyWaits(t *testing.T) {
	var m Mutex
	unlock := m.Lock("a")

	acquired := make(chan struct{})
	go func() {
		u := m.Lock("a")
		close(acquired)
		u()
	}()

	select {
	case <-acquired:
		t.Fatal("second Lock on the same key returned while the first was held")
	case <-time.After(settle):
	}
	unlock()
	select {
	case <-acquired:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("second Lock did not proceed after unlock")
	}
}

func TestLockOtherKeyDoesNotWait(t *testing.T) {
	var m Mutex
	unlock := m.Lock("a")
	defer unlock()

	acquired := make(chan struct{})
	go func() {
		u := m.Lock("b")
		close(acquired)
		u()
	}()
	select {
	case <-acquired:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Lock on another key waited")
	}
}

func TestLockExcludesUnderLoad(t *testing.T) {
	var m Mutex
	var inside, max atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u := m.Lock("k")
			n := inside.Add(1)
			for {
				cur := max.Load()
				if n <= cur || max.CompareAndSwap(cur, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			inside.Add(-1)
			u()
		}()
	}
	wg.Wait()
	if max.Load() != 1 {
		t.Errorf("up to %d holders at once, want 1", max.Load())
	}
}

func TestUnlockTwiceIsHarmless(t *testing.T) {
	var m Mutex
	u := m.Lock("a")
	u()
	u() // must not release a lock someone else now holds, nor panic

	u2 := m.Lock("a")
	u() // a stale second call while u2 is held must not release u2
	acquired := make(chan struct{})
	go func() {
		u3 := m.Lock("a")
		close(acquired)
		u3()
	}()
	select {
	case <-acquired:
		t.Fatal("stale unlock released a lock held by someone else")
	case <-time.After(settle):
	}
	u2()
	<-acquired
}

func TestEntriesAreRemoved(t *testing.T) {
	var m Mutex
	for _, k := range []string{"a", "b", "c"} {
		m.Lock(k)()
	}
	if n := m.size(); n != 0 {
		t.Errorf("%d entries left after all unlocks, want 0", n)
	}
}
