//go:build e2e
// +build e2e

package utils

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/onsi/gomega/gexec"

	"github.com/liquidmetal-dev/flintlock/api/services/microvm/v1alpha1"
	snapv1 "github.com/liquidmetal-dev/flintlock/api/services/snapshot/v1alpha1"
)

const (
	sessionStopTimeout = 15 * time.Second
	sessionKillTimeout = 5 * time.Second

	interruptVMDeleteTimeout = 30 * time.Second
	interruptVMDeletePolling = 500 * time.Millisecond
	interruptVMDeleteAgain   = 10 * time.Second

	pidStopTimeout = 5 * time.Second
	pidStopPolling = 100 * time.Millisecond
)

type cleanupEntry struct {
	id int
	fn func()
}

// InterruptCleanups holds the teardown functions of resources which are active
// during a test run. Cleanups run in reverse registration order (LIFO), like
// defers, so resources started later (such as a private registry) are cleaned
// up before the runner stops flintlockd, containerd and the thinpool.
type InterruptCleanups struct {
	mu      sync.Mutex
	nextID  int
	entries []cleanupEntry
}

// NewInterruptCleanups returns an empty InterruptCleanups registry.
func NewInterruptCleanups() *InterruptCleanups {
	return &InterruptCleanups{}
}

// Add registers a cleanup and returns the function which unregisters it.
// Unregistering more than once does nothing.
func (c *InterruptCleanups) Add(cleanup func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()

	id := c.nextID
	c.nextID++
	c.entries = append(c.entries, cleanupEntry{id: id, fn: cleanup})

	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()

		for i, entry := range c.entries {
			if entry.id == id {
				c.entries = append(c.entries[:i], c.entries[i+1:]...)

				return
			}
		}
	}
}

// RunAll runs every registered cleanup once in reverse registration order
// (LIFO). The cleanups are unregistered before they run, so a second call does
// not run them again. A panic in one cleanup is logged and does not prevent
// the remaining cleanups from running.
func (c *InterruptCleanups) RunAll() {
	c.mu.Lock()
	entries := c.entries
	c.entries = nil
	c.mu.Unlock()

	for i := len(entries) - 1; i >= 0; i-- {
		runCleanupSafely(entries[i].fn)
	}
}

func runCleanupSafely(cleanup func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("TEST INFO: panic during interrupt cleanup: %v", r)
		}
	}()

	cleanup()
}

var (
	activeCleanups = NewInterruptCleanups()

	installHandlerOnce sync.Once

	// teardownMu serialises Runner setup state updates and teardown, so that
	// the deferred teardown of a test and the interrupt signal handler do not
	// race on Runner fields or run teardown at the same time.
	teardownMu sync.Mutex
)

// RegisterInterruptCleanup registers cleanup to run if the test binary is
// interrupted, and returns the function which unregisters it. The signal
// handler is installed with the first registration.
func RegisterInterruptCleanup(cleanup func()) func() {
	installHandlerOnce.Do(installInterruptHandler)

	return activeCleanups.Add(cleanup)
}

// installInterruptHandler makes SIGINT and SIGTERM run the registered cleanups
// before the test binary exits. Without it the deferred teardown of a test
// does not run when the tests are interrupted, and MicroVMs, containerd,
// flintlockd, the thinpool and the bridge are left behind, so the tests cannot
// be re-run without cleaning up by hand first.
func installInterruptHandler() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	go func() {
		sig := <-signals

		// A second signal stops the binary at once, for when the cleanup
		// itself hangs.
		signal.Stop(signals)

		log.Printf("TEST INFO: received %s, cleaning up before exiting", sig)
		activeCleanups.RunAll()
		os.Exit(SignalExitCode(sig))
	}()
}

// SignalExitCode is the exit code a shell reports for a process which was
// stopped by sig.
func SignalExitCode(sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok {
		return 128 + int(s)
	}

	return 1
}

// stopSession sends SIGTERM to session and waits for it to exit. If it does
// not exit within sessionStopTimeout, it sends SIGKILL and waits briefly.
// Unlike session.Wait(), it returns an error instead of failing a Gomega
// assertion, so it is safe to call from the interrupt signal handler.
func stopSession(name string, session *gexec.Session) error {
	if session == nil || session.ExitCode() != -1 {
		return nil
	}

	log.Printf("TEST INFO: stopping %s", name)
	session.Terminate()

	select {
	case <-session.Exited:
		return nil
	case <-time.After(sessionStopTimeout):
		log.Printf("TEST INFO: %s did not exit after %s, killing it", name, sessionStopTimeout)
		session.Kill()
	}

	select {
	case <-session.Exited:
		return nil
	case <-time.After(sessionKillTimeout):
		return fmt.Errorf("%s did not exit after SIGKILL", name)
	}
}

