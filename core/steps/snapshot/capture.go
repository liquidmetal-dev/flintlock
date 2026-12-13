package snapshot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/spf13/afero"

	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
)

const (
	abortResumeTimeout   = 15 * time.Second
	abortInFlightTimeout = 30 * time.Second
	abortRemoveTimeout   = 15 * time.Second
)

// Locker locks a microvm by its uid.
type Locker interface {
	// Lock takes the lock of the microvm, and waits until it is free.
	Lock(uid string)
	// Unlock releases the lock of the microvm.
	Unlock(uid string)
}

// PauseBudgetExceededError tells that the source microvm was paused for longer
// than the pause budget allows.
type PauseBudgetExceededError struct {
	Budget time.Duration
}

// Error returns the error message.
func (e *PauseBudgetExceededError) Error() string {
	return fmt.Sprintf("pause budget of %s exceeded", e.Budget)
}

// CaptureInput is the input of a capture.
type CaptureInput struct {
	// Snapshot is the record of the snapshot.
	Snapshot *models.Snapshot
	// VM is the source microvm as the caller read it. The capture reads it
	// again from Repo once it holds the lock of the source.
	VM *models.MicroVM
	// Dir is the directory of the snapshot on the host.
	Dir string
	// PauseBudget is the longest time that the VMM snapshot and the disk
	// capture can keep the source paused.
	PauseBudget time.Duration
	// FlintlockVersion is the version of flintlock written to the descriptor.
	FlintlockVersion string

	Repo      ports.MicroVMRepository
	Provider  ports.MicroVMService
	Volumes   ports.VolumeService
	Images    ports.ImageService
	HostInfo  ports.HostInfoService
	Snapshots ports.SnapshotRepository
	Locks     Locker
	FS        afero.Fs
	Clock     func() time.Time
}

// Capture is the state that the steps of one capture share. Use NewCapture.
type Capture struct {
	in CaptureInput
	vm *models.MicroVM

	lockedUID      string
	pauseAttempted bool
	paused         bool
	pausedAt       time.Time
	pauseDeadline  time.Time
	volume         *models.CapturedVolume
	inFlight       <-chan error
}

// NewCapture returns the state of a capture that has not started.
func NewCapture(in CaptureInput) *Capture {
	return &Capture{in: in, vm: in.VM}
}

// Abort makes the source and the snapshot directory safe after a step failed
// with cause. It resumes the source if it is paused (or reconciles an attempted
// pause whose outcome is uncertain), releases the lock of the source, waits for
// any unfinished capture work to finish before removing snapshot files, and
// returns cause along with any abort errors.
func (c *Capture) Abort(ctx context.Context, cause error) error {
	// The context may be the reason the step failed, and the source must be
	// resumed regardless.
	baseCtx := context.WithoutCancel(ctx)
	logger := c.logger(baseCtx)

	err := cause

	if resumeErr := c.reconcilePauseOnAbort(baseCtx, logger); resumeErr != nil {
		err = fmt.Errorf("%w; %w", err, resumeErr)
	}

	c.unlock()

	if !c.waitInFlight(baseCtx, logger) {
		return err
	}

	removeCtx, cancelRemove := context.WithTimeout(baseCtx, abortRemoveTimeout)
	defer cancelRemove()

	if removeErr := c.in.Snapshots.RemoveFiles(removeCtx, c.in.Snapshot.UID); removeErr != nil {
		logger.WithError(removeErr).Error("removing the files of a failed snapshot")

		err = fmt.Errorf("%w; and removing the files of the snapshot failed: %w", err, removeErr)
	}

	return err
}

func (c *Capture) reconcilePauseOnAbort(baseCtx context.Context, logger *logrus.Entry) error {
	if !c.paused && !c.pauseAttempted {
		return nil
	}

	resumeCtx, cancel := context.WithTimeout(baseCtx, abortResumeTimeout)
	defer cancel()

	if c.paused {
		if resumeErr := c.resume(resumeCtx); resumeErr != nil {
			logger.WithError(resumeErr).Error("resuming the source microvm after a failed snapshot")

			return fmt.Errorf("and resuming the source microvm failed: %w", resumeErr)
		}

		return nil
	}

	c.pauseAttempted = false

	state, stateErr := c.in.Provider.State(resumeCtx, c.vm.ID.String())
	if stateErr != nil {
		logger.WithError(stateErr).Error("checking the source microvm state after a failed pause")

		return fmt.Errorf("and checking the source microvm state failed: %w", stateErr)
	}

	if state != ports.MicroVMStatePaused {
		return nil
	}

	if resumeErr := c.resume(resumeCtx); resumeErr != nil {
		logger.WithError(resumeErr).Error("resuming the source microvm after an uncertain pause")

		return fmt.Errorf("and resuming the source microvm failed: %w", resumeErr)
	}

	return nil
}

