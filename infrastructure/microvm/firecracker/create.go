package firecracker

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/liquidmetal-dev/flintlock/pkg/dirlock"
	"os"
	"os/exec"

	"github.com/firecracker-microvm/firecracker-go-sdk"
	"github.com/sirupsen/logrus"
	"github.com/spf13/afero"

	"github.com/liquidmetal-dev/flintlock/client/cloudinit"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/infrastructure/microvm/shared"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
	"github.com/liquidmetal-dev/flintlock/pkg/process"
)

// socketDirPerm is the mode of the socket directory of a microvm.
const socketDirPerm = 0o700

var errSymlinkNotSupported = errors.New("file system does not support symlinks")

// defaultVendorData is served when the spec has no vendor-data. Without it
// MMDS returns 404 and cloud-init retries the URL for about 10 seconds.
const defaultVendorData = "#cloud-config\n{}\n"

// Create will create a new microvm.
func (p *fcProvider) Create(ctx context.Context, vm *models.MicroVM) error {
	logger := log.GetLogger(ctx).WithFields(logrus.Fields{
		"service": "firecracker_microvm",
		"vmid":    vm.ID.String(),
	})
	logger.Debugf("creating microvm")

	vmState := NewState(vm.ID, p.config.StateRoot, p.config.SocketDir, p.fs)

	if err := p.ensureState(vmState); err != nil {
		return fmt.Errorf("ensuring state dir: %w", err)
	}

	config, err := p.vmmConfig(vm, vmState)
	if err != nil {
		return fmt.Errorf("creating firecracker config: %w", err)
	}

	if vm.Spec.AllowGuestAgent {
		vm.Status.VSockPath = vmState.VSockPath()
	} else {
		vm.Status.VSockPath = ""
	}

	if err = vmState.SetConfig(config); err != nil {
		return fmt.Errorf("saving firecracker config: %w", err)
	}

	if err = writeMetadata(vm, vmState); err != nil {
		return err
	}

	proc, err := p.startFirecracker(p.command(vm, vmState), vmState, p.config.RunDetached)
	if err != nil {
		return fmt.Errorf("starting firecracker process: %w", err)
	}

	if err = vmState.SetPid(proc.Pid); err != nil {
		return fmt.Errorf("saving pid %d to file: %w", proc.Pid, err)
	}

	return nil
}

func (p *fcProvider) vmmConfig(vm *models.MicroVM, vmState State) (*VmmConfig, error) {
	opts := []MicroVMOption{}
	if p.config.MetadataKernelIP {
		opts = append(opts, WithMetadataKernelIP())
	}

	return CreateConfig(WithMicroVM(vm, opts...), WithState(vmState), WithVsock(vm, vmState))
}

// command returns the command that starts firecracker for a microvm from its
// config file.
func (p *fcProvider) command(vm *models.MicroVM, vmState State) *exec.Cmd {
	return p.vmmCommand(vm, vmState,
		"--config-file", vmState.ConfigPath(),
		"--metadata", vmState.MetadataPath(),
	)
}

// vmmCommand returns the command that starts firecracker for a microvm, with
// the arguments every microvm has and then args. The working directory of the
// process is the state directory of the microvm, so that the relative drive
// paths of an overlay root resolve to its own disks.
func (p *fcProvider) vmmCommand(vm *models.MicroVM, vmState State, args ...string) *exec.Cmd {
	allArgs := []string{"--id", vm.ID.UID(), "--boot-timer", "--api-sock", vmState.APISockPath()}
	allArgs = append(allArgs, args...)

	cmd := firecracker.VMCommandBuilder{}.
		WithBin(p.config.FirecrackerBin).
		WithArgs(allArgs).
		Build(context.TODO()) //nolint: contextcheck // Intentional.

	cmd.Dir = vmState.Root()

	return cmd
}

func (p *fcProvider) startFirecracker(cmd *exec.Cmd, vmState State, detached bool) (*os.Process, error) {
	stdOutFile, err := p.fs.OpenFile(vmState.StdoutPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, defaults.DataFilePerm)
	if err != nil {
		return nil, fmt.Errorf("opening stdout file %s: %w", vmState.StdoutPath(), err)
	}

	stdErrFile, err := p.fs.OpenFile(vmState.StderrPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, defaults.DataFilePerm)
	if err != nil {
		return nil, fmt.Errorf("opening sterr file %s: %w", vmState.StderrPath(), err)
	}

	cmd.Stderr = stdErrFile
	cmd.Stdout = stdOutFile
	cmd.Stdin = &bytes.Buffer{}

	if err := p.startProcess(cmd, detached); err != nil {
		return nil, fmt.Errorf("starting firecracker process: %w", err)
	}

	return cmd.Process, nil
}

