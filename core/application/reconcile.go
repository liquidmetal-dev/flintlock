package application

import (
	"context"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/liquidmetal-dev/flintlock/api/events"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/plans"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	portsctx "github.com/liquidmetal-dev/flintlock/core/ports/context"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
	"github.com/liquidmetal-dev/flintlock/pkg/planner"
)

const (
	backoffBaseInSeconds    = 20
	lockedRequeueDelay      = 5 * time.Second
	restoreCleanupTimeout   = 30 * time.Second
	restoreSaveStateTimeout = 10 * time.Second
)

// ReconcileMicroVM reconciles the microvm while it holds its lock. When other work,
// such as a snapshot capture, holds the lock, it returns at once and the microvm is
// reconciled again after lockedRequeueDelay.
func (a *app) ReconcileMicroVM(ctx context.Context, vmid models.VMID) error {
	logger := log.GetLogger(ctx).WithField("action", "reconcile")

	if !a.vmLocks.TryLock(vmid.UID()) {
		logger.Infof("microvm %s is locked, reconciling it again in %s", vmid.String(), a.lockedRequeueDelay)
		a.publishUpdatedAfter(logger, vmid, a.lockedRequeueDelay)

		return nil
	}

	defer a.vmLocks.Unlock(vmid.UID())

	logger.Debugf("Getting spec for %s", vmid.String())

	spec, err := a.ports.Repo.Get(ctx, ports.RepositoryGetOptions{
		Name:      vmid.Name(),
		Namespace: vmid.Namespace(),
		UID:       vmid.UID(),
	})
	if err != nil {
		return fmt.Errorf("getting microvm spec for reconcile: %w", err)
	}

	return a.reconcile(ctx, spec, logger)
}

func (a *app) plan(spec *models.MicroVM, logger *logrus.Entry) planner.Plan {
	l := logger.WithField("stage", "plan")
	l.Info("Generate plan")

	// Delete only if the spec was marked as deleted.
	if spec.Spec.DeletedAt != 0 {
		input := &plans.DeletePlanInput{
			StateDirectory:  a.cfg.RootStateDir,
			SocketDirectory: a.cfg.SocketDir,
			VM:              spec,
		}

		return plans.MicroVMDeletePlan(input)
	}

	input := &plans.CreateOrUpdatePlanInput{
		StateDirectory:         a.cfg.RootStateDir,
		SocketDirectory:        a.cfg.SocketDir,
		VM:                     spec,
		VMMStartTimeout:        a.cfg.VMMStartTimeout,
		GuestAgentReadyTimeout: a.cfg.GuestAgentReadyTimeout,
	}

	return plans.MicroVMCreateOrUpdatePlan(input)
}

func (a *app) reschedule(ctx context.Context, logger *logrus.Entry, spec *models.MicroVM) error {
	spec.Status.Retry++
	waitTime := time.Duration(spec.Status.Retry*backoffBaseInSeconds) * time.Second
	spec.Status.NotBefore = time.Now().Add(waitTime).Unix()

	logger.Infof(
		"[%d/%d] reconciliation failed, rescheduled for next attempt at %s",
		spec.Status.Retry,
		a.cfg.MaximumRetry,
		time.Unix(spec.Status.NotBefore, 0),
	)

	if _, err := a.ports.Repo.Save(ctx, spec); err != nil {
		return fmt.Errorf("saving spec failed: %w", err)
	}

	a.publishUpdatedAfter(logger, spec.ID, waitTime)

	return nil
}

// publishUpdatedAfter publishes an update event of the microvm after the delay,
// so that the controller reconciles it again.
func (a *app) publishUpdatedAfter(logger *logrus.Entry, vmid models.VMID, delay time.Duration) {
	go func() {
		time.Sleep(delay)

		err := a.ports.EventService.Publish(
			context.Background(),
			defaults.TopicMicroVMEvents,
			&events.MicroVMSpecUpdated{
				UID:       vmid.UID(),
				Namespace: vmid.Namespace(),
				ID:        vmid.Name(),
			},
		)
		if err != nil {
			logger.Errorf("failed to publish an update event for %s", vmid.UID())
		}
	}()
}

