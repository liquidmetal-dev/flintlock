package plans

import (
	"context"
	"fmt"
	"time"

	"github.com/liquidmetal-dev/flintlock/core/steps/cloudinit"

	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	portsctx "github.com/liquidmetal-dev/flintlock/core/ports/context"
	"github.com/liquidmetal-dev/flintlock/core/steps/microvm"
	"github.com/liquidmetal-dev/flintlock/core/steps/network"
	"github.com/liquidmetal-dev/flintlock/core/steps/runtime"
	"github.com/liquidmetal-dev/flintlock/core/steps/snapshot"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
	"github.com/liquidmetal-dev/flintlock/pkg/planner"
)

// restoreReadyPollInterval is the time between two checks of the VMM or the
// guest-agent during a snapshot restore. A restored guest answers within
// milliseconds, so a shorter interval avoids a 250ms stall if the first probe
// races with the VMM resuming.
const restoreReadyPollInterval = 20 * time.Millisecond

type CreateOrUpdatePlanInput struct {
	StateDirectory         string
	SocketDirectory        string
	VM                     *models.MicroVM
	VMMStartTimeout        time.Duration
	GuestAgentReadyTimeout time.Duration
}

func MicroVMCreateOrUpdatePlan(input *CreateOrUpdatePlanInput) planner.Plan {
	return &microvmCreateOrUpdatePlan{
		vm:                     input.VM,
		stateDir:               input.StateDirectory,
		socketRoot:             models.SocketRoot(input.SocketDirectory, input.VM.ID),
		vmmStartTimeout:        input.VMMStartTimeout,
		guestAgentReadyTimeout: input.GuestAgentReadyTimeout,
		steps:                  []planner.Procedure{},
	}
}

type microvmCreateOrUpdatePlan struct {
	vm                     *models.MicroVM
	stateDir               string
	socketRoot             string
	vmmStartTimeout        time.Duration
	guestAgentReadyTimeout time.Duration

	steps []planner.Procedure
}

func (p *microvmCreateOrUpdatePlan) Name() string {
	return MicroVMCreateOrUpdatePlanName
}

