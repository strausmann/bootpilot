// SPDX-License-Identifier: AGPL-3.0-or-later

// Package keyedmutex serialises work per key: callers that use the same key wait for each other,
// callers that use different keys do not.
package keyedmutex

import "sync"

// Mutex is a set of mutexes addressed by key. The zero value is ready to use. An entry exists
// only while somebody holds or waits for its key, so the map does not grow with the number of
// keys ever seen.
type Mutex struct {
	mu      sync.Mutex
	entries map[string]*entry
}

type entry struct {
	lock sync.Mutex
	refs int
}

// Lock blocks until the caller holds key and returns the function that releases it. Calling the
// returned function more than once is harmless: only the first call releases.
//
// Lock does not take a context: the caller bounds the time the key is held by bounding the work
// done while holding it.
func (m *Mutex) Lock(key string) (unlock func()) {
	m.mu.Lock()
	if m.entries == nil {
		m.entries = make(map[string]*entry)
	}
	e := m.entries[key]
	if e == nil {
		e = &entry{}
		m.entries[key] = e
	}
	e.refs++
	m.mu.Unlock()

	e.lock.Lock()

	var once sync.Once
	return func() {
		once.Do(func() {
			e.lock.Unlock()
			m.mu.Lock()
			e.refs--
			if e.refs == 0 {
				delete(m.entries, key)
			}
			m.mu.Unlock()
		})
	}
}

// size reports the number of live entries. It exists for tests.
func (m *Mutex) size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}