// waitInFlight coordinates unfinished capture work that outlived the pause
// budget before RemoveFiles runs, so late writes cannot repopulate the
// snapshot directory after cleanup. If the operation stays blocked past the
// grace period, file cleanup is deferred until it eventually exits.
func (c *Capture) waitInFlight(baseCtx context.Context, logger *logrus.Entry) bool {
	if c.inFlight == nil {
		return true
	}

	inFlight := c.inFlight
	c.inFlight = nil

	waitCtx, cancel := context.WithTimeout(baseCtx, abortInFlightTimeout)
	defer cancel()

	select {
	case <-inFlight:
		return true
	case <-waitCtx.Done():
		logger.Warn("capture operation still running after abort grace period; deferring file cleanup until it exits")

		go func() {
			<-inFlight

			bgCtx, bgCancel := context.WithTimeout(baseCtx, abortRemoveTimeout)
			defer bgCancel()

			if removeErr := c.in.Snapshots.RemoveFiles(bgCtx, c.in.Snapshot.UID); removeErr != nil {
				logger.WithError(removeErr).Error("removing the files of a failed snapshot after late exit")
			}
		}()

		return false
	}
}

func (c *Capture) lock(_ context.Context) error {
	c.lockedUID = c.vm.ID.UID()
	c.in.Locks.Lock(c.lockedUID)

	return nil
}

func (c *Capture) unlock() {
	if c.lockedUID == "" {
		return
	}

	c.in.Locks.Unlock(c.lockedUID)
	c.lockedUID = ""
}

func (c *Capture) pause(ctx context.Context) error {
	c.pauseAttempted = true
	c.pausedAt = c.in.Clock()

	if err := c.in.Provider.Pause(ctx, c.vm); err != nil {
		return fmt.Errorf("pausing microvm %s: %w", c.vm.ID, err)
	}

	c.paused = true
	c.pauseAttempted = false
	c.pauseDeadline = time.Now().Add(c.in.PauseBudget)

	return nil
}

func (c *Capture) resume(ctx context.Context) error {
	if err := c.in.Provider.Resume(ctx, c.vm); err != nil {
		return fmt.Errorf("resuming microvm %s: %w", c.vm.ID, err)
	}

	c.paused = false
	c.pauseAttempted = false

	c.logger(ctx).WithField("pause_time", c.in.Clock().Sub(c.pausedAt).String()).Info("resumed the source microvm")

	return nil
}

// withinBudget runs fn with a context that ends when the pause budget is
// spent. If fn stalls in an uncancellable call past the deadline, withinBudget
// returns PauseBudgetExceededError immediately and records the unfinished
// operation so Abort can resume the guest right away and coordinate file
// cleanup once fn exits.
func (c *Capture) withinBudget(ctx context.Context, fn func(ctx context.Context) error) error {
	budgetCtx, cancel := context.WithDeadline(ctx, c.pauseDeadline)

	if err := budgetCtx.Err(); err != nil {
		cancel()

		if c.budgetSpent(ctx, budgetCtx) {
			return &PauseBudgetExceededError{Budget: c.in.PauseBudget}
		}

		return err
	}

	done := make(chan error, 1)

	go func() {
		done <- fn(budgetCtx)
	}()

	select {
	case err := <-done:
		cancel()

		if c.budgetSpent(ctx, budgetCtx) {
			return &PauseBudgetExceededError{Budget: c.in.PauseBudget}
		}

		return err
	case <-budgetCtx.Done():
		cancel()
		c.inFlight = done

		if c.budgetSpent(ctx, budgetCtx) {
			return &PauseBudgetExceededError{Budget: c.in.PauseBudget}
		}

		return ctx.Err()
	}
}

func (c *Capture) budgetSpent(parent, budgetCtx context.Context) bool {
	return parent.Err() == nil && errors.Is(budgetCtx.Err(), context.DeadlineExceeded)
}

func (c *Capture) logger(ctx context.Context) *logrus.Entry {
	return log.GetLogger(ctx).WithFields(logrus.Fields{
		"snapshot": c.in.Snapshot.UID,
		"vmid":     c.vm.ID.String(),
	})
}