func (a *app) reconcile(ctx context.Context, spec *models.MicroVM, logger *logrus.Entry) error {
	localLogger := logger.WithField("vmid", spec.ID.String())
	localLogger.Info("Starting reconciliation")

	if restoreFailed(spec) {
		localLogger.Info("The restore of the microvm failed, it is not retried")

		return nil
	}

	plan := a.plan(spec, localLogger)

	if spec.Status.Retry > a.cfg.MaximumRetry {
		logger.Error(reachedMaximumRetryError{vmid: spec.ID, retries: spec.Status.Retry})

		return a.saveState(ctx, spec, plan, models.FailedState)
	}

	if spec.Status.NotBefore > 0 && time.Now().Before(time.Unix(spec.Status.NotBefore, 0)) {
		return nil
	}

	execCtx := portsctx.WithPorts(ctx, a.ports)

	executionID, err := a.ports.IdentifierService.GenerateRandom()
	if err != nil {
		if scheduleErr := a.reschedule(ctx, localLogger, spec); scheduleErr != nil {
			return fmt.Errorf("rescheduling failed: %w", scheduleErr)
		}

		return fmt.Errorf("generating plan execution id: %w", err)
	}

	actuator := planner.NewActuator()

	stepCount, err := actuator.Execute(execCtx, plan, executionID)
	if err != nil {
		if restorePending(spec) {
			return a.failRestore(execCtx, spec, plan, executionID, err, localLogger)
		}

		if scheduleErr := a.reschedule(ctx, localLogger, spec); scheduleErr != nil {
			return fmt.Errorf("rescheduling failed: %w", scheduleErr)
		}

		return fmt.Errorf("executing plan: %w", err)
	}

	if plan.Name() == plans.MicroVMDeletePlanName {
		return nil
	}

	if stepCount == 0 {
		return nil
	}

	spec.Status.Retry = 0
	spec.Status.NotBefore = 0

	return a.saveState(ctx, spec, plan, reconciledState(spec))
}

// reconciledState is the state of a microvm after a create or update plan ran
// all its steps. The plan pauses the VMM of a microvm whose client wants it paused.
func reconciledState(spec *models.MicroVM) models.MicroVMState {
	if spec.Spec.WantsPaused() {
		return models.PausedState
	}

	return models.CreatedState
}

func (a *app) saveState(ctx context.Context, spec *models.MicroVM, plan planner.Plan, state models.MicroVMState) error {
	plan.Finalise(state)

	if _, err := a.ports.Repo.Save(ctx, spec); err != nil {
		return fmt.Errorf("saving spec after plan execution: %w", err)
	}

	return nil
}

// restorePending reports whether the microvm is still to be restored from its snapshot.
func restorePending(spec *models.MicroVM) bool {
	return spec.Spec.DeletedAt == 0 && spec.Spec.SnapshotSource.RestorePending()
}

// restoreFailed reports whether the restore of the microvm failed. A failed
// restore is not retried: the microvm stays failed until it is deleted.
func restoreFailed(spec *models.MicroVM) bool {
	return restorePending(spec) && spec.Status.State == models.FailedState
}

// failRestore removes what a failed restore made and reports the microvm failed.
// A clean-up that fails is logged, and the delete of the microvm removes the rest.
func (a *app) failRestore(
	ctx context.Context,
	spec *models.MicroVM,
	plan planner.Plan,
	executionID string,
	restoreErr error,
	logger *logrus.Entry,
) error {
	logger.WithError(restoreErr).Error("Restore failed, removing what it made")

	cleanup := plans.MicroVMRestoreCleanupPlan(&plans.DeletePlanInput{
		StateDirectory:  a.cfg.RootStateDir,
		SocketDirectory: a.cfg.SocketDir,
		VM:              spec,
	})

	cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), restoreCleanupTimeout)
	defer cancelCleanup()

	if _, err := planner.NewActuator().Execute(cleanupCtx, cleanup, executionID); err != nil {
		logger.WithError(err).Error("Cleaning up the failed restore")
	}

	saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), restoreSaveStateTimeout)
	defer cancelSave()

	return a.saveState(saveCtx, spec, plan, models.FailedState)
}
