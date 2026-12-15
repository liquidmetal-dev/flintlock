package v1

import (
	"errors"
	"fmt"
	"io"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	grpccommon "github.com/liquidmetal-dev/flintlock/infrastructure/grpc"
	"github.com/liquidmetal-dev/flintlock/infrastructure/vsocksshproxy"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
)

// NewSSHProxyServer creates a new gRPC server for the flintlock.v1 MicroVMSSHProxyService.
func NewSSHProxyServer(queryUC ports.MicroVMQueryUseCases) ports.MicroVMSSHProxyV1GRPCService {
	return &sshProxyServer{queryUC: queryUC}
}

type sshProxyServer struct {
	queryUC ports.MicroVMQueryUseCases
}

func (s *sshProxyServer) SSHProxy(stream flintlockv1.MicroVMSSHProxyService_SSHProxyServer) error {
	ctx := stream.Context()
	logger := log.GetLogger(ctx)

	first, err := stream.Recv()
	if err != nil {
		return fmt.Errorf("receiving ssh proxy start message: %w", err)
	}

	uid, ok := first.GetPayload().(*flintlockv1.SSHProxyRequest_Uid)
	if !ok || uid.Uid == "" {
		return status.Error(codes.InvalidArgument, "first message must set uid")
	}

	vm, err := s.queryUC.GetMicroVM(ctx, uid.Uid)
	if err != nil {
		return fmt.Errorf("getting microvm: %w", err)
	}

	if err := grpccommon.ValidateGuestAgentAccess(vm); err != nil {
		return err
	}

	logger.Infof("proxying ssh to microvm %s", uid.Uid)

	session, err := vsocksshproxy.Start(ctx, vm.Status.VSockPath, defaults.GuestAgentSSHPort)
	if err != nil {
		return fmt.Errorf("starting guest-agent ssh proxy session: %w", err)
	}
	defer session.Close()

	toGuestErr := make(chan error, 1)
	toClientErr := make(chan error, 1)

	go func() {
		toGuestErr <- pumpSSHProxyToGuest(stream, session)
	}()
	go func() {
		toClientErr <- pumpSSHProxyToClient(stream, session)
	}()

	select {
	case err := <-toGuestErr:
		if err == nil {
			return nil
		}
		if !errors.Is(err, io.EOF) {
			return fmt.Errorf("proxying ssh traffic: %w", err)
		}

		if cwErr := session.CloseWrite(); cwErr != nil {
			logger.Debugf("half-closing ssh proxy session: %s", cwErr)

			return nil
		}

		if err := <-toClientErr; err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("proxying ssh traffic: %w", err)
		}

		return nil
	case err := <-toClientErr:
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("proxying ssh traffic: %w", err)
		}

		return nil
	}
}

func pumpSSHProxyToGuest(
	stream flintlockv1.MicroVMSSHProxyService_SSHProxyServer,
	session *vsocksshproxy.Session,
) error {
	for {
		msg, err := stream.Recv()
		if err != nil {
			return fmt.Errorf("receiving ssh proxy message: %w", err)
		}

		data, ok := msg.GetPayload().(*flintlockv1.SSHProxyRequest_Data)
		if !ok {
			continue
		}

		if _, err := session.Write(data.Data); err != nil {
			return err
		}
	}
}

func pumpSSHProxyToClient(
	stream flintlockv1.MicroVMSSHProxyService_SSHProxyServer,
	session *vsocksshproxy.Session,
) error {
	buf := make([]byte, 32*1024)

	for {
		n, err := session.Read(buf)
		if n > 0 {
			msg := &flintlockv1.SSHProxyResponse{Data: append([]byte(nil), buf[:n]...)}
			if sendErr := stream.Send(msg); sendErr != nil {
				return fmt.Errorf("sending ssh proxy response: %w", sendErr)
			}
		}

		if err != nil {
			return err
		}
	}
}
