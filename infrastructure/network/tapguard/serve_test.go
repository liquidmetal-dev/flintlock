package tapguard

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	g "github.com/onsi/gomega"
)

type fakeSource struct {
	events chan Event
	closed chan struct{}
	once   sync.Once
	err    error
}

func newFakeSource() *fakeSource {
	return &fakeSource{events: make(chan Event), closed: make(chan struct{})}
}

func (s *fakeSource) ReadEvent() (Event, error) {
	select {
	case event := <-s.events:
		return event, nil
	case <-s.closed:
		if s.err != nil {
			return Event{}, s.err
		}

		return Event{}, ErrReaderClosed
	}
}

func (s *fakeSource) Close() error {
	s.once.Do(func() { close(s.closed) })

	return nil
}

// lockedStore is a fakeStore that is safe to read while Serve writes to it.
type lockedStore struct {
	mu    sync.Mutex
	store *fakeStore
}

func (s *lockedStore) Bind(ifindex int, addr netip.Addr) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.Bind(ifindex, addr)
}

func (s *lockedStore) Unbind(ifindex int, addr netip.Addr) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.Unbind(ifindex, addr)
}

func (s *lockedStore) BindPrefix(ifindex int, prefix netip.Prefix) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.BindPrefix(ifindex, prefix)
}

func (s *lockedStore) UnbindPrefix(ifindex int, prefix netip.Prefix) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.UnbindPrefix(ifindex, prefix)
}

func (s *lockedStore) has(ifindex int, addr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.has(ifindex, addr)
}

func TestServe_appliesEventsAndStopsWithContext(t *testing.T) {
	gt := g.NewWithT(t)

	store := &lockedStore{store: newFakeStore()}
	binder := NewBinder(store, &fakeProber{}, BinderConfig{})
	gt.Expect(binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())

	source := newFakeSource()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)

	go func() { served <- Serve(ctx, source, binder, time.Hour, nil) }()

	// A rejected event does not stop Serve.
	source.events <- claim(ifA, macB, "10.0.0.4")
	source.events <- claim(ifA, macA, "10.0.0.5")

	gt.Eventually(func() bool { return store.has(ifA, "10.0.0.5") }).Should(g.BeTrue())
	gt.Expect(store.has(ifA, "10.0.0.4")).To(g.BeFalse())

	cancel()
	gt.Eventually(served).Should(g.Receive(g.BeNil()))
	gt.Expect(source.closed).To(g.BeClosed())
}

func TestServe_returnsReadErrors(t *testing.T) {
	gt := g.NewWithT(t)

	binder := NewBinder(newFakeStore(), &fakeProber{}, BinderConfig{})
	source := newFakeSource()
	source.err = errors.New("ring buffer is broken")
	_ = source.Close()

	err := Serve(context.Background(), source, binder, time.Hour, nil)
	gt.Expect(err).To(g.MatchError(source.err))
}
