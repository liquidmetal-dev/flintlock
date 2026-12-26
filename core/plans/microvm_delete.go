package plans

import (
	"context"
	"fmt"
	"path"

	"github.com/liquidmetal-dev/flintlock/api/events"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	portsctx "github.com/liquidmetal-dev/flintlock/core/ports/context"
	"github.com/liquidmetal-dev/flintlock/core/steps/event"
	"github.com/liquidmetal-dev/flintlock/core/steps/microvm"
	"github.com/liquidmetal-dev/flintlock/core/steps/network"
	"github.com/liquidmetal-dev/flintlock/core/steps/runtime"
	"github.com/liquidmetal-dev/flintlock/core/steps/snapshot"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
	"github.com/liquidmetal-dev/flintlock/pkg/planner"
)

type DeletePlanInput struct {
	StateDirectory  string
	SocketDirectory string
	VM              *models.MicroVM
}

func MicroVMDeletePlan(input *DeletePlanInput) planner.Plan {
	return newDeletePlan(input)
}

func newDeletePlan(input *DeletePlanInput) *microvmDeletePlan {
	return &microvmDeletePlan{
		vm:         input.VM,
		stateDir:   path.Join(input.StateDirectory, "vm", input.VM.ID.String()),
		vmRoot:     path.Join(input.StateDirectory, "vm"),
		socketRoot: models.SocketRoot(input.SocketDirectory, input.VM.ID),
		steps:      []planner.Procedure{},
	}
}

// MicroVMRestoreCleanupPlan removes what a failed restore made: the VMM, the
// network interfaces, the volumes, the reference to the snapshot and the
// directories. Unlike the delete plan, it keeps the spec and its lease, so that
// the microvm is reported failed until it is deleted.
func MicroVMRestoreCleanupPlan(input *DeletePlanInput) planner.Plan {
	plan := newDeletePlan(input)
	plan.restoreCleanup = true

	return plan
}

type microvmDeletePlan struct {
	vm             *models.MicroVM
	stateDir       string
	vmRoot         string
	socketRoot     string
	restoreCleanup bool

	steps []planner.Procedure
}

func (p *microvmDeletePlan) Name() string {
	if p.restoreCleanup {
		return MicroVMRestoreCleanupPlanName
	}

	return MicroVMDeletePlanName
}

// Create will create a plan to delete a microvm.
func (p *microvmDeletePlan) Create(ctx context.Context) ([]planner.Procedure, error) {
	logger := log.GetLogger(ctx)
	logger.Debugf("deleting plan for microvm %s", p.vm.ID)

	ports, ok := portsctx.GetPorts(ctx)
	if !ok {
		return nil, portsctx.ErrPortsMissing
	}

	provider, ok := ports.MicrovmProviders[p.vm.Spec.Provider]
	if !ok {
		return nil, fmt.Errorf("microvm provider %s isn't available", p.vm.Spec.Provider)
	}

	if p.vm.Spec.DeletedAt == 0 && !p.restoreCleanup {
		return []planner.Procedure{}, nil
	}

	p.clearPlanList()

	// MicroVM provider delete
	if err := p.addStep(ctx, microvm.NewDeleteStep(p.vm, provider)); err != nil {
		return nil, fmt.Errorf("adding microvm delete step: %w", err)
	}
	if provider.Capabilities().Has(models.VirtioFSCapability) {
		if err := p.addVirtioFSSteps(ctx, p.vm, ports.VirtioFSService, provider); err != nil {
			return nil, fmt.Errorf("adding virtiofs steps: %w", err)
		}
	}

	if !p.restoreCleanup {
		if err := p.addStep(ctx, runtime.NewRepoRelease(p.vm, ports.Repo)); err != nil {
			return nil, fmt.Errorf("adding release lease step: %w", err)
		}
	}

	// Network interfaces
	if err := p.addNetworkSteps(ctx, p.vm, ports.NetworkService); err != nil {
		return nil, fmt.Errorf("adding network steps: %w", err)
	}

	// The overlay root is released before its directory is deleted, so the
	// base sweep sees the link go.
	if err := p.addVolumeReleaseStep(ctx, p.vm, ports); err != nil {
		return nil, fmt.Errorf("adding volume release step: %w", err)
	}

	// The reference is released while the state directory exists, which is
	// how the step knows it has not run.
	if p.vm.Spec.SnapshotSource != nil {
		if ports.SnapshotRepo == nil {
			return nil, errSnapshotRepoMissing
		}

		step := snapshot.NewReleaseRef(p.vm, ports.SnapshotRepo, p.stateDir, ports.FileSystem)
		if err := p.addStep(ctx, step); err != nil {
			return nil, fmt.Errorf("adding release snapshot reference step: %w", err)
		}
	}

	if err := p.addStep(
		ctx,
		runtime.NewDeleteDirectoryAndEmptyParents(p.stateDir, p.vmRoot, ports.FileSystem),
	); err != nil {
		return nil, fmt.Errorf("adding root dir step: %w", err)
	}

	if err := p.addStep(ctx, runtime.NewDeleteDirectory(p.socketRoot, ports.FileSystem)); err != nil {
		return nil, fmt.Errorf("adding socket dir step: %w", err)
	}

	if len(p.steps) != 0 && !p.restoreCleanup {
		publishStep := event.NewPublish(
			defaults.TopicMicroVMEvents,
			&events.MicroVMSpecDeleted{
				UID: p.vm.ID.UID(),
			},
			ports.EventService,
		)
		if err := p.addStep(ctx, publishStep); err != nil {
			return nil, fmt.Errorf("adding publish event: %w", err)
		}
	}

	return p.steps, nil
}

