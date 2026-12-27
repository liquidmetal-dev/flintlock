//go:build e2e
// +build e2e

package utils

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	ccfg "github.com/containerd/containerd/v2/cmd/containerd/server/config"
	"github.com/containerd/containerd/v2/plugins/snapshots/devmapper/dmsetup"
	gk "github.com/onsi/ginkgo/v2"
	gm "github.com/onsi/gomega"
	"github.com/onsi/gomega/gexec"
	"github.com/pelletier/go-toml"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/liquidmetal-dev/flintlock/api/services/microvm/v1alpha1"
	execv1 "github.com/liquidmetal-dev/flintlock/api/services/microvmexec/v1alpha1"
	snapv1 "github.com/liquidmetal-dev/flintlock/api/services/snapshot/v1alpha1"
)

const (
	containerdBin      = "containerd"
	flintlockCmdDir    = "github.com/liquidmetal-dev/flintlock/cmd/flintlockd"
	containerdCfgDir   = "/etc/containerd"
	containerdRootDir  = "/var/lib/containerd-e2e"
	containerdStateDir = "/run/containerd-e2e"
	containerdCfg      = containerdCfgDir + "/config-e2e.toml"
	containerdSocket   = containerdStateDir + "/containerd.sock"
	devMapperRoot      = containerdRootDir + "/snapshotter/devmapper"
	grpcDialTarget     = "127.0.0.1:9090"
	loopDeviceTag      = "e2e"
	bridgeName         = "fl-e2e-br0"
	e2eDataDir         = "/var/lib/flintlock-e2e"
	// This is where hack/scripts/devpool.sh creates the files which back the thinpool.
	thinpoolBackingDir = "/var/lib/containerd-dev/snapshotter/devmapper"

	// HostsDir is the certs.d directory flintlockd reads registry hosts.toml
	// files from during the tests.
	HostsDir = e2eDataDir + "/certs.d"
	// VirtioFSDir is the directory under which the tests make the directories
	// which they share with a microvm. It goes with the other directories of
	// the tests at the teardown.
	VirtioFSDir = e2eDataDir + "/virtiofs"

	minContainerdMajor = 2
)

// Runner holds test runner configuration.
type Runner struct {
	params            *Params
	flintlockdBin     string
	containerdSession *gexec.Session
	flintlockdSession *gexec.Session
	flintlockdConn    *grpc.ClientConn
	flintlockdFlags   []string

	// unregisterCleanup unregisters Teardown from the signal handler. It
	// is set by Setup and cleared by Teardown.
	unregisterCleanup func()
	// tornDown is set by the first Teardown, so that a second one, from
	// the signal handler or from the defer of the test, does nothing.
	tornDown bool
}

// NewRunner creates a new instance of Runner with a set of Params. flintlockd
// gets the extra flags after the flags of the runner.
func NewRunner(params *Params, flintlockdFlags ...string) Runner {
	return Runner{
		params:          params,
		flintlockdFlags: flintlockdFlags,
	}
}

// Setup is a helper for the e2e tests which:
// - checks that the VMMs of the providers are on the PATH
// - checks that the containerd on the PATH is a supported version
// - sets up devicemapper thinpools
// - writes containerd config
// - compiles flintlockd
// - starts containerd
// - starts flintlockd
// - opens a connection to the grpc server
// - returns a new MicroVMClient which can then be used in testing
// All opened connections and started processes are saved for later shutdown.
// Teardown should be called before Setup in a defer.
func (r *Runner) Setup() v1alpha1.MicroVMClient {
	// Register the teardown before anything is set up, so that it also
	// runs when the tests are interrupted during the setup.
	teardownMu.Lock()
	r.unregisterCleanup = RegisterInterruptCleanup(r.teardownOnInterrupt)
	teardownMu.Unlock()

	r.checkVMMs()
	checkContainerdVersion()

	if r.isTornDown() {
		return nil
	}

	makeDirectories()

	if r.isTornDown() {
		return nil
	}

	r.createThinPools()

	if r.isTornDown() {
		return nil
	}

	createBridge()

	if r.isTornDown() {
		return nil
	}

	r.writeContainerdConfig()

	if r.isTornDown() {
		return nil
	}

	r.buildFLBinary()

	if r.isTornDown() {
		return nil
	}

	r.startContainerd()

	if r.isTornDown() {
		return nil
	}

	r.startFlintlockd()

	if r.isTornDown() {
		return nil
	}

	r.dialGRPCServer()

	teardownMu.Lock()
	conn := r.flintlockdConn
	teardownMu.Unlock()

	if conn == nil {
		return nil
	}

	return v1alpha1.NewMicroVMClient(conn)
}

