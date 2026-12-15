package v1

import (
	"context"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	grpccommon "github.com/liquidmetal-dev/flintlock/infrastructure/grpc"
	"github.com/liquidmetal-dev/flintlock/internal/version"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
	"github.com/liquidmetal-dev/flintlock/pkg/validation"
)

// NewServer creates a new flintlock.v1 MicroVMService gRPC server instance.
func NewServer(
	commandUC ports.MicroVMCommandUseCases,
	queryUC ports.MicroVMQueryUseCases,
	info grpccommon.InfoConfig,
) ports.MicroVMV1GRPCService {
	return &server{
		commandUC: commandUC,
		queryUC:   queryUC,
		info:      info,
	}
}

type server struct {
	commandUC ports.MicroVMCommandUseCases
	queryUC   ports.MicroVMQueryUseCases
	info      grpccommon.InfoConfig
}

func (s *server) CreateMicroVM(
	ctx context.Context,
	req *flintlockv1.CreateMicroVMRequest,
) (*flintlockv1.CreateMicroVMResponse, error) {
	logger := log.GetLogger(ctx)
	logger.Trace("converting request to model")

	if err := validation.ValidateCreateMicroVMRequestV1(req); err != nil {
		logger.Errorf("invalid create microvm request: %s", err)

		return nil, status.Errorf(codes.InvalidArgument, "invalid create microvm request: %s", err)
	}

	if source := req.GetSnapshotSource(); source != nil {
		return s.restoreMicroVM(ctx, source)
	}

	spec := req.GetMicrovm()
	sanitizeMicroVMImageReferences(logger, spec)

	modelSpec, err := convertMicroVMToModel(spec)
	if err != nil {
		return nil, fmt.Errorf("converting request: %w", err)
	}

	logger.Infof("creating microvm %s", modelSpec.ID)

	createdModel, err := s.commandUC.CreateMicroVM(ctx, modelSpec)
	if err != nil {
		logger.Errorf("failed to create microvm: %s", err)

		return nil, fmt.Errorf("creating microvm: %w", err)
	}

	return createMicroVMResponse(createdModel), nil
}

func (s *server) restoreMicroVM(
	ctx context.Context,
	source *flintlockv1.SnapshotSource,
) (*flintlockv1.CreateMicroVMResponse, error) {
	logger := log.GetLogger(ctx)

	modelSource := convertSnapshotSourceToModel(source)

	logger.Infof("restoring microvm %s from a snapshot", modelSource.Name)

	createdModel, err := s.commandUC.CreateMicroVM(ctx, &models.MicroVM{
		Spec: models.MicroVMSpec{SnapshotSource: modelSource},
	})
	if err != nil {
		logger.Errorf("failed to restore microvm: %s", err)

		return nil, grpccommon.UseCaseError("restoring microvm", err)
	}

	return createMicroVMResponse(createdModel), nil
}

func createMicroVMResponse(createdModel *models.MicroVM) *flintlockv1.CreateMicroVMResponse {
	return &flintlockv1.CreateMicroVMResponse{
		Microvm: convertModelToMicroVM(createdModel),
	}
}

