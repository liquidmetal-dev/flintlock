package v1

import (
	"errors"
	"fmt"
	"io"

	"github.com/liquidmetal-dev/guest-agent/pkg/vsockclient"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	grpccommon "github.com/liquidmetal-dev/flintlock/infrastructure/grpc"
	"github.com/liquidmetal-dev/flintlock/infrastructure/vsockexec"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
)

// NewExecServer creates a new gRPC server for the flintlock.v1 MicroVMExecService.
func NewExecServer(queryUC ports.MicroVMQueryUseCases) ports.MicroVMExecV1GRPCService {
	return &execServer{queryUC: queryUC}
}

type execServer struct {
	queryUC ports.MicroVMQueryUseCases
}

func (s *execServer) ExecCommand(stream flintlockv1.MicroVMExecService_ExecCommandServer) error {
	ctx := stream.Context()
	logger := log.GetLogger(ctx)

	first, err := stream.Recv()
	if err != nil {
		return fmt.Errorf("receiving exec start message: %w", err)
	}

	start := first.GetStart()
	if start == nil || start.GetUid() == "" || (start.GetCmd() == "" && !start.GetShell()) {
		return status.Error(codes.InvalidArgument, "first message must be a start message with uid and cmd set")
	}

	vm, err := s.queryUC.GetMicroVM(ctx, start.GetUid())
	if err != nil {
		return fmt.Errorf("getting microvm: %w", err)
	}

	if err := grpccommon.ValidateGuestAgentAccess(vm); err != nil {
		return err
	}

	logger.Infof("executing command on microvm %s", start.GetUid())

	execReq := &vsockclient.Exec{
		Cmd:        start.GetCmd(),
		Args:       start.GetArgs(),
		Cwd:        start.GetCwd(),
		Env:        start.GetEnv(),
		Shell:      start.GetShell(),
		User:       start.GetUser(),
		TimeoutSec: int(start.GetTimeoutSeconds()),
		HasStdin:   start.GetHasStdin(),
	}

	session, err := vsockexec.Start(ctx, vm.Status.VSockPath, defaults.GuestAgentControlPort, execReq)
	if err != nil {
		return fmt.Errorf("starting guest-agent exec session: %w", err)
	}
	defer session.Close()

	// session.Next() below blocks on a socket read with no deadline; if the
	// RPC context ends (client disconnect, deadline, server shutdown) close
	// the session to unblock it instead of leaving the handler stuck until
	// the guest happens to send something.
	go func() {
		<-ctx.Done()
		session.Close()
	}()

	if start.GetHasStdin() {
		go pumpExecStdin(stream, session, logger)
	}

	for {
		event, err := session.Next()
		if err != nil {
			return fmt.Errorf("reading guest-agent exec session: %w", err)
		}

		resp, done := convertExecEvent(event)
		if err := stream.Send(resp); err != nil {
			return fmt.Errorf("sending exec response: %w", err)
		}

		if done {
			return nil
		}
	}
}

func pumpExecStdin(
	stream flintlockv1.MicroVMExecService_ExecCommandServer,
	session *vsockexec.Session,
	logger *logrus.Entry,
) {
	for {
		msg, err := stream.Recv()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				logger.Debugf("exec stdin stream ended: %s", err)
			}

			_ = session.CloseStdin()

			return
		}

		switch p := msg.GetPayload().(type) {
		case *flintlockv1.ExecCommandRequest_Stdin:
			if err := session.SendStdin(p.Stdin); err != nil {
				logger.Debugf("forwarding stdin: %s", err)

				return
			}
		case *flintlockv1.ExecCommandRequest_StdinEof:
			if p.StdinEof {
				_ = session.CloseStdin()

				return
			}
		}
	}
}

func convertExecEvent(event vsockexec.Event) (*flintlockv1.ExecCommandResponse, bool) {
	switch event.Type {
	case vsockexec.EventStdout:
		return &flintlockv1.ExecCommandResponse{
			Payload: &flintlockv1.ExecCommandResponse_Stdout{Stdout: event.Data},
		}, false
	case vsockexec.EventStderr:
		return &flintlockv1.ExecCommandResponse{
			Payload: &flintlockv1.ExecCommandResponse_Stderr{Stderr: event.Data},
		}, false
	case vsockexec.EventError:
		return &flintlockv1.ExecCommandResponse{
			Payload: &flintlockv1.ExecCommandResponse_Error{Error: event.Message},
		}, false
	case vsockexec.EventExit:
		return &flintlockv1.ExecCommandResponse{
			Payload: &flintlockv1.ExecCommandResponse_ExitCode{ExitCode: int32(event.ExitCode)},
		}, true
	default:
		return &flintlockv1.ExecCommandResponse{
			Payload: &flintlockv1.ExecCommandResponse_Error{Error: "unknown guest-agent event"},
		}, true
	}
}