func (p *microvmCreateOrUpdatePlan) Create(ctx context.Context) ([]planner.Procedure, error) {
	logger := log.GetLogger(ctx).WithField("component", "plans").WithField("planType", "microvmCreateOrUpdatePlan")
	logger.Tracef("creating CreateOrUpdate plan for microvm: %s", p.vm.ID)

	ports, ok := portsctx.GetPorts(ctx)
	if !ok {
		return nil, portsctx.ErrPortsMissing
	}

	provider, ok := ports.MicrovmProviders[p.vm.Spec.Provider]
	if !ok {
		return nil, fmt.Errorf("microvm provider %s isn't available", p.vm.Spec.Provider)
	}

	if p.vm.Spec.DeletedAt != 0 {
		return []planner.Procedure{}, nil
	}

	p.clearPlanList()
	p.ensureStatus()

	if err := p.addStep(ctx, runtime.NewCreateDirectory(p.stateDir, defaults.DataDirPerm, ports.FileSystem)); err != nil {
		return nil, fmt.Errorf("adding root dir step: %w", err)
	}

	socketDirStep := runtime.NewCreateDirectory(p.socketRoot, defaults.DataDirPerm, ports.FileSystem)
	if err := p.addStep(ctx, socketDirStep); err != nil {
		return nil, fmt.Errorf("adding socket dir step: %w", err)
	}

	if p.vm.Spec.SnapshotSource.RestorePending() {
		if err := p.addRestoreSteps(ctx, provider, ports); err != nil {
			return nil, err
		}

		return p.steps, nil
	}

	// MicroVM provider doesn't have virtiofs
	if provider.Capabilities().Has(models.VirtioFSCapability) {
		if err := p.addVirtioFSSteps(ctx, p.vm, ports.VirtioFSService); err != nil {
			return nil, fmt.Errorf("adding virtiofs steps: %w", err)
		}
	}

	// Images
	if err := p.addImageSteps(ctx, p.vm, provider, ports); err != nil {
		return nil, fmt.Errorf("adding image steps: %w", err)
	}
	if len(p.vm.Spec.AdditionalVolumes) > 0 {
		if err := p.addStep(ctx, cloudinit.NewDiskMountStep(p.vm, provider)); err != nil {
			return nil, fmt.Errorf("adding mount step: %w", err)
		}
	}

	// Network interfaces
	if err := p.addNetworkSteps(ctx, p.vm, ports.NetworkService); err != nil {
		return nil, fmt.Errorf("adding network steps: %w", err)
	}

	vmmWait := microvm.WaitConfig{
		Timeout:  p.vmmStartTimeout,
		Interval: defaults.ReadyPollInterval,
		Clock:    ports.Clock,
	}

	// MicroVM provider create
	if err := p.addStep(ctx, microvm.NewCreateStep(p.vm, provider, vmmWait)); err != nil {
		return nil, fmt.Errorf("adding microvm create step: %w", err)
	}

	// MicroVM provider doesn't auto-start
	if !provider.Capabilities().Has(models.AutoStartCapability) {
		if err := p.addStep(ctx, microvm.NewStartStep(p.vm, provider, vmmWait)); err != nil {
			return nil, fmt.Errorf("adding microvm start step: %w", err)
		}
	}

	if err := p.addStep(ctx, microvm.NewVMMRunningStep(p.vm, provider, vmmWait)); err != nil {
		return nil, fmt.Errorf("adding vmm running step: %w", err)
	}

	if err := p.addStep(ctx, p.guestAgentReadyStep(provider, ports, defaults.ReadyPollInterval)); err != nil {
		return nil, fmt.Errorf("adding guest-agent ready step: %w", err)
	}

	// The pause comes last, so that a VMM that starts again boots its guest first.
	if err := p.addStep(ctx, microvm.NewPauseStep(p.vm, provider)); err != nil {
		return nil, fmt.Errorf("adding microvm pause step: %w", err)
	}

	return p.steps, nil
}

// addRestoreSteps adds the steps that restore the microvm from its snapshot, in
// place of the steps that provision its root volume and boot it. A restore
// pulls no image: the kernel and the initrd are in the snapshot.
func (p *microvmCreateOrUpdatePlan) addRestoreSteps(
	ctx context.Context,
	provider ports.MicroVMService,
	svcs *ports.Collection,
) error {
	if svcs.SnapshotRepo == nil {
		return errSnapshotRepoMissing
	}

	if svcs.VolumeService == nil {
		return errVolumeServiceMissing
	}

	root := &p.vm.Spec.RootVolume
	if !root.IsOverlay() {
		return errRestoreRootNotOverlay
	}

	snapshotDir := svcs.SnapshotRepo.Dir(p.vm.Spec.SnapshotSource.Snapshot.UID)

	if err := p.addNetworkSteps(ctx, p.vm, svcs.NetworkService); err != nil {
		return fmt.Errorf("adding network steps: %w", err)
	}

	rootStatus, ok := p.vm.Status.Volumes[root.ID]
	if !ok {
		rootStatus = &models.VolumeStatus{}
		p.vm.Status.Volumes[root.ID] = rootStatus
	}

	vmmWait := microvm.WaitConfig{
		Timeout:  p.vmmStartTimeout,
		Interval: restoreReadyPollInterval,
		Clock:    svcs.Clock,
	}

	steps := []planner.Procedure{
		runtime.NewVolumeRestore(&p.vm.ID, root, rootStatus, snapshotDir, svcs.VolumeService, svcs.FileSystem),
		snapshot.NewAddRef(p.vm, svcs.SnapshotRepo),
		microvm.NewRestoreStep(p.vm, provider, snapshotDir, vmmWait),
		p.guestAgentReadyStep(provider, svcs, restoreReadyPollInterval),
		microvm.NewRestoredStep(p.vm, svcs.EventService),
	}

	for _, step := range steps {
		if err := p.addStep(ctx, step); err != nil {
			return fmt.Errorf("adding restore step %s: %w", step.Name(), err)
		}
	}

	return nil
}