func (s *server) DeleteMicroVM(
	ctx context.Context,
	req *flintlockv1.DeleteMicroVMRequest,
) (*flintlockv1.DeleteMicroVMResponse, error) {
	logger := log.GetLogger(ctx)

	if req.GetUid() == "" {
		logger.Error("invalid delete microvm request")

		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	logger.Infof("deleting microvm %s", req.GetUid())

	if err := s.commandUC.DeleteMicroVM(ctx, req.GetUid()); err != nil {
		logger.Errorf("failed to delete microvm: %s", err)

		return nil, fmt.Errorf("deleting microvm: %w", err)
	}

	return &flintlockv1.DeleteMicroVMResponse{}, nil
}

func (s *server) PauseMicroVM(
	ctx context.Context,
	req *flintlockv1.PauseMicroVMRequest,
) (*flintlockv1.PauseMicroVMResponse, error) {
	logger := log.GetLogger(ctx)

	if req.GetUid() == "" {
		logger.Error("invalid pause microvm request")

		return nil, status.Error(codes.InvalidArgument, "invalid request: uid required")
	}

	logger.Infof("pausing microvm %s", req.GetUid())

	if err := s.commandUC.PauseMicroVM(ctx, req.GetUid()); err != nil {
		logger.Errorf("failed to pause microvm: %s", err)

		return nil, grpccommon.UseCaseError("pausing microvm", err)
	}

	return &flintlockv1.PauseMicroVMResponse{}, nil
}

func (s *server) ResumeMicroVM(
	ctx context.Context,
	req *flintlockv1.ResumeMicroVMRequest,
) (*flintlockv1.ResumeMicroVMResponse, error) {
	logger := log.GetLogger(ctx)

	if req.GetUid() == "" {
		logger.Error("invalid resume microvm request")

		return nil, status.Error(codes.InvalidArgument, "invalid request: uid required")
	}

	logger.Infof("resuming microvm %s", req.GetUid())

	if err := s.commandUC.ResumeMicroVM(ctx, req.GetUid()); err != nil {
		logger.Errorf("failed to resume microvm: %s", err)

		return nil, grpccommon.UseCaseError("resuming microvm", err)
	}

	return &flintlockv1.ResumeMicroVMResponse{}, nil
}

func (s *server) GetMicroVM(
	ctx context.Context,
	req *flintlockv1.GetMicroVMRequest,
) (*flintlockv1.GetMicroVMResponse, error) {
	logger := log.GetLogger(ctx)

	if req.GetUid() == "" {
		logger.Error("invalid get microvm request")

		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	logger.Infof("getting microvm %s", req.GetUid())

	foundMicrovm, err := s.queryUC.GetMicroVM(ctx, req.GetUid())
	if err != nil {
		logger.Errorf("failed to get microvm: %s", err)

		return nil, fmt.Errorf("getting microvm: %w", err)
	}

	logger.Trace("converting model to response")

	return &flintlockv1.GetMicroVMResponse{
		Microvm: convertModelToMicroVM(foundMicrovm),
	}, nil
}

func (s *server) ListMicroVMs(
	ctx context.Context,
	req *flintlockv1.ListMicroVMsRequest,
) (*flintlockv1.ListMicroVMsResponse, error) {
	logger := log.GetLogger(ctx)

	if req == nil {
		logger.Error("invalid list microvms request")

		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	logger.Infof("getting all microvms in %s", req.Namespace)

	query := models.ListMicroVMQuery{"namespace": req.Namespace}
	if req.Name != nil {
		query["name"] = *req.Name
	}

	foundMicrovms, err := s.queryUC.GetAllMicroVM(ctx, query)
	if err != nil {
		logger.Errorf("failed to get all microvms: %s", err)

		return nil, fmt.Errorf("getting all microvms: %w", err)
	}

	logger.Trace("converting model to response")

	resp := &flintlockv1.ListMicroVMsResponse{
		Microvms: make([]*flintlockv1.MicroVM, 0, len(foundMicrovms)),
	}

	for _, mvm := range foundMicrovms {
		resp.Microvms = append(resp.Microvms, convertModelToMicroVM(mvm))
	}

	return resp, nil
}

func (s *server) ListMicroVMsStream(
	req *flintlockv1.ListMicroVMsStreamRequest,
	streamServer flintlockv1.MicroVMService_ListMicroVMsStreamServer,
) error {
	ctx := streamServer.Context()
	logger := log.GetLogger(ctx)

	if req == nil || req.Namespace == "" {
		logger.Error("invalid list microvms stream request")

		return status.Error(codes.InvalidArgument, "invalid request")
	}

	logger.Infof("getting all microvms in %s", req.Namespace)

	query := models.ListMicroVMQuery{"namespace": req.Namespace}
	if req.Name != nil {
		query["name"] = *req.Name
	}

	foundMicrovms, err := s.queryUC.GetAllMicroVM(ctx, query)
	if err != nil {
		logger.Errorf("failed to get all microvms: %s", err)

		return fmt.Errorf("getting all microvms: %w", err)
	}

	logger.Info("streaming found microvm results")

	for _, mvm := range foundMicrovms {
		resp := &flintlockv1.ListMicroVMsStreamResponse{
			Microvm: convertModelToMicroVM(mvm),
		}

		if err := streamServer.Send(resp); err != nil {
			logger.Errorf("failed to stream response to client: %s", err)

			return fmt.Errorf("streaming response to client: %w", err)
		}
	}

	return nil
}

func (s *server) ServerInfo(
	_ context.Context,
	_ *flintlockv1.ServerInfoRequest,
) (*flintlockv1.ServerInfoResponse, error) {
	uptime := grpccommon.ServerUptime(s.info.StartTime)

	resp := &flintlockv1.ServerInfoResponse{
		Version: &flintlockv1.VersionInfo{
			Version:    version.Version,
			BuildDate:  version.BuildDate,
			CommitHash: version.CommitHash,
		},
		Uptime:   durationpb.New(uptime),
		Exec:     &flintlockv1.GuestAgentServiceInfo{Enabled: s.info.ExecEnabled},
		SshProxy: &flintlockv1.GuestAgentServiceInfo{Enabled: s.info.SSHProxyEnabled},
	}

	if s.info.ExecEnabled {
		resp.Exec.Address = s.info.GRPCAPIEndpoint
	}

	if s.info.SSHProxyEnabled {
		resp.SshProxy.Address = s.info.GRPCAPIEndpoint
	}

	return resp, nil
}
