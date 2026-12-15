package v1

import (
	"context"
	"fmt"
	"maps"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	grpccommon "github.com/liquidmetal-dev/flintlock/infrastructure/grpc"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
	"github.com/liquidmetal-dev/flintlock/pkg/validation"
)

// NewSnapshotServer creates a new gRPC server for the flintlock.v1 SnapshotService.
func NewSnapshotServer(
	commandUC ports.SnapshotCommandUseCases,
	queryUC ports.SnapshotQueryUseCases,
) ports.SnapshotV1GRPCService {
	return &snapshotServer{
		commandUC: commandUC,
		queryUC:   queryUC,
	}
}

type snapshotServer struct {
	commandUC ports.SnapshotCommandUseCases
	queryUC   ports.SnapshotQueryUseCases
}

func (s *snapshotServer) CreateSnapshot(
	ctx context.Context,
	req *flintlockv1.CreateSnapshotRequest,
) (*flintlockv1.CreateSnapshotResponse, error) {
	logger := log.GetLogger(ctx)

	if err := validation.ValidateCreateSnapshotRequestV1(req); err != nil {
		logger.Errorf("invalid create snapshot request: %s", err)

		return nil, status.Errorf(codes.InvalidArgument, "invalid create snapshot request: %s", err)
	}

	logger.Infof("creating snapshot of microvm %s", req.GetSourceUid())

	snapshot, err := s.commandUC.CreateSnapshot(ctx, models.CreateSnapshotRequest{
		SourceUID: req.GetSourceUid(),
		Name:      req.GetName(),
		Labels:    maps.Clone(req.GetLabels()),
		After:     convertAfterToModel(req.GetAfter()),
	})
	if err != nil {
		logger.Errorf("failed to create snapshot: %s", err)

		return nil, grpccommon.UseCaseError("creating snapshot", err)
	}

	return &flintlockv1.CreateSnapshotResponse{Snapshot: convertModelToSnapshot(snapshot)}, nil
}

func (s *snapshotServer) GetSnapshot(
	ctx context.Context,
	req *flintlockv1.GetSnapshotRequest,
) (*flintlockv1.GetSnapshotResponse, error) {
	logger := log.GetLogger(ctx)

	if err := validation.ValidateSnapshotRefV1(req.GetRef()); err != nil {
		logger.Errorf("invalid get snapshot request: %s", err)

		return nil, status.Errorf(codes.InvalidArgument, "invalid get snapshot request: %s", err)
	}

	snapshot, err := s.queryUC.GetSnapshot(ctx, convertSnapshotRefToModel(req.GetRef()))
	if err != nil {
		logger.Errorf("failed to get snapshot: %s", err)

		return nil, grpccommon.UseCaseError("getting snapshot", err)
	}

	return &flintlockv1.GetSnapshotResponse{Snapshot: convertModelToSnapshot(snapshot)}, nil
}

func (s *snapshotServer) ListSnapshots(
	ctx context.Context,
	req *flintlockv1.ListSnapshotsRequest,
) (*flintlockv1.ListSnapshotsResponse, error) {
	logger := log.GetLogger(ctx)

	if req == nil {
		logger.Error("invalid list snapshots request")

		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	opts := ports.SnapshotListOptions{
		Namespace: req.GetNamespace(),
		SourceUID: req.GetSourceUid(),
		Labels:    maps.Clone(req.GetLabels()),
	}

	snapshots, err := s.queryUC.GetAllSnapshots(ctx, opts)
	if err != nil {
		logger.Errorf("failed to list snapshots: %s", err)

		return nil, grpccommon.UseCaseError("listing snapshots", err)
	}

	resp := &flintlockv1.ListSnapshotsResponse{
		Snapshots: make([]*flintlockv1.Snapshot, 0, len(snapshots)),
	}

	for _, snapshot := range snapshots {
		resp.Snapshots = append(resp.Snapshots, convertModelToSnapshot(snapshot))
	}

	return resp, nil
}

func (s *snapshotServer) ListSnapshotsStream(
	req *flintlockv1.ListSnapshotsStreamRequest,
	streamServer flintlockv1.SnapshotService_ListSnapshotsStreamServer,
) error {
	ctx := streamServer.Context()
	logger := log.GetLogger(ctx)

	if req == nil {
		logger.Error("invalid list snapshots stream request")

		return status.Error(codes.InvalidArgument, "invalid request")
	}

	opts := ports.SnapshotListOptions{
		Namespace: req.GetNamespace(),
		SourceUID: req.GetSourceUid(),
		Labels:    maps.Clone(req.GetLabels()),
	}

	snapshots, err := s.queryUC.GetAllSnapshots(ctx, opts)
	if err != nil {
		logger.Errorf("failed to list snapshots: %s", err)

		return grpccommon.UseCaseError("listing snapshots", err)
	}

	for _, snapshot := range snapshots {
		msg := &flintlockv1.ListSnapshotsStreamResponse{Snapshot: convertModelToSnapshot(snapshot)}
		if err := streamServer.Send(msg); err != nil {
			logger.Errorf("failed to stream response to client: %s", err)

			return fmt.Errorf("streaming response to client: %w", err)
		}
	}

	return nil
}

func (s *snapshotServer) DeleteSnapshot(
	ctx context.Context,
	req *flintlockv1.DeleteSnapshotRequest,
) (*flintlockv1.DeleteSnapshotResponse, error) {
	logger := log.GetLogger(ctx)

	if err := validation.ValidateSnapshotRefV1(req.GetRef()); err != nil {
		logger.Errorf("invalid delete snapshot request: %s", err)

		return nil, status.Errorf(codes.InvalidArgument, "invalid delete snapshot request: %s", err)
	}

	if err := s.commandUC.DeleteSnapshot(ctx, convertSnapshotRefToModel(req.GetRef())); err != nil {
		logger.Errorf("failed to delete snapshot: %s", err)

		return nil, grpccommon.UseCaseError("deleting snapshot", err)
	}

	return &flintlockv1.DeleteSnapshotResponse{}, nil
}

func convertAfterToModel(after flintlockv1.SnapshotAfter) models.SnapshotAfter {
	switch after {
	case flintlockv1.SnapshotAfter_SNAPSHOT_AFTER_STOP:
		return models.SnapshotAfterStop
	case flintlockv1.SnapshotAfter_SNAPSHOT_AFTER_RESUME, flintlockv1.SnapshotAfter_SNAPSHOT_AFTER_UNSPECIFIED:
	}

	return models.SnapshotAfterResume
}
