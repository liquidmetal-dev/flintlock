package run_test

import (
	"context"
	"net"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"

	"github.com/liquidmetal-dev/flintlock/internal/command/run"
	"github.com/liquidmetal-dev/flintlock/internal/config"
)

// serveAPI registers /metrics on the default HTTP mux, so it can run only once per test binary.
func TestServeAPI_ReflectionDisabled(t *testing.T) {
	g := NewWithT(t)

	cfg := &config.Config{
		GRPCAPIEndpoint:      freeLocalAddr(t),
		TLS:                  config.TLSConfig{Insecure: true},
		EnableGRPCReflection: false,
	}

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)

	go func() {
		served <- run.DefaultServices().ServeAPI(ctx, cfg, &run.SharedApp{App: &fakeApp{}}, time.Now())
	}()

	t.Cleanup(func() {
		cancel()
		<-served
	})

	conn, err := grpc.NewClient(cfg.GRPCAPIEndpoint, grpc.WithTransportCredentials(insecure.NewCredentials()))
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { _ = conn.Close() })

	client := reflectionpb.NewServerReflectionClient(conn)

	g.Eventually(func() codes.Code {
		return listServicesCode(ctx, client)
	}, 5*time.Second, 50*time.Millisecond).Should(Equal(codes.Unimplemented))
}

func listServicesCode(ctx context.Context, client reflectionpb.ServerReflectionClient) codes.Code {
	stream, err := client.ServerReflectionInfo(ctx)
	if err != nil {
		return status.Code(err)
	}

	err = stream.Send(&reflectionpb.ServerReflectionRequest{
		MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{},
	})
	if err != nil {
		return status.Code(err)
	}

	_, err = stream.Recv()

	return status.Code(err)
}

func freeLocalAddr(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("finding a free port: %v", err)
	}

	addr := l.Addr().String()
	_ = l.Close()

	return addr
}