func (r *Runner) isTornDown() bool {
	teardownMu.Lock()
	defer teardownMu.Unlock()

	return r.tornDown
}

// Teardown will gracefully close and kill all connections and processes which were
// opened as part of Setup.
// It should be called before Setup as part of a defer:
//
// r := utils.Runner{}
// defer r.Teardown()
// r.Setup()
// .
func (r *Runner) Teardown() {
	if err := r.teardown(false); err != nil {
		gm.Expect(err).NotTo(gm.HaveOccurred())
	}
}

// teardownOnInterrupt runs teardown from the interrupt signal handler. Errors
// are logged rather than asserted with Gomega, because a failed assertion in a
// non-test goroutine aborts the goroutine before cleanup finishes and prevents
// os.Exit from running.
func (r *Runner) teardownOnInterrupt() {
	if err := r.teardown(true); err != nil {
		log.Printf("TEST INFO: errors during interrupt teardown: %s", err)
	}
}

func (r *Runner) teardown(onInterrupt bool) error {
	// The signal handler can call teardown while the deferred teardown of
	// the test runs, and the other way round.
	teardownMu.Lock()
	defer teardownMu.Unlock()

	if r.tornDown {
		return nil
	}

	r.tornDown = true

	if r.unregisterCleanup != nil {
		r.unregisterCleanup()
		r.unregisterCleanup = nil
	}

	skipTeardown := r.params != nil && (r.params.SkipTeardown || r.params.SkipDelete)

	// On interrupt, delete active MicroVMs and snapshots before closing the
	// gRPC connection and stopping flintlockd. VMMs run in their own session
	// and keep running when flintlockd is stopped, holding thinpool devices
	// open so the thinpool cannot be removed.
	if onInterrupt && !skipTeardown && r.flintlockdConn != nil {
		CleanupActiveResources(
			v1alpha1.NewMicroVMClient(r.flintlockdConn),
			snapv1.NewSnapshotServiceClient(r.flintlockdConn),
		)
	}

	if r.flintlockdConn != nil {
		_ = r.flintlockdConn.Close()
		r.flintlockdConn = nil
	}

	// If either of these is true, we should still close the connection held
	// by the runner itself. The other processes can be killed manually after
	// debugging.
	if skipTeardown {
		log.Println("TEST INFO: skipping teardown, containerd, flintlockd and their resources are left in place")

		return nil
	}

	var errs []error

	if err := stopSession("flintlockd", r.flintlockdSession); err != nil {
		errs = append(errs, err)
	}

	r.flintlockdSession = nil

	if err := stopSession("containerd", r.containerdSession); err != nil {
		errs = append(errs, err)
	}

	r.containerdSession = nil

	if err := deleteBridge(); err != nil {
		errs = append(errs, err)
	}

	if err := r.cleanupThinPools(); err != nil {
		errs = append(errs, err)
	}

	if err := cleanupDirectories(); err != nil {
		errs = append(errs, err)
	}

	log.Println("TEST INFO: removing the flintlockd build artefacts")
	gexec.CleanupBuildArtifacts()

	return errors.Join(errs...)
}

func makeDirectories() {
	gm.Expect(os.MkdirAll(devMapperRoot, os.ModePerm)).To(gm.Succeed())
	gm.Expect(os.MkdirAll(containerdStateDir, os.ModePerm)).To(gm.Succeed())
	gm.Expect(os.MkdirAll(containerdCfgDir, os.ModePerm)).To(gm.Succeed())
	gm.Expect(os.MkdirAll(HostsDir, os.ModePerm)).To(gm.Succeed())
}

