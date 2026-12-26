package plans_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/golang/mock/gomock"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"

	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/plans"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	portsctx "github.com/liquidmetal-dev/flintlock/core/ports/context"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
)

func TestMicroVMDeletePlan(t *testing.T) {
	RegisterTestingT(t)
	mockCtrl := gomock.NewController(t)
	defer mockCtrl.Finish()

	mList, mockedPorts := fakePorts(mockCtrl)
	ctx := portsctx.WithPorts(
		context.Background(),
		mockedPorts,
	)
	spec := createTestSpec("vmid", "namespace")
	spec.Spec.DeletedAt = 1
	plan := plans.MicroVMDeletePlan(&plans.DeletePlanInput{
		VM:              spec,
		StateDirectory:  "/tmp/path/to/vm",
		SocketDirectory: "/tmp/run",
	})

	mockedPorts.FileSystem.MkdirAll("/tmp/path/to/vm/asd", os.ModeDir)
	mockedPorts.FileSystem.MkdirAll("/tmp/run/"+testUID, os.ModeDir)

	mList.MicroVMService.
		EXPECT().
		State(gomock.Any(), gomock.Eq("namespace/vmid/ae1ce196-6249-11ec-90d6-0242ac120003")).
		DoAndReturn(func(_ context.Context, _ string) (ports.MicroVMState, error) {
			return ports.MicroVMStateRunning, nil
		}).AnyTimes()

	vmid := models.NewVMIDForce("vmid", "namespace", testUID)

	mList.MicroVMRepository.
		EXPECT().
		Exists(gomock.Any(), gomock.Eq(*vmid)).
		Return(true, nil).
		AnyTimes()

	mList.MicroVMService.
		EXPECT().
		Delete(gomock.Any(), gomock.Eq("namespace/vmid/ae1ce196-6249-11ec-90d6-0242ac120003")).
		Return(nil).
		Times(1)

	mList.MicroVMService.EXPECT().Capabilities().Return(models.Capabilities{}).Times(1)

	mList.NetworkService.
		EXPECT().
		IfaceExists(gomock.Any(), &hostDeviceNameMatcher{}).
		Return(true, nil).
		AnyTimes()

	mList.NetworkService.
		EXPECT().
		IfaceDelete(gomock.Any(), &deleteInterfaceMatcher{}).
		Times(1)

	mList.MicroVMRepository.
		EXPECT().
		ReleaseLease(gomock.Any(), gomock.Any()).
		Return(nil).
		AnyTimes()

	mList.EventService.
		EXPECT().
		Publish(gomock.Any(), gomock.Eq(defaults.TopicMicroVMEvents), gomock.Any()).
		Return(nil).
		AnyTimes()

	steps, createErr := plan.Create(ctx)

	Expect(createErr).NotTo(HaveOccurred())
	Expect(steps).To(HaveLen(5))

	for _, step := range steps {
		should, err := step.ShouldDo(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(should).To(BeTrue())

		if should {
			extraSteps, err := step.Do(ctx)

			Expect(err).NotTo(HaveOccurred())
			Expect(extraSteps).To(BeNil())
		}
	}
}

// The vm root boundary is passed from the plan into the delete step.
// Pruning must stop at <state>/vm: empty namespace and name dirs go, but vm/
// itself and the state root are kept. A real filesystem is used because
// the in-memory fs does not check for children on Remove.
func TestMicroVMDeletePlan_PrunesEmptyParentsBelowVMRoot(t *testing.T) {
	RegisterTestingT(t)
	mockCtrl := gomock.NewController(t)
	defer mockCtrl.Finish()

	mList, mockedPorts := fakePorts(mockCtrl)
	mockedPorts.FileSystem = afero.NewOsFs()
	ctx := portsctx.WithPorts(
		context.Background(),
		mockedPorts,
	)

	stateRoot := t.TempDir()
	socketRoot := t.TempDir()

	spec := createTestSpec("vmid", "namespace")
	spec.Spec.DeletedAt = 1
	plan := plans.MicroVMDeletePlan(&plans.DeletePlanInput{
		VM:              spec,
		StateDirectory:  stateRoot,
		SocketDirectory: socketRoot,
	})

	stateDir := filepath.Join(stateRoot, "vm", "namespace", "vmid", testUID)
	Expect(os.MkdirAll(stateDir, 0o755)).To(Succeed())

	mList.MicroVMService.
		EXPECT().
		State(gomock.Any(), gomock.Any()).
		Return(ports.MicroVMStateRunning, nil).
		AnyTimes()

	mList.MicroVMRepository.
		EXPECT().
		Exists(gomock.Any(), gomock.Any()).
		Return(true, nil).
		AnyTimes()

	mList.MicroVMService.
		EXPECT().
		Delete(gomock.Any(), gomock.Any()).
		Return(nil).
		AnyTimes()

	mList.MicroVMService.EXPECT().Capabilities().Return(models.Capabilities{}).AnyTimes()

	mList.NetworkService.
		EXPECT().
		IfaceExists(gomock.Any(), gomock.Any()).
		Return(false, nil).
		AnyTimes()

	mList.MicroVMRepository.
		EXPECT().
		ReleaseLease(gomock.Any(), gomock.Any()).
		Return(nil).
		AnyTimes()

	mList.EventService.
		EXPECT().
		Publish(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil).
		AnyTimes()

	steps, createErr := plan.Create(ctx)
	Expect(createErr).NotTo(HaveOccurred())

	for _, step := range steps {
		should, err := step.ShouldDo(ctx)
		Expect(err).NotTo(HaveOccurred())

		if should {
			_, err := step.Do(ctx)
			Expect(err).NotTo(HaveOccurred())
		}
	}

	_, statErr := os.Stat(filepath.Join(stateRoot, "vm"))
	Expect(statErr).NotTo(HaveOccurred(), "vm/ must be kept alongside bases/, snapshots/ and scratch/")

	_, statErr = os.Stat(filepath.Join(stateRoot, "vm", "namespace"))
	Expect(os.IsNotExist(statErr)).To(BeTrue(), "empty namespace dir should be pruned")

	_, statErr = os.Stat(stateRoot)
	Expect(statErr).NotTo(HaveOccurred(), "state root must be kept")
}