func (p *microvmCreateOrUpdatePlan) guestAgentReadyStep(
	provider ports.MicroVMService,
	svcs *ports.Collection,
	interval time.Duration,
) planner.Procedure {
	agentWait := microvm.WaitConfig{
		Timeout:  p.guestAgentReadyTimeout,
		Interval: interval,
		Clock:    svcs.Clock,
	}

	return microvm.NewGuestAgentReadyStep(p.vm, provider, svcs.GuestAgent, agentWait)
}

func (p *microvmCreateOrUpdatePlan) Finalise(state models.MicroVMState) {
	p.vm.Status.State = state
}

// This is the most important function in the codebase DO NOT REMOVE
// Without this, the Create will always return the full origin list of steps
// and the State will never be saved, meaning the steps will always return true
// on ShouldDo. The loop will be infinite.
func (p *microvmCreateOrUpdatePlan) clearPlanList() {
	p.steps = []planner.Procedure{}
}

func (p *microvmCreateOrUpdatePlan) addStep(ctx context.Context, step planner.Procedure) error {
	shouldDo, err := step.ShouldDo(ctx)
	if err != nil {
		return fmt.Errorf("checking if step %s should be included in plan: %w", step.Name(), err)
	}

	if shouldDo {
		p.steps = append(p.steps, step)
	}

	return nil
}

func (p *microvmCreateOrUpdatePlan) addVirtioFSSteps(ctx context.Context,
	vm *models.MicroVM,
	vfsService ports.VirtioFSService,
) error {
	for i := range vm.Spec.AdditionalVolumes {
		vol := vm.Spec.AdditionalVolumes[i]
		if vol.Source.VirtioFS != nil {
			status, ok := vm.Status.Volumes[vol.ID]
			if !ok {
				status = &models.VolumeStatus{}
				vm.Status.Volumes[vol.ID] = status
			}
			if err := p.addStep(ctx, runtime.NewVirtioFSMount(&vm.ID, &vol, status, vfsService)); err != nil {
				return fmt.Errorf("adding volume mount step: %w", err)
			}
		}
	}

	return nil
}

func (p *microvmCreateOrUpdatePlan) addImageSteps(ctx context.Context,
	vm *models.MicroVM,
	provider ports.MicroVMService,
	svcs *ports.Collection,
) error {
	imageSvc := svcs.ImageService

	if err := p.addRootVolumeStep(ctx, vm, svcs); err != nil {
		return err
	}

	for i := range vm.Spec.AdditionalVolumes {
		vol := vm.Spec.AdditionalVolumes[i]
		if vol.Source.Container != nil {
			status, ok := vm.Status.Volumes[vol.ID]
			if !ok {
				status = &models.VolumeStatus{}
				vm.Status.Volumes[vol.ID] = status
			}
			if err := p.addStep(ctx, runtime.NewVolumeMount(&vm.ID, &vol, status, imageSvc)); err != nil {
				return fmt.Errorf("adding volume mount step: %w", err)
			}
		}
	}

	needBoot, err := p.needsBootImages(ctx, provider)
	if err != nil {
		return err
	}

	if !needBoot {
		return nil
	}

	if string(vm.Spec.Kernel.Image) != "" {
		if err := p.addStep(ctx, runtime.NewKernelMount(vm, imageSvc)); err != nil {
			return fmt.Errorf("adding kernel mount step: %w", err)
		}
	}

	if vm.Spec.Initrd != nil {
		if err := p.addStep(ctx, runtime.NewInitrdMount(vm, imageSvc)); err != nil {
			return fmt.Errorf("adding initrd mount step: %w", err)
		}
	}

	return nil
}

