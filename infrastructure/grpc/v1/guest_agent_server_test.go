package v1_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/liquidmetal-dev/guest-agent/pkg/vsockclient"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	"github.com/liquidmetal-dev/flintlock/core/models"
	grpcv1 "github.com/liquidmetal-dev/flintlock/infrastructure/grpc/v1"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
)

func TestExecServer_ExecCommand(t *testing.T) {
	RegisterTestingT(t)

	sockPath := filepath.Join(t.TempDir(), "guest-agent.vsock")
	ln, err := net.Listen("unix", sockPath)
	Expect(err).NotTo(HaveOccurred())
	defer ln.Close()

	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()

		reader := bufio.NewReader(conn)
		_, _ = reader.ReadString('\n') // CONNECT <port>
		_, _ = fmt.Fprintln(conn, "OK 0")
		if _, frameErr := vsockclient.ReadFrame(conn); frameErr != nil {
			return
		}
		_ = vsockclient.WriteFrame(conn, vsockclient.FrameStdout, []byte("hello\n"))
		_ = vsockclient.WriteFrame(conn, vsockclient.FrameStderr, []byte("warn\n"))
		_ = vsockclient.WriteExit(conn, 0)
	}()

	mockCtrl := gomock.NewController(t)
	qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)
	qm.EXPECT().GetMicroVM(gomock.Any(), "vm-uid").Return(&models.MicroVM{
		Spec:   models.MicroVMSpec{AllowGuestAgent: true},
		Status: models.MicroVMStatus{State: models.CreatedState, VSockPath: sockPath},
	}, nil)

	stream := newFakeBidiStream[flintlockv1.ExecCommandRequest, flintlockv1.ExecCommandResponse]()
	stream.pushRecv(&flintlockv1.ExecCommandRequest{
		Payload: &flintlockv1.ExecCommandRequest_Start{
			Start: &flintlockv1.ExecStart{Uid: "vm-uid", Cmd: "echo", Args: []string{"hello"}},
		},
	})

	svr := grpcv1.NewExecServer(qm)
	Expect(svr.ExecCommand(stream)).To(Succeed())

	sent := stream.Sent()
	Expect(sent).To(HaveLen(3))
	Expect(string(sent[0].GetStdout())).To(Equal("hello\n"))
	Expect(string(sent[1].GetStderr())).To(Equal("warn\n"))
	Expect(sent[2].GetExitCode()).To(Equal(int32(0)))
}

func TestExecServer_ValidationErrors(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)
	svr := grpcv1.NewExecServer(qm)

	stream := newFakeBidiStream[flintlockv1.ExecCommandRequest, flintlockv1.ExecCommandResponse]()
	stream.pushRecv(&flintlockv1.ExecCommandRequest{})
	Expect(status.Code(svr.ExecCommand(stream))).To(Equal(codes.InvalidArgument))
}

func TestSSHProxyServer_SSHProxy(t *testing.T) {
	RegisterTestingT(t)

	sockPath := filepath.Join(t.TempDir(), "guest-agent.vsock")
	ln, err := net.Listen("unix", sockPath)
	Expect(err).NotTo(HaveOccurred())
	defer ln.Close()

	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()

		reader := bufio.NewReader(conn)
		line, _ := reader.ReadString('\n')
		if !strings.HasPrefix(line, "CONNECT ") {
			return
		}
		_, _ = fmt.Fprintln(conn, "OK 1024")
		_, _ = io.Copy(conn, reader)
	}()

	mockCtrl := gomock.NewController(t)
	qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)
	qm.EXPECT().GetMicroVM(gomock.Any(), "vm-uid").Return(&models.MicroVM{
		Spec:   models.MicroVMSpec{AllowGuestAgent: true},
		Status: models.MicroVMStatus{State: models.CreatedState, VSockPath: sockPath},
	}, nil)

	stream := newFakeBidiStream[flintlockv1.SSHProxyRequest, flintlockv1.SSHProxyResponse]()
	stream.pushRecv(&flintlockv1.SSHProxyRequest{Payload: &flintlockv1.SSHProxyRequest_Uid{Uid: "vm-uid"}})
	stream.pushRecv(&flintlockv1.SSHProxyRequest{Payload: &flintlockv1.SSHProxyRequest_Data{Data: []byte("SSH-2.0-test\n")}})
	stream.pushErr(io.EOF)

	svr := grpcv1.NewSSHProxyServer(qm)
	Expect(svr.SSHProxy(stream)).To(Succeed())

	var got strings.Builder
	for _, msg := range stream.Sent() {
		got.Write(msg.GetData())
	}
	Expect(got.String()).To(Equal("SSH-2.0-test\n"))
}

func TestSSHProxyServer_ValidationErrors(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	svr := grpcv1.NewSSHProxyServer(mock.NewMockMicroVMQueryUseCases(mockCtrl))

	stream := newFakeBidiStream[flintlockv1.SSHProxyRequest, flintlockv1.SSHProxyResponse]()
	stream.pushRecv(&flintlockv1.SSHProxyRequest{Payload: &flintlockv1.SSHProxyRequest_Data{Data: []byte("hi")}})
	Expect(status.Code(svr.SSHProxy(stream))).To(Equal(codes.InvalidArgument))
}
