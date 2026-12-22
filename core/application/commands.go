package application

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/sirupsen/logrus"
	"sigs.k8s.io/yaml"

	"github.com/liquidmetal-dev/flintlock/api/events"
	"github.com/liquidmetal-dev/flintlock/client/cloudinit"
	"github.com/liquidmetal-dev/flintlock/client/cloudinit/instance"
	coreerrs "github.com/liquidmetal-dev/flintlock/core/errors"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
	"github.com/liquidmetal-dev/flintlock/pkg/validation"
)

const (
	MetadataInterfaceName = models.MetadataInterfaceName
)

func (a *app) CreateMicroVM(ctx context.Context, mvm *models.MicroVM) (*models.MicroVM, error) {
	logger := log.GetLogger(ctx).WithField("component", "app")
	logger.Debug("creating microvm")

	if mvm == nil {
		return nil, coreerrs.ErrSpecRequired
	}

	if mvm.Spec.SnapshotSource != nil {
		return a.restoreMicroVM(ctx, mvm)
	}

	logger.Trace("validating model")
	validator := validation.NewValidator()
	if validErr := validator.ValidateStruct(mvm); validErr != nil {
		return nil, fmt.Errorf("an error occurred when attempting to validate microvm spec: %w", validErr)
	}

	if mvm.ID.IsEmpty() {
		name, err := a.ports.IdentifierService.GenerateRandom()
		if err != nil {
			return nil, fmt.Errorf("generating random name for microvm: %w", err)
		}

		vmid, err := models.NewVMID(name, defaults.MicroVMNamespace, "")
		if err != nil {
			return nil, fmt.Errorf("creating vmid: %w", err)
		}

		mvm.ID = *vmid
	}

	if mvm.Spec.Provider == "" {
		mvm.Spec.Provider = a.cfg.DefaultProvider
	}
	provider, ok := a.ports.MicrovmProviders[mvm.Spec.Provider]
	if !ok {
		return nil, fmt.Errorf("microvm provider %s isn't available", mvm.Spec.Provider)
	}
	logger = logger.WithField("microvm-provider", mvm.Spec.Provider)

	uid, err := a.ports.IdentifierService.GenerateRandom()
	if err != nil {
		return nil, fmt.Errorf("generating random ID for microvm: %w", err)
	}

	mvm.ID.SetUID(uid)
	logger = logger.WithField("vmid", mvm.ID)

	if err := a.checkMicroVMNotExists(ctx, mvm.ID); err != nil {
		return nil, err
	}

	if err := checkProviderCapabilities(mvm, provider); err != nil {
		return nil, err
	}

	if err := a.setDefaultInitrd(mvm, logger); err != nil {
		return nil, err
	}

	err = a.addInstanceData(mvm, logger)
	if err != nil {
		return nil, fmt.Errorf("adding instance data: %w", err)
	}
	if provider.Capabilities().Has(models.MetadataServiceCapability) {
		a.addMetadataInterface(mvm)
	}

	return a.saveNewMicroVM(ctx, mvm)
}

func (a *app) checkMicroVMNotExists(ctx context.Context, vmid models.VMID) error {
	foundMvm, err := a.ports.Repo.Get(ctx, ports.RepositoryGetOptions{
		UID: vmid.UID(),
	})
	if err != nil {
		if !coreerrs.IsSpecNotFound(err) {
			return fmt.Errorf("checking to see if spec exists: %w", err)
		}
	}

	if foundMvm != nil {
		id := foundMvm.ID
		if id.UID() == "" {
			id = vmid
		}

		return coreerrs.NewSpecAlreadyExists(id.Name(), id.Namespace(), id.UID())
	}

	return nil
}

// saveNewMicroVM saves the spec of a new microvm as pending and publishes the
// event that starts its reconcile.
func (a *app) saveNewMicroVM(ctx context.Context, mvm *models.MicroVM) (*models.MicroVM, error) {
	createdMVM, err := a.persistNewMicroVM(ctx, mvm)
	if err != nil {
		return nil, err
	}

	if err := a.publishMicroVMCreated(ctx, mvm); err != nil {
		return nil, err
	}

	return createdMVM, nil
}

