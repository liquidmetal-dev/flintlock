package run_test

import (
	"testing"

	. "github.com/onsi/gomega"
	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/liquidmetal-dev/flintlock/internal/command/flags"
	"github.com/liquidmetal-dev/flintlock/internal/command/run"
	"github.com/liquidmetal-dev/flintlock/internal/config"
)

const reflectionService = "grpc.reflection.v1.ServerReflection"

func TestRegisterReflection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
	}{
		{name: "enabled registers the service", enabled: true},
		{name: "disabled does not register the service", enabled: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			server := grpc.NewServer()
			run.RegisterReflection(server, &config.Config{EnableGRPCReflection: tc.enabled})

			_, registered := server.GetServiceInfo()[reflectionService]
			g.Expect(registered).To(Equal(tc.enabled))
		})
	}
}

func TestReflectionOnByDefault(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		set        string
		disableAPI bool
		want       bool
	}{
		{name: "flag not set", want: true},
		{name: "flag set to true on the command line", args: []string{"--enable-grpc-reflection=true"}, want: false},
		{name: "flag set to true from config or env", set: "true", want: false},
		{name: "flag set to false from config or env", set: "false", want: false},
		{name: "api disabled", disableAPI: true, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			cfg := &config.Config{}
			cmd := &cobra.Command{}
			flags.AddGRPCServerFlagsToCommand(cmd, cfg)

			g.Expect(cmd.ParseFlags(tc.args)).To(Succeed())

			if tc.set != "" {
				g.Expect(cmd.Flags().Set(flags.EnableGRPCReflectionFlag, tc.set)).To(Succeed())
			}

			cfg.DisableAPI = tc.disableAPI

			g.Expect(run.ReflectionOnByDefault(cmd.Flags(), cfg)).To(Equal(tc.want))
		})
	}
}