func cleanupDirectories() error {
	log.Printf("TEST INFO: removing directories %s, %s, %s and %s",
		containerdCfgDir, containerdRootDir, containerdStateDir, e2eDataDir)

	var errs []error

	for _, dir := range []string{containerdCfgDir, containerdRootDir, containerdStateDir, e2eDataDir} {
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, fmt.Errorf("removing directory %s: %w", dir, err))
		}
	}

	return errors.Join(errs...)
}

// ContainerdMajorVersion returns the major version from the output of
// 'containerd --version', which has the form
// 'containerd <package> <version> <revision>'.
func ContainerdMajorVersion(versionOutput string) (int, error) {
	const versionField = 2

	fields := strings.Fields(versionOutput)
	if len(fields) <= versionField {
		return 0, fmt.Errorf("unexpected containerd version output %q", versionOutput)
	}

	version := strings.TrimPrefix(fields[versionField], "v")
	majorStr, _, _ := strings.Cut(version, ".")

	major, err := strconv.Atoi(majorStr)
	if err != nil {
		return 0, fmt.Errorf("parsing containerd version %q: %w", fields[versionField], err)
	}

	return major, nil
}

// checkVMMs stops the test before anything is set up if a VMM is not
// installed. flintlockd would start without it, and the microvm would stay
// PENDING with nothing in the API that says why.
func (r *Runner) checkVMMs() {
	for _, provider := range r.params.Providers {
		binary, version, err := provider.BinaryVersion()
		gm.Expect(err).NotTo(gm.HaveOccurred(),
			"the tests need the VMM of the %s provider, use -providers to run them without it", provider.Name)

		log.Printf("TEST INFO: found the VMM of the %s provider at %s, version: %s", provider.Name, binary, version)
	}
}

func checkContainerdVersion() {
	output, err := exec.Command(containerdBin, "--version").Output()
	gm.Expect(err).NotTo(gm.HaveOccurred())

	log.Printf("TEST INFO: found containerd version: %s", strings.TrimSpace(string(output)))

	major, err := ContainerdMajorVersion(string(output))
	gm.Expect(err).NotTo(gm.HaveOccurred())
	gm.Expect(major).To(gm.BeNumerically(">=", minContainerdMajor),
		"the e2e tests need containerd v%d or later, found: %s", minContainerdMajor, strings.TrimSpace(string(output)))
}

func (r *Runner) createThinPools() {
	if r.params.SkipSetupThinpool {
		log.Printf("TEST INFO: skipping thinpool setup, using existing thinpool %s", r.params.ThinpoolName)

		return
	}

	log.Printf("TEST INFO: creating thinpool %s", r.params.ThinpoolName)

	scriptPath := filepath.Join(baseDir(), "hack", "scripts", "devpool.sh")
	command := exec.Command(scriptPath, r.params.ThinpoolName, loopDeviceTag)
	session, err := gexec.Start(command, gk.GinkgoWriter, gk.GinkgoWriter)

	gm.Expect(err).NotTo(gm.HaveOccurred())
	gm.Eventually(session, "20s").Should(gexec.Exit(0))
}

func (r *Runner) cleanupThinPools() error {
	if r.params == nil || r.params.SkipSetupThinpool {
		if r.params != nil {
			log.Printf("TEST INFO: skipping thinpool cleanup, thinpool %s is left in place", r.params.ThinpoolName)
		}

		return nil
	}

	log.Printf("TEST INFO: removing thinpool %s, its loop devices and backing files", r.params.ThinpoolName)

	var errs []error

	if err := dmsetup.RemoveDevice(r.params.ThinpoolName, dmsetup.RemoveWithForce); err != nil {
		errs = append(errs, fmt.Errorf("removing thinpool %s: %w", r.params.ThinpoolName, err))
	}

	cmd := exec.Command("losetup")

	loopDevices, err := grep(cmd, loopDeviceTag, 0)
	if err != nil {
		errs = append(errs, fmt.Errorf("listing loop devices: %w", err))
	}

	for _, dev := range loopDevices {
		if output, err := exec.Command("losetup", "-d", dev).CombinedOutput(); err != nil {
			errs = append(errs, fmt.Errorf("detaching loop device %s: %w (%s)", dev, err, strings.TrimSpace(string(output))))
		}
	}

	// The backing files hold the thinpool metadata. If they are reused with a
	// new containerd root then the snapshotter will try to create devices with
	// ids that already exist in the pool.
	for _, name := range []string{"data", "metadata"} {
		backingFile := filepath.Join(thinpoolBackingDir, name+"-"+loopDeviceTag)
		if err := os.RemoveAll(backingFile); err != nil {
			errs = append(errs, fmt.Errorf("removing backing file %s: %w", backingFile, err))
		}
	}

	return errors.Join(errs...)
}