func (a *app) persistNewMicroVM(ctx context.Context, mvm *models.MicroVM) (*models.MicroVM, error) {
	mvm.Spec.CreatedAt = a.ports.Clock().Unix()
	mvm.Status.State = models.PendingState
	mvm.Status.Retry = 0

	createdMVM, err := a.ports.Repo.Save(ctx, mvm)
	if err != nil {
		return nil, fmt.Errorf("saving microvm spec: %w", err)
	}

	return createdMVM, nil
}

func (a *app) publishMicroVMCreated(ctx context.Context, mvm *models.MicroVM) error {
	if err := a.ports.EventService.Publish(ctx, defaults.TopicMicroVMEvents, &events.MicroVMSpecCreated{
		ID:        mvm.ID.Name(),
		Namespace: mvm.ID.Namespace(),
		UID:       mvm.ID.UID(),
	}); err != nil {
		return fmt.Errorf("publishing microvm created event: %w", err)
	}

	return nil
}

// checkProviderCapabilities rejects a spec that requests features the selected
// provider does not support.
func checkProviderCapabilities(mvm *models.MicroVM, provider ports.MicroVMService) error {
	caps := provider.Capabilities()

	if !caps.Has(models.MacvtapCapability) {
		for _, netInt := range mvm.Spec.NetworkInterfaces {
			if netInt.Type == models.IfaceTypeMacvtap {
				return errMacvtapNotSupported
			}
		}
	}

	if !caps.Has(models.VirtioFSCapability) {
		for _, volume := range mvm.Spec.AdditionalVolumes {
			if volume.Source.VirtioFS != nil {
				return errVirtioFSNotSupported
			}
		}
	}

	if mvm.Spec.AllowGuestAgent && !caps.Has(models.VSockCapability) {
		return errGuestAgentNotSupported
	}

	if mvm.Spec.CPUConfig != nil &&
		len(mvm.Spec.CPUConfig.KVMCapabilitiesToDisable) > 0 &&
		!caps.Has(models.KVMCapabilitiesDisableCapability) {
		return errKVMCapabilitiesDisableNotSupported
	}

	return checkVolumeModeCapabilities(mvm, caps)
}

// checkSnapshotCapability rejects a snapshot of a microvm whose provider cannot take one.
func checkSnapshotCapability(provider ports.MicroVMService) error {
	if !provider.Capabilities().Has(models.SnapshotCapability) {
		return errSnapshotNotSupported
	}

	return nil
}

// checkVolumeModeCapabilities rejects a spec whose volumes use a mode the provider
// does not support. Only a volume backed by a container image is provisioned, so a
// volume with no container source needs no mode capability.
func checkVolumeModeCapabilities(mvm *models.MicroVM, caps models.Capabilities) error {
	volumes := append(models.Volumes{mvm.Spec.RootVolume}, mvm.Spec.AdditionalVolumes...)

	for _, volume := range volumes {
		if volume.Source.Container == nil {
			continue
		}

		switch volume.EffectiveMode() {
		case models.VolumeModeOverlay:
			if !caps.Has(models.VolumeOverlayCapability) {
				return errVolumeOverlayNotSupported
			}
		case models.VolumeModeFull:
			if !caps.Has(models.VolumeFullCapability) {
				return errVolumeFullNotSupported
			}
		}
	}

	return nil
}

// setDefaultInitrd writes the configured overlay initrd into a spec whose
// root volume is an overlay and that names no initrd. The stored spec then
// names the initrd the microvm boots with. A daemon with no configured
// initrd has no default, and the spec is rejected with an error that names
// the flag.
func (a *app) setDefaultInitrd(mvm *models.MicroVM, logger *logrus.Entry) error {
	if mvm.Spec.Initrd != nil || !mvm.Spec.RootVolume.IsOverlay() {
		return nil
	}

	image := a.cfg.OverlayInitrdImage
	if image == "" {
		return errOverlayInitrdImageRequired
	}

	logger.Infof("Using default overlay initrd %s", image)

	mvm.Spec.Initrd = &models.Initrd{
		Image:    models.ContainerImage(image),
		Filename: defaults.OverlayInitrdFilename,
	}

	return nil
}