func (p *microvmDeletePlan) Finalise(_ models.MicroVMState) {
}

// This is the most important function in the codebase DO NOT REMOVE
// Without this, the Delete will always return the full origin list of steps
// and the State will never be saved, meaning the steps will always return true
// on ShouldDo. The loop will be infinite.
func (p *microvmDeletePlan) clearPlanList() {
	p.steps = []planner.Procedure{}
}

func (p *microvmDeletePlan) addStep(ctx context.Context, step planner.Procedure) error {
	shouldDo, err := step.ShouldDo(ctx)
	if err != nil {
		return fmt.Errorf("checking if step %s should be included in plan: %w", step.Name(), err)
	}

	if shouldDo {
		p.steps = append(p.steps, step)
	}

	return nil
}

// addVolumeReleaseStep adds the VolumeRelease step for a root volume in
// overlay mode. A root in full mode has nothing to release: its snapshot
// goes with the containerd lease.
func (p *microvmDeletePlan) addVolumeReleaseStep(ctx context.Context,
	vm *models.MicroVM,
	svcs *ports.Collection,
) error {
	if !vm.Spec.RootVolume.IsOverlay() {
		return nil
	}

	if svcs.VolumeService == nil {
		return errVolumeServiceMissing
	}

	step := runtime.NewVolumeRelease(vm, p.stateDir, svcs.VolumeService, svcs.FileSystem)
	if err := p.addStep(ctx, step); err != nil {
		return fmt.Errorf("adding volume release step: %w", err)
	}

	return nil
}

func (p *microvmDeletePlan) addNetworkSteps(
	ctx context.Context,
	vm *models.MicroVM,
	networkSvc ports.NetworkService,
) error {
	for i := range vm.Spec.NetworkInterfaces {
		iface := vm.Spec.NetworkInterfaces[i]
		ifaceStats := vm.Status.NetworkInterfaces[iface.GuestDeviceName]

		step := network.DeleteNetworkInterface(&vm.ID, ifaceStats, networkSvc)

		if err := p.addStep(ctx, step); err != nil {
			return fmt.Errorf("adding delete network interface step: %w", err)
		}
	}

	return nil
}

func (p *microvmDeletePlan) addVirtioFSSteps(
	ctx context.Context,
	vm *models.MicroVM,
	vfsService ports.VirtioFSService,
	vmService ports.MicroVMService,
) error {
	for i := range vm.Spec.AdditionalVolumes {
		vol := vm.Spec.AdditionalVolumes[i]
		if vol.Source.VirtioFS != nil {
			status := vm.Status.Volumes[vol.ID]
			if status != nil && status.Mount.Source != "" {
				step := runtime.NewDeleteVirtioFSMount(&vm.ID, &vol, status, vmService, vfsService)
				if err := p.addStep(ctx, step); err != nil {
					return fmt.Errorf("adding delete network interface step: %w", err)
				}
			}
		}
	}

	return nil
}