func createBridge() {
	if bridgeExists() {
		log.Printf("TEST INFO: bridge %s already exists", bridgeName)
	} else {
		log.Printf("TEST INFO: creating bridge %s", bridgeName)

		addCmd := exec.Command("ip", "link", "add", bridgeName, "type", "bridge")
		addSession, err := gexec.Start(addCmd, gk.GinkgoWriter, gk.GinkgoWriter)
		gm.Expect(err).NotTo(gm.HaveOccurred())
		gm.Eventually(addSession).Should(gexec.Exit(0))
	}

	upCmd := exec.Command("ip", "link", "set", bridgeName, "up")
	upSession, err := gexec.Start(upCmd, gk.GinkgoWriter, gk.GinkgoWriter)
	gm.Expect(err).NotTo(gm.HaveOccurred())
	gm.Eventually(upSession).Should(gexec.Exit(0))
}

func bridgeExists() bool {
	cmd := exec.Command("ip", "link", "show", bridgeName)

	return cmd.Run() == nil
}

func deleteBridge() error {
	if !bridgeExists() {
		log.Printf("TEST INFO: bridge %s does not exist, nothing to delete", bridgeName)

		return nil
	}

	log.Printf("TEST INFO: deleting bridge %s", bridgeName)

	if output, err := exec.Command("ip", "link", "delete", bridgeName, "type", "bridge").CombinedOutput(); err != nil {
		return fmt.Errorf("deleting bridge %s: %w (%s)", bridgeName, err, strings.TrimSpace(string(output)))
	}

	return nil
}

func (r *Runner) writeContainerdConfig() {
	dmplug := map[string]interface{}{
		"pool_name":       r.params.ThinpoolName,
		"root_path":       devMapperRoot,
		"base_image_size": "10GB",
		"discard_blocks":  true,
	}
	cfg := ccfg.Config{
		Version: 3,
		Root:    containerdRootDir,
		State:   containerdStateDir,
		GRPC: ccfg.GRPCConfig{
			Address: containerdSocket,
		},
		Metrics: ccfg.MetricsConfig{
			Address: "127.0.0.1:1338",
		},
		Debug: ccfg.Debug{
			Level: r.params.ContainerdLogLevel,
		},
		Plugins: map[string]any{
			"io.containerd.snapshotter.v1.devmapper": dmplug,
		},
	}

	log.Printf("TEST INFO: writing containerd config to %s (root %s, state %s)",
		containerdCfg, containerdRootDir, containerdStateDir)

	f, err := os.Create(containerdCfg)
	gm.Expect(err).NotTo(gm.HaveOccurred())

	defer f.Close()

	gm.Expect(toml.NewEncoder(f).Encode(cfg)).To(gm.Succeed())
}

func (r *Runner) buildFLBinary() {
	log.Println("TEST INFO: building flintlockd")

	flBin, err := gexec.Build(flintlockCmdDir)
	gm.Expect(err).NotTo(gm.HaveOccurred())

	log.Printf("TEST INFO: built flintlockd at %s", flBin)

	r.flintlockdBin = flBin
}

func (r *Runner) startContainerd() {
	log.Printf("TEST INFO: starting containerd with config %s and log level %s",
		containerdCfg, r.params.ContainerdLogLevel)

	ctrdCmd := exec.Command(containerdBin, "--config", containerdCfg)
	// Start containerd in its own process group so Ctrl-C does not terminate
	// it before the interrupt handler deletes active MicroVMs.
	ctrdCmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	ctrdSess, err := gexec.Start(ctrdCmd, gk.GinkgoWriter, gk.GinkgoWriter)
	gm.Expect(err).NotTo(gm.HaveOccurred())

	teardownMu.Lock()
	if r.tornDown {
		teardownMu.Unlock()
		_ = stopSession("containerd", ctrdSess)

		return
	}

	r.containerdSession = ctrdSess
	teardownMu.Unlock()
}

