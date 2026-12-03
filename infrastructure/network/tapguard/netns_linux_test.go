package tapguard

import (
	"fmt"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

// Network namespace helpers for tests. A namespace is held by a file
// descriptor, so it lives until the test ends even when no thread is in it.

const threadNetns = "/proc/thread-self/ns/net"

// newNetns creates a network namespace and returns a descriptor for it. The
// calling thread does not stay in the namespace.
func newNetns(t *testing.T) int {
	t.Helper()

	var (
		fd  int
		err error
	)

	done := make(chan struct{})

	go func() {
		defer close(done)

		// The thread ends with the goroutine, because it is not unlocked.
		// A thread that has changed namespace is not reused.
		runtime.LockOSThread()

		if err = unix.Unshare(unix.CLONE_NEWNET); err != nil {
			err = fmt.Errorf("unsharing network namespace: %w", err)

			return
		}

		fd, err = unix.Open(threadNetns, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	}()
	<-done

	if err != nil {
		t.Skipf("creating a network namespace: %v", err)
	}

	t.Cleanup(func() { _ = unix.Close(fd) })

	return fd
}

// enterNetns locks the calling goroutine to its thread and moves the thread
// into a namespace until the test ends.
func enterNetns(t *testing.T, fd int) {
	t.Helper()

	runtime.LockOSThread()

	original, err := unix.Open(threadNetns, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		runtime.UnlockOSThread()
		t.Fatalf("opening current network namespace: %v", err)
	}

	if err := unix.Setns(fd, unix.CLONE_NEWNET); err != nil {
		_ = unix.Close(original)
		runtime.UnlockOSThread()
		t.Fatalf("entering network namespace: %v", err)
	}

	t.Cleanup(func() {
		defer runtime.UnlockOSThread()
		defer unix.Close(original)

		if err := unix.Setns(original, unix.CLONE_NEWNET); err != nil {
			// Do not return a thread in the wrong namespace to the
			// scheduler. Locked threads that are not unlocked end.
			runtime.LockOSThread()
		}
	})
}

// inNetns runs fn on a thread in a namespace, and waits for it.
func inNetns(fd int, fn func() error) error {
	errs := make(chan error, 1)

	go func() {
		// The thread ends with the goroutine, because it is not unlocked.
		runtime.LockOSThread()

		if err := unix.Setns(fd, unix.CLONE_NEWNET); err != nil {
			errs <- fmt.Errorf("entering network namespace: %w", err)

			return
		}

		errs <- fn()
	}()

	return <-errs
}
