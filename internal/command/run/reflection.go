package run

import (
	"github.com/spf13/pflag"
	"google.golang.org/grpc/reflection"

	"github.com/liquidmetal-dev/flintlock/internal/command/flags"
	"github.com/liquidmetal-dev/flintlock/internal/config"
)

// RegisterReflection registers the gRPC server reflection service when it is enabled.
func RegisterReflection(server reflection.GRPCServer, cfg *config.Config) {
	if cfg.EnableGRPCReflection {
		reflection.Register(server)
	}
}

// ReflectionOnByDefault reports whether reflection is served only because the operator
// left the flag at its default, which is due to change.
func ReflectionOnByDefault(fs *pflag.FlagSet, cfg *config.Config) bool {
	return !cfg.DisableAPI && cfg.EnableGRPCReflection && !fs.Changed(flags.EnableGRPCReflectionFlag)
}