func (r *Runner) startFlintlockd() {
	parentIface, err := getParentInterface()
	gm.Expect(err).NotTo(gm.HaveOccurred())

	providerFlags, err := ProviderFlags(r.params.Providers)
	gm.Expect(err).NotTo(gm.HaveOccurred())

	args := []string{
		"run",
		"--containerd-socket", containerdSocket,
		"--containerd-hosts-dir", HostsDir,
		"--parent-iface", parentIface,
		"--bridge-name", bridgeName,
		"--verbosity", r.params.FlintlockdLogLevel,
		"--insecure",
	}
	args = append(args, providerFlags...)

	args = append(args, OverlayFlags(r.params.OverlayInitrdImage)...)
	args = append(args, r.flintlockdFlags...)

	//nolint: gosec // We know what we're doing.
	flCmd := exec.Command(r.flintlockdBin, args...)
	// Start flintlockd in its own process group so Ctrl-C does not shut it
	// down before the interrupt handler deletes active MicroVMs and snapshots.
	flCmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	log.Printf("TEST INFO: starting flintlockd with arguments: %s", strings.Join(flCmd.Args[1:], " "))

	flSess, err := gexec.Start(flCmd, gk.GinkgoWriter, gk.GinkgoWriter)
	gm.Expect(err).NotTo(gm.HaveOccurred())

	teardownMu.Lock()
	if r.tornDown {
		teardownMu.Unlock()
		_ = stopSession("flintlockd", flSess)

		return
	}

	r.flintlockdSession = flSess
	teardownMu.Unlock()
}

func (r *Runner) dialGRPCServer() {
	log.Printf("TEST INFO: connecting to flintlockd at %s", grpcDialTarget)

	conn, err := grpc.NewClient(grpcDialTarget, grpc.WithTransportCredentials(insecure.NewCredentials()))
	gm.Expect(err).NotTo(gm.HaveOccurred())

	// NewClient does not connect, so wait for the connection to be ready
	// before returning, as the blocking dial did.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	conn.Connect()

	for state := conn.GetState(); state != connectivity.Ready; state = conn.GetState() {
		if !conn.WaitForStateChange(ctx, state) {
			gm.Expect(ctx.Err()).NotTo(gm.HaveOccurred(), "timed out connecting to flintlockd")
		}
	}

	log.Printf("TEST INFO: connected to flintlockd at %s", grpcDialTarget)

	teardownMu.Lock()
	if r.tornDown {
		teardownMu.Unlock()
		_ = conn.Close()

		return
	}

	r.flintlockdConn = conn
	teardownMu.Unlock()
}

func getParentInterface() (string, error) {
	cmd := exec.Command("ip", "route", "show")

	iface, err := grep(cmd, "default", 4)
	if err != nil {
		return "", err
	}

	if len(iface) == 0 {
		return "", errors.New("parent interface not found")
	}

	return iface[0], nil
}

func grep(cmd *exec.Cmd, match string, loc int) ([]string, error) {
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("running %s: %w", cmd.Path, err)
	}

	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	out := []string{}

	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, match) {
			parts := strings.Fields(line)
			if loc < len(parts) {
				out = append(out, parts[loc])
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scanning output of %s: %w", cmd.Path, err)
	}

	return out, nil
}

func baseDir() string {
	wd, err := os.Getwd()
	gm.Expect(err).NotTo(gm.HaveOccurred())

	return filepath.Dir(filepath.Dir(wd))
}

// SnapshotClient returns a client of the snapshot service of the flintlockd
// which Setup started.
func (r *Runner) SnapshotClient() snapv1.SnapshotServiceClient {
	return snapv1.NewSnapshotServiceClient(r.flintlockdConn)
}

// ExecClient returns a client of the exec service of the flintlockd which
// Setup started. flintlockd only serves it with --enable-exec-api.
func (r *Runner) ExecClient() execv1.MicroVMExecClient {
	return execv1.NewMicroVMExecClient(r.flintlockdConn)
}
