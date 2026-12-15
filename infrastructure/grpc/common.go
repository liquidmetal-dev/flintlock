package grpc

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	coreerrs "github.com/liquidmetal-dev/flintlock/core/errors"
	"github.com/liquidmetal-dev/flintlock/core/models"
)

// InfoConfig carries the runtime facts ServerInfo needs beyond what's
// already available as internal/version package vars: when the server
// started, and whether/where the guest-agent exec and ssh-proxy services
// are registered.
type InfoConfig struct {
	StartTime       time.Time
	ExecEnabled     bool
	SSHProxyEnabled bool
	// GRPCAPIEndpoint is the listen address shared by the exec and ssh-proxy
	// services, when enabled.
	GRPCAPIEndpoint string
}

// ServerUptime returns the elapsed duration since startTime, guarded against
// zero or future timestamps so ServerInfo never reports bogus or negative uptime.
func ServerUptime(startTime time.Time) time.Duration {
	if startTime.IsZero() {
		return 0
	}

	if elapsed := time.Since(startTime); elapsed > 0 {
		return elapsed
	}

	return 0
}

// UseCaseError gives an error of a snapshot, pause, resume, or restore use case
// the gRPC status code of its kind. Any other error is wrapped with action.
func UseCaseError(action string, err error) error {
	var code codes.Code

	switch {
	case coreerrs.IsSnapshotNotFound(err), coreerrs.IsSpecNotFound(err):
		code = codes.NotFound
	case coreerrs.IsSnapshotAlreadyExists(err), coreerrs.IsSpecAlreadyExists(err):
		code = codes.AlreadyExists
	case coreerrs.IsFailedPrecondition(err):
		code = codes.FailedPrecondition
	case coreerrs.IsInvalidArgument(err):
		code = codes.InvalidArgument
	default:
		return fmt.Errorf("%s: %w", action, err)
	}

	return status.Error(code, err.Error())
}

// ValidateGuestAgentAccess returns a gRPC status error unless vm is in a
// state where dialling its guest-agent vsock device makes sense.
func ValidateGuestAgentAccess(vm *models.MicroVM) error {
	if !vm.Spec.AllowGuestAgent || vm.Status.VSockPath == "" {
		return status.Error(codes.FailedPrecondition, "microvm was not created with guest agent access enabled")
	}

	if vm.Status.State != models.CreatedState {
		return status.Errorf(codes.FailedPrecondition, "microvm is not ready (state: %s)", vm.Status.State)
	}

	return nil
}

// CleanContainerImageReference trims surrounding whitespace and strips control
// characters from raw, reporting whether the value changed.
func CleanContainerImageReference(raw string) (string, bool) {
	if raw == "" {
		return raw, false
	}

	trimmed := strings.TrimSpace(raw)

	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}

		if unicode.IsControl(r) {
			return -1
		}

		return r
	}, trimmed)

	if cleaned == raw {
		return cleaned, false
	}

	return cleaned, true
}

// LogSanitizedField logs a warning when a container image reference was sanitized.
func LogSanitizedField(logger *logrus.Entry, field, originalValue, sanitizedValue string) {
	logger.WithFields(logrus.Fields{
		"field":          field,
		"originalImage":  originalValue,
		"sanitizedImage": sanitizedValue,
	}).Warn("sanitized container image reference before Flintlock processing")
}