func (a *app) DeleteMicroVM(ctx context.Context, uid string) error {
	logger := log.GetLogger(ctx).WithField("component", "app")
	logger.Trace("deleting microvm")

	if uid == "" {
		return errUIDRequired
	}

	foundMvm, err := a.markForDeletion(ctx, uid)
	if err != nil {
		return err
	}

	if err := a.ports.EventService.Publish(ctx, defaults.TopicMicroVMEvents, &events.MicroVMSpecUpdated{
		ID:        foundMvm.ID.Name(),
		Namespace: foundMvm.ID.Namespace(),
		UID:       foundMvm.ID.UID(),
	}); err != nil {
		return fmt.Errorf("publishing microvm updated event: %w", err)
	}

	return nil
}

// markForDeletion holds the lock of the microvm while it saves the mark, so a
// reconcile cannot save its older copy of the spec over the mark.
func (a *app) markForDeletion(ctx context.Context, uid string) (*models.MicroVM, error) {
	a.vmLocks.Lock(uid)
	defer a.vmLocks.Unlock(uid)

	foundMvm, err := a.ports.Repo.Get(ctx, ports.RepositoryGetOptions{
		UID: uid,
	})
	if err != nil {
		return nil, fmt.Errorf("checking to see if spec exists: %w", err)
	}

	if foundMvm == nil {
		return nil, specNotFoundError{
			uid: uid,
		}
	}

	foundMvm.Spec.DeletedAt = a.ports.Clock().Unix()
	foundMvm.Status.Retry = 0
	// Clear any retry backoff so the delete runs now, not after the backoff expires.
	foundMvm.Status.NotBefore = 0
	foundMvm.Status.State = models.DeletingState

	if _, err := a.ports.Repo.Save(ctx, foundMvm); err != nil {
		return nil, fmt.Errorf("marking microvm spec for deletion: %w", err)
	}

	return foundMvm, nil
}

func (a *app) addInstanceData(vm *models.MicroVM, logger *logrus.Entry) error {
	instanceData := instance.New()

	meta := vm.Spec.Metadata[cloudinit.InstanceDataKey]
	if meta != "" {
		logger.Info("Instance metadata exists")

		data, err := base64.StdEncoding.DecodeString(meta)
		if err != nil {
			return fmt.Errorf("decoding existing instance metadata: %w", err)
		}

		err = yaml.Unmarshal(data, &instanceData)
		if err != nil {
			return fmt.Errorf("unmarshalling exists instance metadata: %w", err)
		}
	}

	existingInstanceID := instanceData[instance.InstanceIDKey]
	if existingInstanceID != "" {
		logger.Infof("Instance id already set in meta-data: %s", existingInstanceID)

		return nil
	}

	logger.Infof("Setting instance_id in meta-data: %s", vm.ID.UID())
	instanceData[instance.InstanceIDKey] = vm.ID.UID()

	updatedData, err := yaml.Marshal(&instanceData)
	if err != nil {
		return fmt.Errorf("marshalling updated instance data: %w", err)
	}

	vm.Spec.Metadata[cloudinit.InstanceDataKey] = base64.StdEncoding.EncodeToString(updatedData)

	return nil
}

func (a *app) addMetadataInterface(mvm *models.MicroVM) {
	for i := range mvm.Spec.NetworkInterfaces {
		netInt := mvm.Spec.NetworkInterfaces[i]
		if netInt.GuestDeviceName == MetadataInterfaceName {
			return
		}
	}

	interfaces := []models.NetworkInterface{
		{
			GuestDeviceName:       MetadataInterfaceName,
			Type:                  models.IfaceTypeTap,
			AllowMetadataRequests: true,
			GuestMAC:              models.MetadataInterfaceMAC,
			StaticAddress: &models.StaticAddress{
				Address: "169.254.0.1/16",
			},
		},
	}
	interfaces = append(interfaces, mvm.Spec.NetworkInterfaces...)
	mvm.Spec.NetworkInterfaces = interfaces
}