// CleanupActiveResources deletes all MicroVMs and snapshots known to
// flintlockd across all namespaces. Errors are logged rather than asserted so
// that it is safe to run from the interrupt signal handler before flintlockd
// is stopped.
func CleanupActiveResources(
	microvms v1alpha1.MicroVMClient,
	snapshots snapv1.SnapshotServiceClient,
) {
	cleanupActiveMicroVMs(microvms)
	cleanupActiveSnapshots(snapshots)
}

func cleanupActiveMicroVMs(client v1alpha1.MicroVMClient) {
	if client == nil {
		return
	}

	ctx, cancel := requestContext()
	defer cancel()

	listed, err := client.ListMicroVMs(ctx, &v1alpha1.ListMicroVMsRequest{})
	if err != nil {
		log.Printf("TEST INFO: listing MicroVMs during interrupt cleanup failed: %s", err)

		return
	}

	if len(listed.GetMicrovm()) == 0 {
		return
	}

	log.Printf("TEST INFO: deleting %d active MicroVM(s) before stopping flintlockd", len(listed.GetMicrovm()))

	var wg sync.WaitGroup

	for _, mvm := range listed.GetMicrovm() {
		spec := mvm.GetSpec()
		uid := spec.GetUid()
		ns := spec.GetNamespace()
		id := spec.GetId()
		stateDir := filepath.Join(StateRootDir, "vm", ns, id, uid)

		wg.Add(1)

		go func() {
			defer wg.Done()

			err := DeleteAndWait(
				client, ns, uid, stateDir,
				interruptVMDeleteTimeout, interruptVMDeletePolling, interruptVMDeleteAgain,
			)
			if err != nil {
				log.Printf("TEST INFO: deleting MicroVM %s/%s (%s) failed: %s", ns, id, uid, err)
				killRemainingVMM(stateDir)

				return
			}

			log.Printf("TEST INFO: MicroVM %s/%s (%s) is deleted", ns, id, uid)
		}()
	}

	wg.Wait()
}

func cleanupActiveSnapshots(client snapv1.SnapshotServiceClient) {
	if client == nil {
		return
	}

	ctx, cancel := requestContext()
	defer cancel()

	listed, err := client.ListSnapshots(ctx, &snapv1.ListSnapshotsRequest{})
	if err != nil {
		log.Printf("TEST INFO: listing snapshots during interrupt cleanup failed: %s", err)

		return
	}

	for _, snapshot := range listed.GetSnapshots() {
		uid := snapshot.GetUid()
		if err := DeleteSnapshot(client, uid); err != nil {
			log.Printf("TEST INFO: deleting snapshot %s failed: %s", uid, err)

			continue
		}

		log.Printf("TEST INFO: snapshot %s is deleted", uid)
	}
}

// killRemainingVMM stops any VMM or virtiofsd process recorded in stateDir
// after verifying that the PID still belongs to the expected binary. It is a
// best-effort fallback when flintlockd could not delete a MicroVM during
// interrupt cleanup, so that no VMM keeps thinpool devices open.
func killRemainingVMM(stateDir string) {
	for _, provider := range KnownProviders() {
		pid, err := VerifyVMM(stateDir, provider)
		if err != nil {
			continue
		}

		log.Printf("TEST INFO: stopping remaining %s VMM process %d", provider.Name, pid)
		terminatePID(pid)
	}

	if pid, err := VerifyVirtioFSD(stateDir, VirtioFSDBin); err == nil {
		log.Printf("TEST INFO: stopping remaining virtiofsd process %d", pid)
		terminatePID(pid)
	}
}

func terminatePID(pid int) {
	_ = syscall.Kill(pid, syscall.SIGTERM)

	deadline := time.Now().Add(pidStopTimeout)
	for time.Now().Before(deadline) {
		if !PidRunning(pid) {
			return
		}

		time.Sleep(pidStopPolling)
	}

	_ = syscall.Kill(pid, syscall.SIGKILL)
}