// needsBootImages reports whether the plan needs to pull and mount the kernel
// and initrd images. A restored microvm boots from its snapshot memory, so it
// needs them only if its VMM stops and has to cold-boot.
func (p *microvmCreateOrUpdatePlan) needsBootImages(
	ctx context.Context,
	provider ports.MicroVMService,
) (bool, error) {
	if p.vm.Spec.SnapshotSource == nil {
		return true, nil
	}

	state, err := provider.State(ctx, p.vm.ID.String())
	if err != nil {
		return false, fmt.Errorf("checking if microvm is running: %w", err)
	}

	return state != ports.MicroVMStateRunning && state != ports.MicroVMStatePaused, nil
}

// addRootVolumeStep adds the step that provisions the root volume. A root in
// overlay mode gets the OverlayVolumeMount step, which uses VolumeService.
// A root in full mode keeps the VolumeMount step, which uses ImageService.
func (p *microvmCreateOrUpdatePlan) addRootVolumeStep(ctx context.Context,
	vm *models.MicroVM,
	svcs *ports.Collection,
) error {
	root := &vm.Spec.RootVolume

	rootStatus, ok := vm.Status.Volumes[root.ID]
	if !ok {
		rootStatus = &models.VolumeStatus{}
		vm.Status.Volumes[root.ID] = rootStatus
	}

	if root.Source.Container == nil {
		return nil
	}

	if !root.IsOverlay() {
		if err := p.addStep(ctx, runtime.NewVolumeMount(&vm.ID, root, rootStatus, svcs.ImageService)); err != nil {
			return fmt.Errorf("adding root volume mount step: %w", err)
		}

		return nil
	}

	if svcs.VolumeService == nil {
		return errVolumeServiceMissing
	}

	step := runtime.NewOverlayVolumeMount(&vm.ID, root, rootStatus, svcs.VolumeService, svcs.FileSystem)
	if err := p.addStep(ctx, step); err != nil {
		return fmt.Errorf("adding overlay root volume mount step: %w", err)
	}

	return nil
}

func (p *microvmCreateOrUpdatePlan) addNetworkSteps(ctx context.Context,
	vm *models.MicroVM,
	networkSvc ports.NetworkService,
) error {
	for i := range vm.Spec.NetworkInterfaces {
		iface := vm.Spec.NetworkInterfaces[i]

		status, ok := vm.Status.NetworkInterfaces[iface.GuestDeviceName]
		if !ok {
			status = &models.NetworkInterfaceStatus{}
			vm.Status.NetworkInterfaces[iface.GuestDeviceName] = status
		}

		step := network.NewNetworkInterfaceWithName(
			&vm.ID,
			&iface,
			status,
			overrideHostDeviceName(vm, iface.GuestDeviceName),
			networkSvc,
		)
		if err := p.addStep(ctx, step); err != nil {
			return fmt.Errorf("adding create network interface step: %w", err)
		}
	}

	return nil
}

func overrideHostDeviceName(vm *models.MicroVM, guestDeviceName string) string {
	if vm.Spec.SnapshotSource == nil {
		return ""
	}

	for _, override := range vm.Spec.SnapshotSource.NetworkOverrides {
		if override.GuestDeviceName == guestDeviceName {
			return override.HostDeviceName
		}
	}

	return ""
}

func (p *microvmCreateOrUpdatePlan) ensureStatus() {
	if p.vm.Status.Volumes == nil {
		p.vm.Status.Volumes = models.VolumeStatuses{}
	}

	if p.vm.Status.NetworkInterfaces == nil {
		p.vm.Status.NetworkInterfaces = models.NetworkInterfaceStatuses{}
	}

	// If we are going through the create/update steps, then switch to pending first.
	// When all is done and successful it will be put to created.
	p.vm.Status.State = models.PendingState
}