// startProcess starts the firecracker process of cmd. Tests set startVMM to
// run something else.
func (p *fcProvider) startProcess(cmd *exec.Cmd, detached bool) error {
	if p.startVMM != nil {
		return p.startVMM(cmd, detached)
	}

	if detached {
		return process.DetachedStart(cmd)
	}

	return cmd.Start()
}

func (p *fcProvider) ensureState(vmState State) error {
	exists, err := afero.DirExists(p.fs, vmState.Root())
	if err != nil {
		return fmt.Errorf("checking if state dir %s exists: %w", vmState.Root(), err)
	}

	if !exists {
		if err = dirlock.MkdirAll(p.fs, vmState.Root(), defaults.DataDirPerm); err != nil {
			return fmt.Errorf("creating state directory %s: %w", vmState.Root(), err)
		}
	}

	if err := p.ensureSocketLink(vmState); err != nil {
		return err
	}

	// Remove any stale guest-agent vsock socket so the VMM can bind on (re)create. The VMM isn't
	// running, so a socket left in the state dir by an older flintlock can go too.
	if err := shared.RemoveStaleSockets(p.fs, vmState.VSockPath(), vmState.legacyVSockPath()); err != nil {
		return fmt.Errorf("removing stale vsock socket: %w", err)
	}

	if err := shared.RemoveStaleSockets(p.fs, vmState.APISockPath()); err != nil {
		return fmt.Errorf("removing stale api socket: %w", err)
	}

	logFile, err := p.fs.OpenFile(vmState.LogPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, defaults.DataFilePerm)
	if err != nil {
		return fmt.Errorf("opening log file %s: %w", vmState.LogPath(), err)
	}

	logFile.Close()

	metricsFile, err := p.fs.OpenFile(vmState.MetricsPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, defaults.DataFilePerm)
	if err != nil {
		return fmt.Errorf("opening metrics file %s: %w", vmState.MetricsPath(), err)
	}

	metricsFile.Close()

	return nil
}

// ensureSocketLink creates the socket directory of the microvm and a link to it
// in the state directory. The vsock path in the Firecracker configuration goes
// through this link. A link with another target is replaced.
func (p *fcProvider) ensureSocketLink(vmState State) error {
	socketRoot := vmState.SocketRoot()
	link := vmState.SocketLinkPath()

	if err := p.fs.MkdirAll(socketRoot, socketDirPerm); err != nil {
		return fmt.Errorf("creating socket directory %s: %w", socketRoot, err)
	}

	// The create plan may have made the directory with a wider mode.
	if err := p.fs.Chmod(socketRoot, socketDirPerm); err != nil {
		return fmt.Errorf("setting mode of socket directory %s: %w", socketRoot, err)
	}

	linker, ok := p.fs.(afero.Linker)
	if !ok {
		return fmt.Errorf("creating socket link %s: %w", link, errSymlinkNotSupported)
	}

	if reader, ok := p.fs.(afero.LinkReader); ok {
		if target, err := reader.ReadlinkIfPossible(link); err == nil && target == socketRoot {
			return nil
		}
	}

	if err := p.fs.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing stale socket link %s: %w", link, err)
	}

	if err := linker.SymlinkIfPossible(socketRoot, link); err != nil {
		return fmt.Errorf("creating socket link %s: %w", link, err)
	}

	return nil
}

func writeMetadata(vm *models.MicroVM, vmState State) error {
	if err := vmState.SetMetadata(&Metadata{Latest: mmdsMetadata(vm.Spec.Metadata)}); err != nil {
		return fmt.Errorf("saving firecracker metadata: %w", err)
	}

	return nil
}

func mmdsMetadata(specMetadata map[string]string) map[string]string {
	latest := make(map[string]string, len(specMetadata)+1)
	for key, value := range specMetadata {
		latest[key] = value
	}

	if _, ok := latest[cloudinit.VendorDataKey]; !ok {
		latest[cloudinit.VendorDataKey] = base64.StdEncoding.EncodeToString([]byte(defaultVendorData))
	}

	return latest
}
