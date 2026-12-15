package v1_test

import (
	"context"
	"testing"

	"github.com/golang/mock/gomock"
	. "github.com/onsi/gomega"
	grpcPkg "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	coreerrs "github.com/liquidmetal-dev/flintlock/core/errors"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	grpcv1 "github.com/liquidmetal-dev/flintlock/infrastructure/grpc/v1"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
	"github.com/liquidmetal-dev/flintlock/pkg/ptr"
)

type fakeListSnapshotsStream struct {
	grpcPkg.ServerStream
	ctx  context.Context
	sent []*flintlockv1.ListSnapshotsStreamResponse
}

func (f *fakeListSnapshotsStream) Context() context.Context { return f.ctx }

func (f *fakeListSnapshotsStream) Send(resp *flintlockv1.ListSnapshotsStreamResponse) error {
	f.sent = append(f.sent, resp)

	return nil
}

func TestSnapshotServer_CRUDAndStream(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	cm := mock.NewMockSnapshotCommandUseCases(mockCtrl)
	qm := mock.NewMockSnapshotQueryUseCases(mockCtrl)

	snap := &models.Snapshot{
		UID:       "snap-uid",
		Name:      "nightly",
		Namespace: "ns1",
		Source:    *models.NewVMIDForce("vm1", "ns1", "vm-uid"),
		Labels:    map[string]string{"k": "v"},
		Status:    models.SnapshotStatus{Phase: models.SnapshotPhaseReady},
	}

	cm.EXPECT().CreateSnapshot(gomock.Any(), models.CreateSnapshotRequest{
		SourceUID: "vm-uid",
		Name:      "nightly",
		Labels:    map[string]string{"k": "v"},
		After:     models.SnapshotAfterResume,
	}).Return(snap, nil)
	qm.EXPECT().GetSnapshot(gomock.Any(), models.SnapshotRef{UID: "snap-uid"}).Return(snap, nil)
	qm.EXPECT().GetSnapshot(gomock.Any(), models.SnapshotRef{UID: "missing"}).Return(nil, coreerrs.NewSnapshotNotFound("missing"))
	qm.EXPECT().GetAllSnapshots(gomock.Any(), ports.SnapshotListOptions{
		Namespace: "ns1",
		SourceUID: "vm-uid",
	}).Return([]*models.Snapshot{snap}, nil).Times(2)
	cm.EXPECT().DeleteSnapshot(gomock.Any(), models.SnapshotRef{Name: "nightly", Namespace: "ns1"}).Return(nil)

	svr := grpcv1.NewSnapshotServer(cm, qm)
	ctx := context.Background()

	created, err := svr.CreateSnapshot(ctx, &flintlockv1.CreateSnapshotRequest{
		SourceUid: "vm-uid",
		Name:      ptr.String("nightly"),
		Labels:    map[string]string{"k": "v"},
		After:     flintlockv1.SnapshotAfter_SNAPSHOT_AFTER_UNSPECIFIED,
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(created.GetSnapshot().GetUid()).To(Equal("snap-uid"))
	Expect(created.GetSnapshot().GetStatus().GetPhase()).To(Equal(flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_READY))

	got, err := svr.GetSnapshot(ctx, &flintlockv1.GetSnapshotRequest{
		Ref: &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{Uid: "snap-uid"}},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(got.GetSnapshot().GetName()).To(Equal("nightly"))

	_, err = svr.GetSnapshot(ctx, &flintlockv1.GetSnapshotRequest{
		Ref: &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{Uid: "missing"}},
	})
	Expect(status.Code(err)).To(Equal(codes.NotFound))

	list, err := svr.ListSnapshots(ctx, &flintlockv1.ListSnapshotsRequest{
		Namespace: "ns1",
		SourceUid: ptr.String("vm-uid"),
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(list.GetSnapshots()).To(HaveLen(1))

	stream := &fakeListSnapshotsStream{ctx: ctx}
	err = svr.ListSnapshotsStream(&flintlockv1.ListSnapshotsStreamRequest{
		Namespace: "ns1",
		SourceUid: ptr.String("vm-uid"),
	}, stream)
	Expect(err).NotTo(HaveOccurred())
	Expect(stream.sent).To(HaveLen(1))
	Expect(stream.sent[0].GetSnapshot().GetUid()).To(Equal("snap-uid"))

	_, err = svr.DeleteSnapshot(ctx, &flintlockv1.DeleteSnapshotRequest{
		Ref: &flintlockv1.SnapshotRef{
			Ref: &flintlockv1.SnapshotRef_Named{Named: &flintlockv1.NamedRef{Name: "nightly", Namespace: "ns1"}},
		},
	})
	Expect(err).NotTo(HaveOccurred())

	_, err = svr.DeleteSnapshot(ctx, &flintlockv1.DeleteSnapshotRequest{})
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))
}
