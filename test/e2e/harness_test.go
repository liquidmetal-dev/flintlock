//go:build e2e
// +build e2e

package e2e_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	"github.com/spf13/cobra"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
	"gopkg.in/yaml.v2"

	"github.com/liquidmetal-dev/flintlock/api/services/microvm/v1alpha1"
	snapv1 "github.com/liquidmetal-dev/flintlock/api/services/snapshot/v1alpha1"
	"github.com/liquidmetal-dev/flintlock/api/types"
	"github.com/liquidmetal-dev/flintlock/internal/command/flags"
	"github.com/liquidmetal-dev/flintlock/internal/config"
	"github.com/liquidmetal-dev/flintlock/pkg/ptr"
	u "github.com/liquidmetal-dev/flintlock/test/e2e/utils"
)

func TestParseProviders(t *testing.T) {
	type provider struct {
		name    string
		pidFile string
	}

	var (
		firecracker     = provider{name: "firecracker", pidFile: "firecracker.pid"}
		cloudHypervisor = provider{name: "cloudhypervisor", pidFile: "cloudhypervisor.pid"}
	)

	tt := []struct {
		name      string
		value     string
		expected  []provider
		expectErr bool
	}{
		{
			name:     "one provider",
			value:    "cloudhypervisor",
			expected: []provider{cloudHypervisor},
		},
		{
			name:     "both providers",
			value:    "firecracker,cloudhypervisor",
			expected: []provider{firecracker, cloudHypervisor},
		},
		{
			name:     "the order is kept, the first one is the default provider",
			value:    "cloudhypervisor,firecracker",
			expected: []provider{cloudHypervisor, firecracker},
		},
		{
			name:     "spaces around the names",
			value:    " firecracker , cloudhypervisor ",
			expected: []provider{firecracker, cloudHypervisor},
		},
		{
			name:      "unknown provider",
			value:     "firecracker,qemu",
			expectErr: true,
		},
		{
			name:      "provider given twice",
			value:     "firecracker,firecracker",
			expectErr: true,
		},
		{
			name:      "no providers",
			value:     "",
			expectErr: true,
		},
		{
			name:      "empty name",
			value:     "firecracker,",
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			providers, err := u.ParseProviders(tc.value)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())

			parsed := []provider{}
			for _, p := range providers {
				parsed = append(parsed, provider{name: p.Name, pidFile: p.PidFile})
			}

			g.Expect(parsed).To(Equal(tc.expected))
		})
	}
}

// The spec names the provider and boots the guest with the kernel of the
// provider. Which kernel that is, is a fact of the provider and not of this
// test.
func TestNewMicroVMSpecUsesTheProvider(t *testing.T) {
	for _, provider := range u.KnownProviders() {
		t.Run(provider.Name, func(t *testing.T) {
			g := NewWithT(t)

			spec, err := u.NewMicroVMSpec(provider, "mvm0", "ns0")
			g.Expect(err).NotTo(HaveOccurred())

			g.Expect(spec.Id).To(Equal("mvm0"))
			g.Expect(spec.Namespace).To(Equal("ns0"))
			g.Expect(spec.Provider).To(HaveValue(Equal(provider.Name)))
			g.Expect(spec.Kernel.Image).To(Equal(provider.KernelImage))
			g.Expect(spec.Kernel.Filename).To(HaveValue(Equal(provider.KernelFilename)))
		})
	}
}

// The test of a guest which cannot boot needs a kernel which Cloud Hypervisor
// refuses. It must not be the kernel of a provider: the test would stop to
// work when the provider gets a kernel which has a PVH entry point.
func TestKernelWithoutPVHIsNotAKernelOfAProvider(t *testing.T) {
	g := NewWithT(t)

	for _, provider := range u.KnownProviders() {
		g.Expect(provider.KernelImage).NotTo(Equal(u.KernelWithoutPVHImage),
			"the %s provider boots its guests with the kernel without PVH", provider.Name)
	}
}

// The network config of the guest matches the interface by its MAC address,
// and has a static address so that the guest does not wait for DHCP.
func TestNewMicroVMSpecNetworkInterface(t *testing.T) {
	g := NewWithT(t)

	testNetwork := &net.IPNet{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)}

	newSpec := func(name, namespace string) *types.MicroVMSpec {
		spec, err := u.NewMicroVMSpec(u.Firecracker(), name, namespace)
		g.Expect(err).NotTo(HaveOccurred())

		return spec
	}

	first := newSpec("mvm0", "ns0")
	g.Expect(first.Interfaces).To(HaveLen(1))
	g.Expect(first.Interfaces[0].Type).To(Equal(types.NetworkInterface_TAP))

	mac, err := net.ParseMAC(first.Interfaces[0].GetGuestMac())
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(mac).To(HaveLen(6))
	g.Expect(mac[0]&0x01).To(BeZero(), "%s is not a unicast address", mac)
	g.Expect(mac[0]&0x02).NotTo(BeZero(), "%s is not a locally administered address", mac)

	g.Expect(first.Interfaces[0].Address).NotTo(BeNil())
	g.Expect(first.Interfaces[0].Address.Gateway).To(BeNil())

	ip, network, err := net.ParseCIDR(first.Interfaces[0].Address.Address)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(testNetwork.Contains(ip)).To(BeTrue(), "%s is not in %s", ip, testNetwork)
	g.Expect(ip.Equal(network.IP)).To(BeFalse(), "%s is the address of the network", ip)
	g.Expect(ip.To4()[3]).NotTo(BeElementOf(byte(0), byte(255)))

	again := newSpec("mvm0", "ns0")
	g.Expect(again.Interfaces[0].GetGuestMac()).To(Equal(first.Interfaces[0].GetGuestMac()))
	g.Expect(again.Interfaces[0].Address.Address).To(Equal(first.Interfaces[0].Address.Address))

	for _, other := range []*types.MicroVMSpec{
		newSpec("mvm1", "ns0"),
		newSpec("mvm0", "ns1"),
	} {
		g.Expect(other.Interfaces[0].GetGuestMac()).NotTo(Equal(first.Interfaces[0].GetGuestMac()))
		g.Expect(other.Interfaces[0].Address.Address).NotTo(Equal(first.Interfaces[0].Address.Address))
	}
}

func TestReadPID(t *testing.T) {
	writeFile := func(g Gomega, dir, name, content string) {
		g.Expect(os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)).To(Succeed())
	}

	tt := []struct {
		name      string
		files     map[string]string
		expected  int
		expectErr bool
	}{
		{
			name:     "pid file of the provider",
			files:    map[string]string{"cloudhypervisor.pid": "4242"},
			expected: 4242,
		},
		{
			name:     "pid with a newline",
			files:    map[string]string{"cloudhypervisor.pid": "4242\n"},
			expected: 4242,
		},
		{
			name:      "no pid file",
			files:     map[string]string{},
			expectErr: true,
		},
		{
			name:      "pid file of another provider",
			files:     map[string]string{"firecracker.pid": "4242"},
			expectErr: true,
		},
		{
			// The file is empty between the moment it is created and the moment
			// the pid is written to it.
			name:      "pid file which is still empty",
			files:     map[string]string{"cloudhypervisor.pid": ""},
			expectErr: true,
		},
		{
			name:      "pid which is not a number",
			files:     map[string]string{"cloudhypervisor.pid": "abc"},
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			dir := t.TempDir()
			for name, content := range tc.files {
				writeFile(g, dir, name, content)
			}

			pid, err := u.ReadPID(dir, u.CloudHypervisor())
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(pid).To(Equal(tc.expected))
		})
	}
}

func TestVMMPidFiles(t *testing.T) {
	g := NewWithT(t)

	dir := t.TempDir()
	g.Expect(u.VMMPidFiles(dir)).To(BeEmpty())
	g.Expect(u.VMMPidFiles(filepath.Join(dir, "missing"))).To(BeEmpty())

	g.Expect(os.WriteFile(filepath.Join(dir, "firecracker.log"), []byte("log"), 0o600)).To(Succeed())
	g.Expect(u.VMMPidFiles(dir)).To(BeEmpty())

	g.Expect(os.WriteFile(filepath.Join(dir, "cloudhypervisor.pid"), []byte("1"), 0o600)).To(Succeed())
	g.Expect(u.VMMPidFiles(dir)).To(Equal([]string{filepath.Join(dir, "cloudhypervisor.pid")}))

	g.Expect(os.WriteFile(filepath.Join(dir, "firecracker.pid"), []byte("2"), 0o600)).To(Succeed())
	g.Expect(u.VMMPidFiles(dir)).To(ConsistOf(
		filepath.Join(dir, "firecracker.pid"),
		filepath.Join(dir, "cloudhypervisor.pid"),
	))
}

func TestMicroVMMetadata(t *testing.T) {
	g := NewWithT(t)

	metadata, err := u.MicroVMMetadata("mvm0", "ns0")
	g.Expect(err).NotTo(HaveOccurred())

	// Cloud Hypervisor cannot build the cloud-init image if a value is not base64.
	userData, err := base64.StdEncoding.DecodeString(metadata["user-data"])
	g.Expect(err).NotTo(HaveOccurred())
	// cloud-init ignores user-data which does not start with this line.
	g.Expect(string(userData)).To(HavePrefix("#cloud-config\n"))

	cloudConfig := map[string]any{}
	g.Expect(yaml.Unmarshal(userData, &cloudConfig)).To(Succeed())
	g.Expect(cloudConfig).To(HaveKeyWithValue("hostname", "mvm0"))
	// cloud-init replaces $UPTIME, so the text on the console of a guest which
	// has booted is not the text which is in the user-data.
	g.Expect(cloudConfig).To(HaveKeyWithValue("final_message", "flintlock-e2e boot ok ns0/mvm0 uptime=$UPTIME"))
	// The bridge of the tests has no DHCP server, dhclient would hold up the boot.
	g.Expect(cloudConfig).NotTo(HaveKey("runcmd"))
	g.Expect(cloudConfig).NotTo(HaveKey("users"))

	metaData, err := base64.StdEncoding.DecodeString(metadata["meta-data"])
	g.Expect(err).NotTo(HaveOccurred())

	// There is no instance_id, so that flintlockd sets it to the uid of the microvm.
	instanceData := map[string]string{}
	g.Expect(yaml.Unmarshal(metaData, &instanceData)).To(Succeed())
	g.Expect(instanceData).To(Equal(map[string]string{
		"local_hostname": "mvm0",
		"platform":       "liquid_metal",
	}))
}

func TestPrivateImageRef(t *testing.T) {
	g := NewWithT(t)

	g.Expect(u.PrivateImageRef("ghcr.io/liquidmetal-dev/flintlock-kernel:5.10.77")).
		To(Equal("127.0.0.1:5050/liquidmetal-dev/flintlock-kernel:5.10.77"))
}

func TestManifestPath(t *testing.T) {
	g := NewWithT(t)

	g.Expect(u.ManifestPath("127.0.0.1:5050/liquidmetal-dev/flintlock-kernel:5.10.77")).
		To(Equal("/v2/liquidmetal-dev/flintlock-kernel/manifests/5.10.77"))
}

// The lines are from the log of the registry in a run of the tests, without
// the fields which come after the headers.
const registryLog = `{"time":"2026-09-27T14:54:53.327480622Z","level":"info","message":"HTTP API","module":"http","component":"session","clientIP":"127.0.0.1:45590","method":"GET","path":"/v2/","statusCode":401,"latency":"0s","bodySize":253,"headers":{"Accept":["application/vnd.oci.image.manifest.v1+json"],"Accept-Encoding":["gzip"],"User-Agent":["Go-http-client/1.1"]}}
{"time":"2026-09-27T14:54:55.736062174Z","level":"info","message":"HTTP API","module":"http","username":"flintlock","component":"session","clientIP":"127.0.0.1:45614","method":"PUT","path":"/v2/liquidmetal-dev/flintlock-kernel/manifests/5.10.77","statusCode":201,"latency":"0s","bodySize":0,"headers":{"Accept-Encoding":["gzip"],"Authorization":["******"],"Content-Length":["563"],"User-Agent":["skopeo/1.13.3"]}}
{"time":"2026-09-27T14:54:58.875543634Z","level":"info","message":"HTTP API","module":"http","component":"session","clientIP":"127.0.0.1:38398","method":"GET","path":"/v2/liquidmetal-dev/flintlock-kernel/manifests/5.10.77","statusCode":401,"latency":"0s","bodySize":253,"headers":{"Accept":["application/vnd.oci.image.manifest.v1+json"],"Accept-Encoding":["gzip"],"User-Agent":["Go-http-client/1.1"]}}
this line is not JSON
{"time":"2026-09-27T14:54:58.9Z","level":"info","message":"some other message","path":"/v2/liquidmetal-dev/flintlock-kernel/manifests/5.10.77","statusCode":200,"headers":{"User-Agent":["containerd/2.2.0+unknown"]}}
{"time":"2026-09-27T14:54:59.020350976Z","level":"info","message":"HTTP API","module":"http","username":"flintlock","component":"session","clientIP":"127.0.0.1:38432","method":"HEAD","path":"/v2/liquidmetal-dev/capmvm-k8s-os/manifests/1.23.5","statusCode":200,"latency":"0s","bodySize":0,"headers":{"Authorization":["******"],"User-Agent":["containerd/2.2.0+unknown"]}}
{"time":"2026-09-27T14:55:18.1Z","level":"info","message":"HTTP API","module":"http","username":"flintlock","component":"session","clientIP":"127.0.0.1:57850","method":"HEAD","path":"/v2/liquidmetal-dev/flintlock-kernel/manifests/5.10.77","statusCode":200,"latency":"0s","bodySize":0,"headers":{"Authorization":["******"],"User-Agent":["containerd/2.2.0+unknown"]}}
{"time":"2026-09-27T14:55:18.224102545Z","level":"info","message":"HTTP API","module":"http","username":"flintlock","component":"session","clientIP":"127.0.0.1:57850","method":"GET","path":"/v2/liquidmetal-dev/flintlock-kernel/blobs/sha256:ac7c335c24f68ce5f1cae03eabedcecd29326badf138a8e0c8457c710364246b","statusCode":200,"latency":"0s","bodySize":698,"headers":{"Accept":["application/vnd.oci.image.config.v1+json, */*"],"Authorization":["******"],"User-Agent":["containerd/2.2.0+unknown"]}}
{"time":"2026-09-27T14:55:19.1Z","level":"info","message":"HTTP API","module":"http","component":"session","clientIP":"127.0.0.1:57850","method":"GET","path":"/v2/liquidmetal-dev/flintlock-kernel-other/manifests/5.10.77","statusCode":404,"latency":"0s","bodySize":0,"headers":{"User-Agent":["containerd/2.2.0+unknown"]}}
`

func TestRequestsFromLog(t *testing.T) {
	const (
		kernelImage = "127.0.0.1:5050/liquidmetal-dev/flintlock-kernel:5.10.77"
		kernelBlob  = "/v2/liquidmetal-dev/flintlock-kernel/blobs/" +
			"sha256:ac7c335c24f68ce5f1cae03eabedcecd29326badf138a8e0c8457c710364246b"
		kernelByTag  = "/v2/liquidmetal-dev/flintlock-kernel/manifests/5.10.77"
		rootImage    = "127.0.0.1:5050/liquidmetal-dev/capmvm-k8s-os:1.23.5"
		rootByTag    = "/v2/liquidmetal-dev/capmvm-k8s-os/manifests/1.23.5"
		missingImage = "127.0.0.1:5050/liquidmetal-dev/missing:1.0.0"
	)

	tt := []struct {
		name            string
		image           string
		userAgentPrefix string
		expected        []u.RegistryRequest
	}{
		{
			name:            "requests of containerd for the kernel image",
			image:           kernelImage,
			userAgentPrefix: u.ContainerdUserAgent,
			expected: []u.RegistryRequest{
				{Method: "HEAD", Path: kernelByTag, Status: 200},
				{Method: "GET", Path: kernelBlob, Status: 200},
			},
		},
		{
			name:            "requests of containerd for the root image",
			image:           rootImage,
			userAgentPrefix: u.ContainerdUserAgent,
			expected: []u.RegistryRequest{
				{Method: "HEAD", Path: rootByTag, Status: 200},
			},
		},
		{
			name:            "requests of the test itself are not those of containerd",
			image:           kernelImage,
			userAgentPrefix: "Go-http-client/",
			expected: []u.RegistryRequest{
				{Method: "GET", Path: kernelByTag, Status: 401},
			},
		},
		{
			name:            "image which was not requested",
			image:           missingImage,
			userAgentPrefix: u.ContainerdUserAgent,
			expected:        []u.RegistryRequest{},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			g.Expect(u.RequestsFromLog([]byte(registryLog), tc.image, tc.userAgentPrefix)).To(Equal(tc.expected))
		})
	}
}

func TestContainerdMajorVersion(t *testing.T) {
	tt := []struct {
		name      string
		output    string
		expected  int
		expectErr bool
	}{
		{
			name:     "v2 release build",
			output:   "containerd github.com/containerd/containerd/v2 v2.2.9 1294c24a7da8e5a793ed378161673abe94118892\n",
			expected: 2,
		},
		{
			name:     "v1 release build",
			output:   "containerd github.com/containerd/containerd v1.7.28 b98a3aace656320842a23f4a392a33f46af97866\n",
			expected: 1,
		},
		{
			name:     "distro build without v prefix or revision",
			output:   "containerd github.com/containerd/containerd/v2 2.2.1-0ubuntu1~24.04.1 \n",
			expected: 2,
		},
		{
			name:      "too few fields",
			output:    "containerd\n",
			expectErr: true,
		},
		{
			name:      "version is not a number",
			output:    "containerd github.com/containerd/containerd/v2 unknown abc\n",
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			major, err := u.ContainerdMajorVersion(tc.output)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(major).To(Equal(tc.expected))
		})
	}
}

func TestConsoleMarker(t *testing.T) {
	const booted = "[   14.302118] cloud-init[612]: flintlock-e2e boot ok ns0/mvm0 uptime=14.30"

	tt := []struct {
		name      string
		console   *string
		expected  string
		expectErr bool
	}{
		{
			name: "guest which has booted",
			console: ptr.String("[    0.000000] Linux version 5.12.0\n" +
				"[    1.204911] EXT4-fs (vda): mounted filesystem\n" +
				booted + "\n" +
				"mvm0 login: "),
			expected: booted,
		},
		{
			name:     "console with carriage returns",
			console:  ptr.String("[    0.000000] Linux version 5.12.0\r\n" + booted + "\r\n"),
			expected: booted,
		},
		{
			name:     "uptime without a fraction",
			console:  ptr.String("flintlock-e2e boot ok ns0/mvm0 uptime=14\n"),
			expected: "flintlock-e2e boot ok ns0/mvm0 uptime=14",
		},
		{
			// A colour code can come after the uptime and before the marker.
			name:     "escape sequences next to the marker",
			console:  ptr.String("\x1b[32m" + booted + "\x1b[0m\n"),
			expected: "\x1b[32m" + booted + "\x1b[0m",
		},
		{
			name:      "no console file",
			expectErr: true,
		},
		{
			name:      "guest which has not booted yet",
			console:   ptr.String("[    0.000000] Linux version 5.12.0\n"),
			expectErr: true,
		},
		{
			// The user-data can be on the console without a guest that has booted,
			// cloud-init has not replaced $UPTIME in it.
			name:      "user-data which is printed as it is",
			console:   ptr.String("final_message: flintlock-e2e boot ok ns0/mvm0 uptime=$UPTIME\n"),
			expectErr: true,
		},
		{
			name:      "marker of another microvm",
			console:   ptr.String("flintlock-e2e boot ok ns0/mvm1 uptime=14.30\n"),
			expectErr: true,
		},
		{
			name:      "marker of a microvm with a longer name",
			console:   ptr.String("flintlock-e2e boot ok ns0/mvm01 uptime=14.30\n"),
			expectErr: true,
		},
		{
			name:      "marker of a microvm in a namespace with a longer name",
			console:   ptr.String("flintlock-e2e boot ok other-ns0/mvm0 uptime=14.30\n"),
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			dir := t.TempDir()
			if tc.console != nil {
				g.Expect(os.WriteFile(filepath.Join(dir, "cloudhypervisor.stdout"), []byte(*tc.console), 0o600)).To(Succeed())
			}
			// The console of another provider must not be read.
			g.Expect(os.WriteFile(filepath.Join(dir, "firecracker.stdout"), []byte(booted+"\n"), 0o600)).To(Succeed())

			line, err := u.ConsoleMarker(dir, u.CloudHypervisor(), "mvm0", "ns0")
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(line).To(Equal(tc.expected))
		})
	}
}

// The name of a microvm can have characters which mean something in a
// regular expression.
func TestConsoleMarkerNameIsNotAPattern(t *testing.T) {
	g := NewWithT(t)

	dir := t.TempDir()
	g.Expect(os.WriteFile(filepath.Join(dir, "firecracker.stdout"),
		[]byte("flintlock-e2e boot ok ns0/mvmX0 uptime=1.0\n"), 0o600)).To(Succeed())

	_, err := u.ConsoleMarker(dir, u.Firecracker(), "mvm.0", "ns0")
	g.Expect(err).To(HaveOccurred())
}

func TestVMMExecutable(t *testing.T) {
	g := NewWithT(t)

	testBinary, err := os.Executable()
	g.Expect(err).NotTo(HaveOccurred())

	testBinary, err = filepath.EvalSymlinks(testBinary)
	g.Expect(err).NotTo(HaveOccurred())

	g.Expect(u.VMMExecutable(os.Getpid())).To(Equal(testBinary))

	// Above the highest pid which the kernel can give to a process.
	_, err = u.VMMExecutable(1 << 23)
	g.Expect(err).To(HaveOccurred())
}

func TestVerifyVMM(t *testing.T) {
	testBinary, err := os.Executable()
	NewWithT(t).Expect(err).NotTo(HaveOccurred())

	otherBinary, err := exec.LookPath("sh")
	NewWithT(t).Expect(err).NotTo(HaveOccurred())

	stopped := exec.Command(otherBinary, "-c", "true")
	NewWithT(t).Expect(stopped.Run()).To(Succeed())

	tt := []struct {
		name      string
		binary    string
		pid       string
		expected  int
		expectErr bool
	}{
		{
			name:     "running process of the binary of the provider",
			binary:   testBinary,
			pid:      strconv.Itoa(os.Getpid()),
			expected: os.Getpid(),
		},
		{
			name:      "running process of another binary",
			binary:    otherBinary,
			pid:       strconv.Itoa(os.Getpid()),
			expectErr: true,
		},
		{
			name:      "process which has stopped",
			binary:    otherBinary,
			pid:       strconv.Itoa(stopped.Process.Pid),
			expectErr: true,
		},
		{
			name:      "binary which is not installed",
			binary:    "flintlock-e2e-no-such-vmm",
			pid:       strconv.Itoa(os.Getpid()),
			expectErr: true,
		},
		{
			name:      "empty pid file",
			binary:    testBinary,
			pid:       "",
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			provider := u.Provider{Name: "test", Binary: tc.binary, PidFile: "test.pid"}

			dir := t.TempDir()
			g.Expect(os.WriteFile(filepath.Join(dir, provider.PidFile), []byte(tc.pid), 0o600)).To(Succeed())

			pid, err := u.VerifyVMM(dir, provider)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(pid).To(Equal(tc.expected))
		})
	}
}

func TestTail(t *testing.T) {
	tt := []struct {
		name     string
		content  string
		lines    int
		expected []string
	}{
		{
			name:     "more lines than asked for",
			content:  "one\ntwo\nthree\nfour\n",
			lines:    2,
			expected: []string{"three", "four"},
		},
		{
			name:     "fewer lines than asked for",
			content:  "one\ntwo\n",
			lines:    5,
			expected: []string{"one", "two"},
		},
		{
			name:     "last line without a newline, and carriage returns",
			content:  "one\r\ntwo\r\nthree",
			lines:    2,
			expected: []string{"two", "three"},
		},
		{
			name:     "empty lines at the end",
			content:  "one\ntwo\n\n\n",
			lines:    1,
			expected: []string{"two"},
		},
		{
			name:     "no content",
			content:  "",
			lines:    3,
			expected: []string{},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			g.Expect(u.Tail([]byte(tc.content), tc.lines)).To(Equal(tc.expected))
		})
	}
}

func TestProviderFlags(t *testing.T) {
	g := NewWithT(t)

	testBinary, err := os.Executable()
	g.Expect(err).NotTo(HaveOccurred())

	testBinary, err = filepath.EvalSymlinks(testBinary)
	g.Expect(err).NotTo(HaveOccurred())

	shell, err := exec.LookPath("sh")
	g.Expect(err).NotTo(HaveOccurred())

	shell, err = filepath.EvalSymlinks(shell)
	g.Expect(err).NotTo(HaveOccurred())

	first := u.Provider{Name: "first", Binary: "sh", BinaryFlag: "--first-bin"}
	second := u.Provider{Name: "second", Binary: testBinary, BinaryFlag: "--second-bin"}
	missing := u.Provider{Name: "missing", Binary: "flintlock-e2e-no-such-vmm", BinaryFlag: "--missing-bin"}

	g.Expect(u.ProviderFlags([]u.Provider{first, second})).To(Equal([]string{
		"--default-provider", "first",
		"--first-bin", shell,
		"--second-bin", testBinary,
	}))

	g.Expect(u.ProviderFlags([]u.Provider{second})).To(Equal([]string{
		"--default-provider", "second",
		"--second-bin", testBinary,
	}))

	_, err = u.ProviderFlags([]u.Provider{first, missing})
	g.Expect(err).To(MatchError(ContainSubstring("missing")))

	_, err = u.ProviderFlags([]u.Provider{})
	g.Expect(err).To(HaveOccurred())
}

// The flags are parsed with the flags of flintlockd, so the test fails if
// flintlockd does not have one of them.
func TestProviderFlagsAreFlagsOfFlintlockd(t *testing.T) {
	g := NewWithT(t)

	testBinary, err := os.Executable()
	g.Expect(err).NotTo(HaveOccurred())

	testBinary, err = filepath.EvalSymlinks(testBinary)
	g.Expect(err).NotTo(HaveOccurred())

	shell, err := exec.LookPath("sh")
	g.Expect(err).NotTo(HaveOccurred())

	shell, err = filepath.EvalSymlinks(shell)
	g.Expect(err).NotTo(HaveOccurred())

	cloudHypervisor := u.CloudHypervisor()
	cloudHypervisor.Binary = testBinary

	firecracker := u.Firecracker()
	firecracker.Binary = "sh"

	args, err := u.ProviderFlags([]u.Provider{cloudHypervisor, firecracker})
	g.Expect(err).NotTo(HaveOccurred())

	cfg := &config.Config{}
	cmd := &cobra.Command{}
	flags.AddMicrovmProviderFlagsToCommand(cmd, cfg)

	g.Expect(cmd.Flags().Parse(args)).To(Succeed())
	g.Expect(cfg.DefaultVMProvider).To(Equal("cloudhypervisor"))
	g.Expect(cfg.CloudHypervisorBin).To(Equal(testBinary))
	g.Expect(cfg.FirecrackerBin).To(Equal(shell))
}

// The microvms of a provider are in namespaces of their own, so that a list
// of a namespace only has the microvms of one provider.
func TestLifecycleNamespaces(t *testing.T) {
	g := NewWithT(t)

	namespace, longNamespace := lifecycleNamespaces(u.Firecracker())
	g.Expect(namespace).To(Equal("firecracker-ns0"))
	g.Expect(longNamespace).To(Equal("ns-firecracker-ssssssssssssssssssssssssssss"))

	namespace, longNamespace = lifecycleNamespaces(u.CloudHypervisor())
	g.Expect(namespace).To(Equal("cloudhypervisor-ns0"))
	g.Expect(longNamespace).To(Equal("ns-cloudhypervisor-ssssssssssssssssssssssss"))

	// As long as the namespace was before it had the name of the provider.
	g.Expect(longNamespace).To(HaveLen(len("ns-") + 40))
}

func TestVMMErrorLine(t *testing.T) {
	const bootError = "Error booting VM: VmBoot(KernelMissingPvhHeader)"

	tt := []struct {
		name      string
		stderr    *string
		expected  string
		expectErr bool
	}{
		{
			name:     "VMM which could not boot the kernel",
			stderr:   ptr.String(bootError + "\n"),
			expected: bootError,
		},
		{
			name:     "error after other lines, the case of the text does not matter",
			stderr:   ptr.String("some warning\nerror booting vm: VmBoot(KernelMissingPVHHeader)\n"),
			expected: "error booting vm: VmBoot(KernelMissingPVHHeader)",
		},
		{
			name:      "no stderr file",
			expectErr: true,
		},
		{
			name:      "VMM which has not written an error",
			stderr:    ptr.String(""),
			expectErr: true,
		},
		{
			name:      "another error",
			stderr:    ptr.String("Error booting VM: VmBoot(DeviceManager(CreateVirtioNet))\n"),
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			dir := t.TempDir()
			if tc.stderr != nil {
				g.Expect(os.WriteFile(filepath.Join(dir, "cloudhypervisor.stderr"), []byte(*tc.stderr), 0o600)).To(Succeed())
			}
			// The stderr of another provider must not be read.
			g.Expect(os.WriteFile(filepath.Join(dir, "firecracker.stderr"), []byte(bootError+"\n"), 0o600)).To(Succeed())

			line, err := u.VMMErrorLine(dir, u.CloudHypervisor(), "error booting vm", "pvh")
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(line).To(Equal(tc.expected))
		})
	}
}

// A test which does not tear down its environment leaves containerd,
// flintlockd, the thinpool and the bridge behind. A test which comes after it
// must not do its own setup on top of them.
func TestE2ETestsSkipWhenTheEnvironmentIsLeftRunning(t *testing.T) {
	tt := []struct {
		name string
		test func(*testing.T)
	}{
		{name: "TestE2E", test: TestE2E},
		{name: "TestE2EPrivateRegistry", test: TestE2EPrivateRegistry},
		{name: "TestE2EPrivateRegistryNoCredentials", test: TestE2EPrivateRegistryNoCredentials},
		{name: "TestE2ECloudHypervisorKernelWithoutPVH", test: TestE2ECloudHypervisorKernelWithoutPVH},
		{name: "TestE2EGuestWithoutInit", test: TestE2EGuestWithoutInit},
		{name: "TestE2ECloudHypervisorVirtioFS", test: TestE2ECloudHypervisorVirtioFS},
		{name: "TestE2EFirecrackerSnapshotRestore", test: TestE2EFirecrackerSnapshotRestore},
		{name: "TestE2ECloudHypervisorSnapshotRestore", test: TestE2ECloudHypervisorSnapshotRestore},
	}

	leftRunning := environmentLeftRunning

	defer func() { environmentLeftRunning = leftRunning }()

	for _, tc := range tt {
		// A test which is not skipped sets this again.
		environmentLeftRunning = true
		skipped := false

		t.Run(tc.name, func(t *testing.T) {
			defer func() { skipped = t.Skipped() }()

			tc.test(t)
		})

		if !skipped {
			t.Errorf("%s was not skipped", tc.name)
		}
	}
}

// The text of the error is not the same in all of the versions of Cloud
// Hypervisor.
func TestMissingPVHErrorLine(t *testing.T) {
	tt := []struct {
		name      string
		stderr    string
		expected  string
		expectErr bool
	}{
		{
			name:     "Cloud Hypervisor up to v46",
			stderr:   "Error booting VM: VmBoot(KernelMissingPvhHeader)\n",
			expected: "Error booting VM: VmBoot(KernelMissingPvhHeader)",
		},
		{
			name:     "Cloud Hypervisor from v48, the reason is on a line of its own",
			stderr:   "Error booting VM\nKernel lacks PVH header\n",
			expected: "Kernel lacks PVH header",
		},
		{
			name:      "VMM which could not boot for another reason",
			stderr:    "Error booting VM: VmBoot(DeviceManager(CreateVirtioNet))\n",
			expectErr: true,
		},
		{
			name:      "VMM which has not written an error",
			stderr:    "",
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			dir := t.TempDir()
			g.Expect(os.WriteFile(filepath.Join(dir, "cloudhypervisor.stderr"), []byte(tc.stderr), 0o600)).To(Succeed())

			line, err := u.MissingPVHErrorLine(dir, u.CloudHypervisor())
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(line).To(Equal(tc.expected))
		})
	}
}

// fakeMicroVMClient answers the requests of the helpers without a flintlockd.
// A method which a test does not expect to be called is not implemented, and
// panics.
type fakeMicroVMClient struct {
	v1alpha1.MicroVMClient

	// deadlines has the time which was left of each of the requests, or zero
	// for a request without a deadline.
	deadlines []time.Duration
	// listed are the microvms which ListMicroVMs returns, one entry for each
	// of the calls. The last entry is used for the calls after it.
	listed    [][]string
	listErr   error
	listCalls int

	// deletable is a microvm which ListMicroVMs returns until DeleteMicroVM
	// was called deletesNeeded times. With 0 times it is always returned.
	deletable     string
	deletesNeeded int
	deleteErr     error
	deleteCalls   int
}

func (f *fakeMicroVMClient) request(ctx context.Context) {
	left := time.Duration(0)
	if deadline, ok := ctx.Deadline(); ok {
		left = time.Until(deadline)
	}

	f.deadlines = append(f.deadlines, left)
}

func (f *fakeMicroVMClient) CreateMicroVM(
	ctx context.Context, in *v1alpha1.CreateMicroVMRequest, _ ...grpc.CallOption,
) (*v1alpha1.CreateMicroVMResponse, error) {
	f.request(ctx)

	return &v1alpha1.CreateMicroVMResponse{Microvm: &types.MicroVM{Spec: in.Microvm}}, nil
}

func (f *fakeMicroVMClient) DeleteMicroVM(
	ctx context.Context, _ *v1alpha1.DeleteMicroVMRequest, _ ...grpc.CallOption,
) (*emptypb.Empty, error) {
	f.request(ctx)
	f.deleteCalls++

	if f.deleteErr != nil {
		return nil, f.deleteErr
	}

	return &emptypb.Empty{}, nil
}

func (f *fakeMicroVMClient) GetMicroVM(
	ctx context.Context, in *v1alpha1.GetMicroVMRequest, _ ...grpc.CallOption,
) (*v1alpha1.GetMicroVMResponse, error) {
	f.request(ctx)

	return &v1alpha1.GetMicroVMResponse{Microvm: &types.MicroVM{Spec: &types.MicroVMSpec{Uid: &in.Uid}}}, nil
}

func (f *fakeMicroVMClient) ListMicroVMs(
	ctx context.Context, _ *v1alpha1.ListMicroVMsRequest, _ ...grpc.CallOption,
) (*v1alpha1.ListMicroVMsResponse, error) {
	f.request(ctx)

	if f.listErr != nil {
		return nil, f.listErr
	}

	resp := &v1alpha1.ListMicroVMsResponse{}

	if f.deletable != "" && (f.deletesNeeded == 0 || f.deleteCalls < f.deletesNeeded) {
		resp.Microvm = append(resp.Microvm, &types.MicroVM{Spec: &types.MicroVMSpec{Uid: ptr.String(f.deletable)}})
	}

	if len(f.listed) == 0 {
		return resp, nil
	}

	call := min(f.listCalls, len(f.listed)-1)
	f.listCalls++

	for _, uid := range f.listed[call] {
		resp.Microvm = append(resp.Microvm, &types.MicroVM{Spec: &types.MicroVMSpec{Uid: ptr.String(uid)}})
	}

	return resp, nil
}

// A request without a deadline waits for as long as flintlockd does not
// answer, which is until the timeout of the whole test run.
func TestRequestsOfTheHelpersHaveADeadline(t *testing.T) {
	RegisterTestingT(t)

	tt := []struct {
		name    string
		request func(client v1alpha1.MicroVMClient)
	}{
		{
			name: "CreateMVM",
			request: func(client v1alpha1.MicroVMClient) {
				u.CreateMVM(client, u.Firecracker(), "mvm0", "ns0")
			},
		},
		{
			name: "CreateGuestAgentMVM",
			request: func(client v1alpha1.MicroVMClient) {
				u.CreateGuestAgentMVM(client, u.Firecracker(), "mvm0", "ns0")
			},
		},
		{
			name: "CreateMVMWithImages",
			request: func(client v1alpha1.MicroVMClient) {
				u.CreateMVMWithImages(client, u.Firecracker(), "mvm0", "ns0", "kernel:1", "root:1")
			},
		},
		{
			name: "DeleteMVM",
			request: func(client v1alpha1.MicroVMClient) {
				Expect(u.DeleteMVM(client, "uid0")).To(Succeed())
			},
		},
		{
			name: "GetMVM",
			request: func(client v1alpha1.MicroVMClient) {
				u.GetMVM(client, "uid0")
			},
		},
		{
			name: "ListMVMs",
			request: func(client v1alpha1.MicroVMClient) {
				u.ListMVMs(client, "ns0", nil)
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			client := &fakeMicroVMClient{}
			tc.request(client)

			Expect(client.deadlines).To(HaveLen(1))
			Expect(client.deadlines[0]).To(BeNumerically(">", 0), "the request has no deadline")
			Expect(client.deadlines[0]).To(BeNumerically("<=", 30*time.Second))
		})
	}
}

func TestWaitForDeleted(t *testing.T) {
	const (
		timeout = 200 * time.Millisecond
		polling = 10 * time.Millisecond
	)

	tt := []struct {
		name string
		// listed are the microvms in the list of the namespace, for each of the
		// calls.
		listed    [][]string
		listErr   error
		stateDir  bool
		expectErr string
		calls     int
	}{
		{
			name:   "microvm which is deleted after a while",
			listed: [][]string{{"uid0", "uid1"}, {"uid0", "uid1"}, {"uid1"}},
			calls:  3,
		},
		{
			name:   "microvm which is not in the list from the start",
			listed: [][]string{{"uid1"}},
			calls:  1,
		},
		{
			// The state directory does not show that the microvm is deleted, when
			// there never was one.
			name:      "microvm which stays in the list and never had a state directory",
			listed:    [][]string{{"uid0"}},
			expectErr: "is in the list of the namespace",
		},
		{
			name:      "microvm which is not in the list but has its state directory",
			listed:    [][]string{{"uid1"}},
			stateDir:  true,
			expectErr: "exists",
		},
		{
			name:      "flintlockd which does not answer",
			listErr:   errors.New("connection refused"),
			expectErr: "connection refused",
			calls:     1,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			stateDir := filepath.Join(t.TempDir(), "uid0")
			if tc.stateDir {
				g.Expect(os.Mkdir(stateDir, 0o700)).To(Succeed())
			}

			client := &fakeMicroVMClient{listed: tc.listed, listErr: tc.listErr}

			err := u.WaitForDeleted(client, "ns0", "uid0", stateDir, timeout, polling)
			if tc.expectErr != "" {
				g.Expect(err).To(MatchError(ContainSubstring(tc.expectErr)))
			} else {
				g.Expect(err).NotTo(HaveOccurred())
			}

			if tc.calls > 0 {
				g.Expect(client.deadlines).To(HaveLen(tc.calls))
			}
		})
	}
}

// The setup of the tests stops when the VMM of a provider cannot be used. The
// error has to say which provider and which binary it is.
func TestProviderBinaryVersion(t *testing.T) {
	dir := t.TempDir()

	script := func(name, content string) string {
		file := filepath.Join(dir, name)
		NewWithT(t).Expect(os.WriteFile(file, []byte("#!/bin/sh\n"+content+"\n"), 0o700)).To(Succeed())

		return file
	}

	working := script("working-vmm", `echo "Fake VMM v1.2.3"; echo "a second line"`)
	broken := script("broken-vmm", `echo "cannot start" >&2; exit 3`)

	t.Run("VMM which reports its version", func(t *testing.T) {
		g := NewWithT(t)

		binary, version, err := u.Provider{Name: "fake", Binary: working}.BinaryVersion()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(binary).To(Equal(working))
		g.Expect(version).To(Equal("Fake VMM v1.2.3"))
	})

	t.Run("VMM which fails", func(t *testing.T) {
		g := NewWithT(t)

		_, _, err := u.Provider{Name: "fake", Binary: broken}.BinaryVersion()
		g.Expect(err).To(MatchError(And(
			ContainSubstring("fake"),
			ContainSubstring(broken),
			ContainSubstring("exit status 3"),
		)))
	})

	t.Run("VMM which is not installed", func(t *testing.T) {
		g := NewWithT(t)

		_, _, err := u.Provider{Name: "fake", Binary: "flintlock-e2e-no-such-vmm"}.BinaryVersion()
		g.Expect(err).To(MatchError(And(
			ContainSubstring("fake"),
			ContainSubstring("flintlock-e2e-no-such-vmm"),
		)))
	})
}

// flintlockd can lose a delete which it gets while it creates the microvm
// (#1266).
func TestDeleteAndWait(t *testing.T) {
	const (
		timeout = 400 * time.Millisecond
		polling = 10 * time.Millisecond
		again   = 50 * time.Millisecond
	)

	tt := []struct {
		name string
		// deletesNeeded is how many times flintlockd has to be asked before it
		// deletes the microvm. With 0 it never does.
		deletesNeeded int
		deleteErr     error
		listErr       error
		expectErr     string
		expectDeletes int
	}{
		{
			name:          "microvm which is deleted when it is asked for",
			deletesNeeded: 1,
			expectDeletes: 1,
		},
		{
			name:          "delete which flintlockd has lost",
			deletesNeeded: 2,
			expectDeletes: 2,
		},
		{
			name:      "microvm which is never deleted",
			expectErr: "is in the list of the namespace",
		},
		{
			// The microvm stays in the list, the delete was not done.
			name:          "flintlockd which refuses the delete",
			deleteErr:     errors.New("permission denied"),
			expectErr:     "permission denied",
			expectDeletes: 1,
		},
		{
			name:          "flintlockd which does not answer",
			deletesNeeded: 1,
			listErr:       errors.New("connection refused"),
			expectErr:     "connection refused",
			expectDeletes: 1,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			client := &fakeMicroVMClient{
				deletable:     "uid0",
				deletesNeeded: tc.deletesNeeded,
				deleteErr:     tc.deleteErr,
				listErr:       tc.listErr,
			}
			stateDir := filepath.Join(t.TempDir(), "uid0")

			err := u.DeleteAndWait(client, "ns0", "uid0", stateDir, timeout, polling, again)
			if tc.expectErr != "" {
				g.Expect(err).To(MatchError(ContainSubstring(tc.expectErr)))
			} else {
				g.Expect(err).NotTo(HaveOccurred())
			}

			if tc.expectDeletes > 0 {
				g.Expect(client.deleteCalls).To(Equal(tc.expectDeletes))
			} else {
				g.Expect(client.deleteCalls).To(BeNumerically(">", 1), "the delete was not asked for again")
			}
		})
	}
}

// A microvm which was deleted between two requests is deleted, flintlockd
// then refuses the second delete because it does not know the microvm.
func TestDeleteAndWaitMicroVMWhichIsGone(t *testing.T) {
	g := NewWithT(t)

	client := &fakeMicroVMClient{deleteErr: errors.New("microvm spec uid0 not found")}
	stateDir := filepath.Join(t.TempDir(), "uid0")

	g.Expect(u.DeleteAndWait(client, "ns0", "uid0", stateDir,
		200*time.Millisecond, 10*time.Millisecond, 50*time.Millisecond)).To(Succeed())
}

func TestConsoleLine(t *testing.T) {
	const panicLine = "[    1.204911] Kernel panic - not syncing: No working init found.  " +
		"Try passing init= option to kernel."

	tt := []struct {
		name      string
		console   *string
		texts     []string
		expected  string
		expectErr bool
	}{
		{
			name:     "line with all of the texts, in any case",
			console:  ptr.String("[    0.000000] Linux version 5.12.0\r\n" + panicLine + "\r\n"),
			texts:    []string{"kernel panic", "INIT"},
			expected: panicLine,
		},
		{
			name:     "the first of the lines with the texts",
			console:  ptr.String("first Kernel panic: no init\nsecond Kernel panic: no init\n"),
			texts:    []string{"Kernel panic", "init"},
			expected: "first Kernel panic: no init",
		},
		{
			name:      "no console file",
			texts:     []string{"Kernel panic"},
			expectErr: true,
		},
		{
			name:      "texts which are on two lines",
			console:   ptr.String("[    1.0] Kernel panic - not syncing\n[    1.1] No working init found\n"),
			texts:     []string{"Kernel panic", "init"},
			expectErr: true,
		},
		{
			name:      "guest which has not got that far",
			console:   ptr.String("[    0.000000] Linux version 5.12.0\n"),
			texts:     []string{"Kernel panic", "init"},
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			dir := t.TempDir()
			if tc.console != nil {
				g.Expect(os.WriteFile(filepath.Join(dir, "cloudhypervisor.stdout"), []byte(*tc.console), 0o600)).To(Succeed())
			}
			// The console of another provider and the stderr must not be read.
			g.Expect(os.WriteFile(filepath.Join(dir, "firecracker.stdout"), []byte(panicLine+"\n"), 0o600)).To(Succeed())
			g.Expect(os.WriteFile(filepath.Join(dir, "cloudhypervisor.stderr"), []byte(panicLine+"\n"), 0o600)).To(Succeed())

			line, err := u.ConsoleLine(dir, u.CloudHypervisor(), tc.texts...)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(line).To(Equal(tc.expected))
		})
	}
}

func TestArtefactsPath(t *testing.T) {
	tt := []struct {
		name     string
		testName string
		stateDir string
		expected string
	}{
		{
			name:     "test",
			testName: "TestE2EPrivateRegistry",
			stateDir: "/var/lib/flintlock/vm/ns-private/mvm-private/01J8Z",
			expected: "/artefacts/TestE2EPrivateRegistry/ns-private/mvm-private/01J8Z",
		},
		{
			name:     "subtest",
			testName: "TestE2E/firecracker",
			stateDir: "/var/lib/flintlock/vm/firecracker-ns0/mvm0/01J8Z",
			expected: "/artefacts/TestE2E/firecracker/firecracker-ns0/mvm0/01J8Z",
		},
		{
			name:     "state directory which ends with a separator",
			testName: "TestE2E/firecracker",
			stateDir: "/var/lib/flintlock/vm/firecracker-ns0/mvm0/01J8Z/",
			expected: "/artefacts/TestE2E/firecracker/firecracker-ns0/mvm0/01J8Z",
		},
		{
			name:     "state directory which is not as deep as the one of a microvm",
			testName: "TestE2E/firecracker",
			stateDir: "/mvm0/01J8Z",
			expected: "/artefacts/TestE2E/firecracker/mvm0/01J8Z",
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			g.Expect(u.ArtefactsPath("/artefacts", tc.testName, tc.stateDir)).To(Equal(tc.expected))
		})
	}
}

func TestSaveStateFiles(t *testing.T) {
	g := NewWithT(t)

	stateDir := t.TempDir()
	artefactsDir := t.TempDir()
	destDir := filepath.Join(artefactsDir, "TestE2E", "firecracker", "ns0", "mvm0", "01J8Z")

	files := map[string]string{
		// A file is saved whatever its name is.
		".hidden.log":        "hidden\n",
		"firecracker.cfg":    `{"boot-source":{}}`,
		"firecracker.log":    "the log\n",
		"firecracker.stderr": "",
		"firecracker.stdout": "the console\n",
	}
	for name, content := range files {
		// The copies must be readable by a user who cannot read the files.
		g.Expect(os.WriteFile(filepath.Join(stateDir, name), []byte(content), 0o600)).To(Succeed())
	}

	// What is not a file with text is not saved.
	g.Expect(os.WriteFile(filepath.Join(stateDir, "cloud-init.img"), []byte("disk"), 0o600)).To(Succeed())
	g.Expect(os.Mkdir(filepath.Join(stateDir, "directory"), 0o700)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(stateDir, "directory", "nested.log"), []byte("nested"), 0o600)).To(Succeed())
	g.Expect(os.Symlink(filepath.Join(stateDir, "firecracker.log"), filepath.Join(stateDir, "link.log"))).To(Succeed())

	listener, err := net.Listen("unix", filepath.Join(stateDir, "firecracker.sock"))
	g.Expect(err).NotTo(HaveOccurred())

	defer listener.Close()

	saved, skipped, err := u.SaveStateFiles(stateDir, destDir)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(saved).To(Equal([]string{
		".hidden.log", "firecracker.cfg", "firecracker.log", "firecracker.stderr", "firecracker.stdout",
	}))
	g.Expect(skipped).To(Equal([]string{"cloud-init.img", "directory", "firecracker.sock", "link.log"}))

	entries, err := os.ReadDir(destDir)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(entries).To(HaveLen(len(files)))

	for name, content := range files {
		copied := filepath.Join(destDir, name)

		g.Expect(os.ReadFile(copied)).To(Equal([]byte(content)), name)

		info, err := os.Stat(copied)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o644)), name)
	}

	// The directories above the files have to be readable as well.
	for dir := destDir; dir != artefactsDir; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o755)), dir)
	}

	// A test which fails after it has saved the files saves them again. The
	// console has more lines by then, and can have fewer if the VMM was started
	// again.
	g.Expect(os.WriteFile(filepath.Join(stateDir, "firecracker.stdout"), []byte("other\n"), 0o600)).To(Succeed())
	g.Expect(os.Remove(filepath.Join(stateDir, "firecracker.cfg"))).To(Succeed())

	saved, _, err = u.SaveStateFiles(stateDir, destDir)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(saved).To(Equal([]string{".hidden.log", "firecracker.log", "firecracker.stderr", "firecracker.stdout"}))
	g.Expect(os.ReadFile(filepath.Join(destDir, "firecracker.stdout"))).To(Equal([]byte("other\n")))
	g.Expect(os.ReadFile(filepath.Join(destDir, "firecracker.cfg"))).To(Equal([]byte(files["firecracker.cfg"])))
}

func TestSaveStateFilesWithoutFiles(t *testing.T) {
	tt := []struct {
		name     string
		stateDir func(g Gomega, dir string) string
	}{
		{
			// flintlockd has not started to create the microvm, or has deleted it.
			name: "no state directory",
			stateDir: func(_ Gomega, dir string) string {
				return filepath.Join(dir, "missing")
			},
		},
		{
			name: "state directory without files",
			stateDir: func(_ Gomega, dir string) string {
				return dir
			},
		},
		{
			name: "state directory with a disk image only",
			stateDir: func(g Gomega, dir string) string {
				g.Expect(os.WriteFile(filepath.Join(dir, "cloud-init.img"), []byte("disk"), 0o600)).To(Succeed())

				return dir
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			destDir := filepath.Join(t.TempDir(), "saved")

			saved, _, err := u.SaveStateFiles(tc.stateDir(g, t.TempDir()), destDir)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(saved).To(BeEmpty())

			// There is no directory in the artefact for a microvm without files.
			g.Expect(destDir).NotTo(BeADirectory())
		})
	}
}

func TestSaveStateFilesReportsWhatItCannotSave(t *testing.T) {
	g := NewWithT(t)

	stateDir := t.TempDir()
	g.Expect(os.WriteFile(filepath.Join(stateDir, "firecracker.log"), []byte("the log\n"), 0o600)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(stateDir, "firecracker.stdout"), []byte("the console\n"), 0o600)).To(Succeed())

	// The file with the name of the directory is in the way.
	inTheWay := filepath.Join(t.TempDir(), "saved")
	g.Expect(os.WriteFile(inTheWay, []byte("file"), 0o600)).To(Succeed())

	saved, _, err := u.SaveStateFiles(stateDir, inTheWay)
	g.Expect(err).To(HaveOccurred())
	g.Expect(saved).To(BeEmpty())

	// One file which cannot be saved does not stop the others.
	destDir := filepath.Join(t.TempDir(), "saved")
	g.Expect(os.MkdirAll(filepath.Join(destDir, "firecracker.log"), 0o700)).To(Succeed())

	saved, _, err = u.SaveStateFiles(stateDir, destDir)
	g.Expect(err).To(MatchError(ContainSubstring("firecracker.log")))
	g.Expect(saved).To(Equal([]string{"firecracker.stdout"}))
	g.Expect(os.ReadFile(filepath.Join(destDir, "firecracker.stdout"))).To(Equal([]byte("the console\n")))
}

func TestMicroVMMetadataRunCommands(t *testing.T) {
	g := NewWithT(t)

	metadata, err := u.MicroVMMetadata("mvm0", "ns0", "echo one", "echo two")
	g.Expect(err).NotTo(HaveOccurred())

	userData, err := base64.StdEncoding.DecodeString(metadata["user-data"])
	g.Expect(err).NotTo(HaveOccurred())

	cloudConfig := map[string]any{}
	g.Expect(yaml.Unmarshal(userData, &cloudConfig)).To(Succeed())
	g.Expect(cloudConfig).To(HaveKeyWithValue("runcmd", []any{"echo one", "echo two"}))
	g.Expect(cloudConfig).To(HaveKeyWithValue("hostname", "mvm0"))
}

func TestNewVirtioFSMicroVMSpec(t *testing.T) {
	g := NewWithT(t)

	provider := u.CloudHypervisor()

	spec, err := u.NewVirtioFSMicroVMSpec(provider, "mvm0", "ns0", "/srv/share", "/mnt/share")
	g.Expect(err).NotTo(HaveOccurred())

	// The spec is the one of the other test microvms, with the volume added.
	g.Expect(spec.Id).To(Equal("mvm0"))
	g.Expect(spec.Namespace).To(Equal("ns0"))
	g.Expect(spec.Provider).To(HaveValue(Equal(provider.Name)))
	g.Expect(spec.Kernel.Image).To(Equal(provider.KernelImage))
	g.Expect(spec.RootVolume.Source.ContainerSource).To(HaveValue(Equal(u.DefaultRootImage)))

	g.Expect(spec.AdditionalVolumes).To(HaveLen(1))
	volume := spec.AdditionalVolumes[0]
	g.Expect(volume.Id).To(Equal(u.VirtioFSVolumeID))
	g.Expect(volume.IsReadOnly).To(BeFalse())
	g.Expect(volume.Source.VirtiofsSource).To(HaveValue(Equal("/srv/share")))
	g.Expect(volume.Source.ContainerSource).To(BeNil())
	g.Expect(volume.MountPoint).To(HaveValue(Equal("/mnt/share")))

	// The guest writes the marker of the microvm into the share, in the file
	// which ShareMarker reads on the host.
	userData, err := base64.StdEncoding.DecodeString(spec.Metadata["user-data"])
	g.Expect(err).NotTo(HaveOccurred())

	cloudConfig := map[string]any{}
	g.Expect(yaml.Unmarshal(userData, &cloudConfig)).To(Succeed())
	g.Expect(cloudConfig).To(HaveKey("runcmd"))
	g.Expect(cloudConfig["runcmd"]).To(ContainElement(SatisfyAll(
		ContainSubstring("/mnt/share/"+u.ShareMarkerFile),
		ContainSubstring("flintlock-e2e share ok ns0/mvm0"),
	)))
	g.Expect(cloudConfig).To(HaveKeyWithValue("final_message", "flintlock-e2e boot ok ns0/mvm0 uptime=$UPTIME"))
}

func TestShareMarker(t *testing.T) {
	tt := []struct {
		name      string
		content   *string
		expectErr bool
	}{
		{
			name:    "marker of the microvm",
			content: ptr.String("flintlock-e2e share ok ns0/mvm0\n"),
		},
		{
			name:      "no file",
			expectErr: true,
		},
		{
			name:      "empty file",
			content:   ptr.String(""),
			expectErr: true,
		},
		{
			name:      "marker of another microvm",
			content:   ptr.String("flintlock-e2e share ok ns0/mvm1\n"),
			expectErr: true,
		},
		{
			name:      "something else",
			content:   ptr.String("hello\n"),
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			share := t.TempDir()
			if tc.content != nil {
				g.Expect(os.WriteFile(filepath.Join(share, u.ShareMarkerFile), []byte(*tc.content), 0o600)).To(Succeed())
			}

			content, err := u.ShareMarker(share, "mvm0", "ns0")
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(content).To(Equal(u.ShareMarkerContent("ns0", "mvm0")))
			g.Expect(content).To(Equal(*tc.content))
		})
	}
}

func TestVerifyVirtioFSD(t *testing.T) {
	testBinary, err := os.Executable()
	NewWithT(t).Expect(err).NotTo(HaveOccurred())

	otherBinary, err := exec.LookPath("sh")
	NewWithT(t).Expect(err).NotTo(HaveOccurred())

	tt := []struct {
		name      string
		binary    string
		pid       *string
		expected  int
		expectErr bool
	}{
		{
			name:     "running process of the binary",
			binary:   testBinary,
			pid:      ptr.String(strconv.Itoa(os.Getpid())),
			expected: os.Getpid(),
		},
		{
			name:      "running process of another binary",
			binary:    otherBinary,
			pid:       ptr.String(strconv.Itoa(os.Getpid())),
			expectErr: true,
		},
		{
			name:      "binary which is not installed",
			binary:    "/usr/libexec/flintlock-e2e-no-such-virtiofsd",
			pid:       ptr.String(strconv.Itoa(os.Getpid())),
			expectErr: true,
		},
		{
			name:      "no pid file",
			binary:    testBinary,
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			dir := t.TempDir()
			if tc.pid != nil {
				g.Expect(os.WriteFile(filepath.Join(dir, u.VirtioFSDPidFile), []byte(*tc.pid), 0o600)).To(Succeed())
			}

			pid, err := u.VerifyVirtioFSD(dir, tc.binary)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(pid).To(Equal(tc.expected))
		})
	}
}

func TestParseOverlayContract(t *testing.T) {
	const contract = "flintlock-overlay-init: contract=1 base=/dev/vda base_fs=erofs " +
		"rw=/dev/vdb rw_fs=ext4 init=/sbin/init"

	tt := []struct {
		name      string
		line      string
		expected  u.OverlayContract
		expectErr bool
	}{
		{
			name: "line of the init",
			line: contract,
			expected: u.OverlayContract{
				Line:     contract,
				Contract: "1",
				Base:     "/dev/vda",
				BaseFS:   "erofs",
				RW:       "/dev/vdb",
				RWFS:     "ext4",
				Init:     "/sbin/init",
			},
		},
		{
			name: "line with what the kernel put before it",
			line: "[    1.204911] " + contract + "\r",
			expected: u.OverlayContract{
				Line:     "[    1.204911] " + contract,
				Contract: "1",
				Base:     "/dev/vda",
				BaseFS:   "erofs",
				RW:       "/dev/vdb",
				RWFS:     "ext4",
				Init:     "/sbin/init",
			},
		},
		{
			name:      "line of the init which is an error",
			line:      "flintlock-overlay-init: error: waiting for /dev/vda: timeout",
			expectErr: true,
		},
		{
			name:      "line which is not of the init",
			line:      "[    1.204911] EXT4-fs (vdb): mounted filesystem",
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			parsed, err := u.ParseOverlayContract(tc.line)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(parsed).To(Equal(tc.expected))
		})
	}
}

func TestOverlayContractIsOverlay(t *testing.T) {
	tt := []struct {
		name      string
		contract  u.OverlayContract
		expectErr bool
	}{
		{
			name:     "EROFS base and ext4 writable disk",
			contract: u.OverlayContract{Contract: "1", Base: "/dev/vda", BaseFS: "erofs", RW: "/dev/vdb", RWFS: "ext4"},
		},
		{
			name:      "base which is not EROFS",
			contract:  u.OverlayContract{Contract: "1", Base: "/dev/vda", BaseFS: "ext4", RW: "/dev/vdb", RWFS: "ext4"},
			expectErr: true,
		},
		{
			name:      "writable disk which is not ext4",
			contract:  u.OverlayContract{Contract: "1", Base: "/dev/vda", BaseFS: "erofs", RW: "/dev/vdb", RWFS: "xfs"},
			expectErr: true,
		},
		{
			name:      "one device for both",
			contract:  u.OverlayContract{Contract: "1", Base: "/dev/vda", BaseFS: "erofs", RW: "/dev/vda", RWFS: "ext4"},
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			err := tc.contract.IsOverlay()
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
		})
	}
}

func TestConsoleOverlayContract(t *testing.T) {
	g := NewWithT(t)

	const contract = "flintlock-overlay-init: contract=1 base=/dev/vda base_fs=erofs " +
		"rw=/dev/vdb rw_fs=ext4 init=/sbin/init"

	dir := t.TempDir()
	console := "[    0.000000] Linux version 6.1.0\r\n" +
		"[    1.204911] " + contract + "\r\n" +
		"[    2.000000] EXT4-fs (vdb): mounted filesystem\r\n"
	g.Expect(os.WriteFile(filepath.Join(dir, "firecracker.stdout"), []byte(console), 0o600)).To(Succeed())

	parsed, err := u.ConsoleOverlayContract(dir, u.Firecracker())
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(parsed.Line).To(Equal("[    1.204911] " + contract))
	g.Expect(parsed.BaseFS).To(Equal("erofs"))
	g.Expect(parsed.RWFS).To(Equal("ext4"))

	_, err = u.ConsoleOverlayContract(dir, u.CloudHypervisor())
	g.Expect(err).To(HaveOccurred(), "the console of another provider")
}

// The kernels of the overlay boot test are pinned to the builds which have
// EROFS. Each of them is the kernel of a provider which the tests know, and
// a subtest has a name and a namespace of its own.
func TestOverlayKernels(t *testing.T) {
	g := NewWithT(t)

	kernels := u.OverlayKernels()
	g.Expect(kernels).To(HaveLen(3))

	names := []string{}
	namespaces := []string{}

	for _, kernel := range kernels {
		g.Expect(kernel.Version).NotTo(BeEmpty())
		// A moving tag, such as 5.10, is not a build with EROFS for ever.
		g.Expect(kernel.Provider.KernelImage).To(MatchRegexp(`:`+regexp.QuoteMeta(kernel.Version)+`-[0-9]{8}-[0-9]{4}$`),
			"the kernel %s of %s is not a pinned build", kernel.Provider.KernelImage, kernel.Name())
		g.Expect(kernel.Provider.KernelFilename).NotTo(BeEmpty())
		g.Expect(kernel.Provider.ConsoleFile).NotTo(BeEmpty())

		names = append(names, kernel.Name())
		namespaces = append(namespaces, kernel.Namespace())
	}

	g.Expect(names).To(ConsistOf("firecracker-5.10", "firecracker-6.1", "cloudhypervisor-6.2"))
	g.Expect(namespaces).To(ConsistOf(
		"firecracker-overlay-5-10", "firecracker-overlay-6-1", "cloudhypervisor-overlay-6-2"))
}

func TestOverlayPaths(t *testing.T) {
	g := NewWithT(t)

	volumes := u.OverlayVolumesOf("/var/lib/flintlock/vm/ns0/mvm0/uid0")
	g.Expect(volumes.BaseLink).To(Equal("/var/lib/flintlock/vm/ns0/mvm0/uid0/volumes/root.base"))
	g.Expect(volumes.RWDisk).To(Equal("/var/lib/flintlock/vm/ns0/mvm0/uid0/volumes/root.rw"))

	g.Expect(u.OverlayTemplatePath("/var/lib/flintlock", 2048)).To(Equal("/var/lib/flintlock/templates/rw-2048.img"))
}

func TestOverlayBaseDigest(t *testing.T) {
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	tt := []struct {
		name      string
		path      string
		expected  string
		expectErr bool
	}{
		{
			name:     "sha256 with the extension",
			path:     "/var/lib/flintlock/bases/" + digest + ".img",
			expected: digest,
		},
		{
			name:      "no extension",
			path:      "/var/lib/flintlock/bases/" + digest,
			expectErr: true,
		},
		{
			name:      "too short",
			path:      "/var/lib/flintlock/bases/0123456789abcdef.img",
			expectErr: true,
		},
		{
			name:      "not hex",
			path:      "/var/lib/flintlock/bases/" + strings.Repeat("z", 64) + ".img",
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			digest, err := u.OverlayBaseDigest(tc.path)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(digest).To(Equal(tc.expected))
		})
	}
}

// writeOverlayBase writes a base with the layout of the state root, and
// returns the state root and the link to the base of a microvm.
func writeOverlayBase(g Gomega, mode os.FileMode) (string, string) {
	const content = "the base"

	stateRoot, err := os.MkdirTemp("", "e2e-state-root-")
	g.Expect(err).NotTo(HaveOccurred())

	sum := sha256.Sum256([]byte(content))
	basePath := filepath.Join(stateRoot, "bases", hex.EncodeToString(sum[:])+".img")
	g.Expect(os.MkdirAll(filepath.Dir(basePath), 0o755)).To(Succeed())
	g.Expect(os.WriteFile(basePath, []byte(content), mode)).To(Succeed())

	volumesDir := filepath.Join(stateRoot, "vm", "ns0", "mvm0", "uid0", "volumes")
	g.Expect(os.MkdirAll(volumesDir, 0o755)).To(Succeed())

	baseLink := filepath.Join(volumesDir, "root.base")
	g.Expect(os.Symlink("../../../../../bases/"+filepath.Base(basePath), baseLink)).To(Succeed())

	return stateRoot, baseLink
}

func TestVerifyOverlayBase(t *testing.T) {
	g := NewWithT(t)

	stateRoot, baseLink := writeOverlayBase(g, 0o400)
	t.Cleanup(func() { _ = os.RemoveAll(stateRoot) })

	base, err := u.VerifyOverlayBase(stateRoot, baseLink)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(base.Path).To(Equal(filepath.Join(stateRoot, "bases", base.Digest+".img")))
	g.Expect(base.ModTime).NotTo(BeZero())

	g.Expect(base.Verify()).To(Succeed(), "the base has not changed")

	// A link to the base of a second microvm resolves to the same file.
	otherLink := filepath.Join(stateRoot, "root.base")
	g.Expect(os.Symlink(base.Path, otherLink)).To(Succeed())

	same, err := u.SameInode(baseLink, otherLink)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(same).To(BeTrue())

	// The content of the base cannot change without a change to its sha256.
	// The file is made writable to change it, so the check of the mode is
	// what fails.
	g.Expect(os.Chmod(base.Path, 0o600)).To(Succeed())
	g.Expect(base.Verify()).To(MatchError(ContainSubstring("mode")))

	// A base which is written to has a new modification time.
	g.Expect(os.Chmod(base.Path, 0o400)).To(Succeed())
	g.Expect(os.Chtimes(base.Path, base.ModTime.Add(time.Second), base.ModTime.Add(time.Second))).To(Succeed())
	g.Expect(base.Verify()).To(MatchError(ContainSubstring("modified")))
}

func TestVerifyOverlayBaseRejects(t *testing.T) {
	tt := []struct {
		name  string
		setup func(g Gomega) (string, string)
	}{
		{
			name: "base which is writable",
			setup: func(g Gomega) (string, string) {
				return writeOverlayBase(g, 0o600)
			},
		},
		{
			name: "base whose sha256 is not its name",
			setup: func(g Gomega) (string, string) {
				stateRoot, baseLink := writeOverlayBase(g, 0o400)

				basePath, err := filepath.EvalSymlinks(baseLink)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(os.Chmod(basePath, 0o600)).To(Succeed())
				g.Expect(os.WriteFile(basePath, []byte("another base"), 0o400)).To(Succeed())
				g.Expect(os.Chmod(basePath, 0o400)).To(Succeed())

				return stateRoot, baseLink
			},
		},
		{
			name: "link which is a file",
			setup: func(g Gomega) (string, string) {
				stateRoot, baseLink := writeOverlayBase(g, 0o400)
				g.Expect(os.Remove(baseLink)).To(Succeed())
				g.Expect(os.WriteFile(baseLink, []byte("the base"), 0o400)).To(Succeed())

				return stateRoot, baseLink
			},
		},
		{
			name: "link to a file outside of the bases directory",
			setup: func(g Gomega) (string, string) {
				stateRoot, baseLink := writeOverlayBase(g, 0o400)

				basePath, err := filepath.EvalSymlinks(baseLink)
				g.Expect(err).NotTo(HaveOccurred())

				elsewhere := filepath.Join(stateRoot, filepath.Base(basePath))
				g.Expect(os.Rename(basePath, elsewhere)).To(Succeed())
				g.Expect(os.Remove(baseLink)).To(Succeed())
				g.Expect(os.Symlink(elsewhere, baseLink)).To(Succeed())

				return stateRoot, baseLink
			},
		},
		{
			name: "no link",
			setup: func(g Gomega) (string, string) {
				stateRoot, baseLink := writeOverlayBase(g, 0o400)
				g.Expect(os.Remove(baseLink)).To(Succeed())

				return stateRoot, baseLink
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			stateRoot, baseLink := tc.setup(g)
			t.Cleanup(func() { _ = os.RemoveAll(stateRoot) })

			_, err := u.VerifyOverlayBase(stateRoot, baseLink)
			g.Expect(err).To(HaveOccurred())
		})
	}
}

func TestAllocatedBlocks(t *testing.T) {
	g := NewWithT(t)

	dir := t.TempDir()
	sparse := filepath.Join(dir, "sparse")
	written := filepath.Join(dir, "written")

	g.Expect(os.WriteFile(sparse, nil, 0o600)).To(Succeed())
	g.Expect(os.Truncate(sparse, 1<<20)).To(Succeed())
	g.Expect(os.WriteFile(written, make([]byte, 1<<20), 0o600)).To(Succeed())

	sparseBlocks, err := u.AllocatedBlocks(sparse)
	g.Expect(err).NotTo(HaveOccurred())

	writtenBlocks, err := u.AllocatedBlocks(written)
	g.Expect(err).NotTo(HaveOccurred())

	g.Expect(writtenBlocks).To(BeNumerically(">", sparseBlocks))

	_, err = u.AllocatedBlocks(filepath.Join(dir, "missing"))
	g.Expect(err).To(HaveOccurred())

	g.Expect(u.FormatBlocks(16)).To(Equal("16 blocks (8192 bytes)"))
}

func TestGone(t *testing.T) {
	g := NewWithT(t)

	dir := t.TempDir()
	file := filepath.Join(dir, "root.rw")
	link := filepath.Join(dir, "root.base")

	g.Expect(os.WriteFile(file, []byte("disk"), 0o600)).To(Succeed())
	g.Expect(os.Symlink(filepath.Join(dir, "missing"), link)).To(Succeed())

	g.Expect(u.Gone(file)).NotTo(Succeed())
	g.Expect(u.Gone(link)).NotTo(Succeed(), "a link which points to nothing is still there")
	g.Expect(u.Gone(filepath.Join(dir, "missing"))).To(Succeed())
}

// The flags are parsed with the flags of flintlockd, so the test fails if
// flintlockd does not have the flag for the initrd image.
func TestOverlayFlagsAreFlagsOfFlintlockd(t *testing.T) {
	g := NewWithT(t)

	g.Expect(u.OverlayFlags("")).To(BeEmpty())

	args := u.OverlayFlags("127.0.0.1:5000/flintlock-overlay-init:e2e")
	g.Expect(args).To(Equal([]string{"--overlay-initrd-image", "127.0.0.1:5000/flintlock-overlay-init:e2e"}))

	cfg := &config.Config{}
	cmd := &cobra.Command{}
	flags.AddOverlayFlagsToCommand(cmd, cfg)

	g.Expect(cmd.Flags().Parse(args)).To(Succeed())
	g.Expect(cfg.OverlayInitrdImage).To(Equal("127.0.0.1:5000/flintlock-overlay-init:e2e"))
}

func TestParseDebugfsListing(t *testing.T) {
	g := NewWithT(t)

	const listing = `     12   40755 (2)      0      0    4096 14-Oct-2026 10:00 .
      2   40755 (2)      0      0    4096 14-Oct-2026 10:00 ..
     13   40755 (2)      0      0    4096 14-Oct-2026 10:00 etc
     14   40755 (2)      0      0    4096 14-Oct-2026 10:00 var
     15   41777 (2)      0      0    4096 14-Oct-2026 10:01 tmp
     16  100644 (1)   1000   1000      12 14-Oct-2026 10:01 a name with spaces
`

	g.Expect(u.ParseDebugfsListing(listing)).To(Equal([]string{"etc", "var", "tmp", "a name with spaces"}))
	g.Expect(u.ParseDebugfsListing("")).To(BeEmpty())
	g.Expect(u.ParseDebugfsListing("/upper: File not found by ext2_lookup\n")).To(BeEmpty())
}

// A clone needs a filesystem with reflinks, which the host of the harness
// tests may not have. The errors are what is checked.
func TestCloneFileErrors(t *testing.T) {
	g := NewWithT(t)

	dir := t.TempDir()

	g.Expect(u.CloneFile(filepath.Join(dir, "missing"), filepath.Join(dir, "clone"))).NotTo(Succeed())
	g.Expect(filepath.Join(dir, "clone")).NotTo(BeAnExistingFile())

	g.Expect(os.WriteFile(filepath.Join(dir, "source"), []byte("template"), 0o600)).To(Succeed())
	g.Expect(u.CloneFile(filepath.Join(dir, "source"), filepath.Join(dir, "no", "such", "dir"))).NotTo(Succeed())
}

func TestNewGuestAgentMicroVMSpecUsesTheGuestAgentImage(t *testing.T) {
	for _, provider := range u.KnownProviders() {
		t.Run(provider.Name, func(t *testing.T) {
			g := NewWithT(t)

			spec, err := u.NewGuestAgentMicroVMSpec(provider, "mvm0", "ns0")
			g.Expect(err).NotTo(HaveOccurred())

			g.Expect(spec.AllowGuestAgent).To(BeTrue())
			g.Expect(spec.RootVolume.Source.ContainerSource).To(HaveValue(Equal(u.GuestAgentRootImage)))
			g.Expect(u.GuestAgentRootImage).To(Equal("ghcr.io/liquidmetal-dev/ubuntu:24.04"))
		})
	}
}

func runCommandsOfSpec(g Gomega, spec *types.MicroVMSpec) []string {
	userData, err := base64.StdEncoding.DecodeString(spec.Metadata["user-data"])
	g.Expect(err).NotTo(HaveOccurred())

	cloudConfig := struct {
		RunCommands []string `yaml:"runcmd"`
	}{}
	g.Expect(yaml.Unmarshal(userData, &cloudConfig)).To(Succeed())

	return cloudConfig.RunCommands
}

func TestNewMicroVMSpecChecksVendorDataForMetadataService(t *testing.T) {
	g := NewWithT(t)

	spec, err := u.NewMicroVMSpec(u.Firecracker(), "mvm0", "ns0")
	g.Expect(err).NotTo(HaveOccurred())

	commands := runCommandsOfSpec(g, spec)
	g.Expect(commands).To(HaveLen(1))
	g.Expect(commands[0]).To(ContainSubstring(u.VendorDataTriesMarker))

	spec, err = u.NewMicroVMSpec(u.CloudHypervisor(), "mvm0", "ns0")
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(runCommandsOfSpec(g, spec)).To(BeEmpty())
}

func TestReadsMetadataService(t *testing.T) {
	g := NewWithT(t)

	g.Expect(u.Firecracker().ReadsMetadataService).To(BeTrue())
	g.Expect(u.CloudHypervisor().ReadsMetadataService).To(BeFalse())
}

func TestVendorDataTries(t *testing.T) {
	tt := []struct {
		name      string
		console   *string
		tries     int
		ok        int
		expectErr bool
	}{
		{
			name:    "every try succeeded",
			console: ptr.String("[    0.000000] Linux version 6.1\r\nflintlock-e2e vendor-data tries=1 ok=1\r\n"),
			tries:   1,
			ok:      1,
		},
		{
			name:    "tries failed",
			console: ptr.String("flintlock-e2e vendor-data tries=11 ok=0\n"),
			tries:   11,
			ok:      0,
		},
		{
			name:      "no line",
			console:   ptr.String("[    0.000000] Linux version 6.1\n"),
			expectErr: true,
		},
		{
			name:      "no console",
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			provider := u.Firecracker()
			stateDir := t.TempDir()

			if tc.console != nil {
				g.Expect(os.WriteFile(filepath.Join(stateDir, provider.ConsoleFile), []byte(*tc.console), 0o600)).To(Succeed())
			}

			tries, ok, err := u.VendorDataTries(stateDir, provider)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(tries).To(Equal(tc.tries))
			g.Expect(ok).To(Equal(tc.ok))
		})
	}
}

func TestCondition(t *testing.T) {
	g := NewWithT(t)

	status := &types.MicroVMStatus{
		Conditions: []*types.MicroVMCondition{
			{Type: "VMMRunning", Status: types.MicroVMCondition_TRUE},
			{Type: "GuestAgentReady", Status: types.MicroVMCondition_FALSE},
		},
	}

	g.Expect(u.Condition(status, "GuestAgentReady")).To(HaveField("Status", types.MicroVMCondition_FALSE))
	g.Expect(u.Condition(status, "Other")).To(BeNil())
	g.Expect(u.Condition(nil, "VMMRunning")).To(BeNil())
}

func TestVendorDataTriesCommandRuns(t *testing.T) {
	g := NewWithT(t)

	provider := u.Firecracker()
	spec, err := u.NewMicroVMSpec(provider, "mvm0", "ns0")
	g.Expect(err).NotTo(HaveOccurred())

	commands := runCommandsOfSpec(g, spec)
	g.Expect(commands).To(HaveLen(1))

	dir := t.TempDir()
	cloudInitLog := filepath.Join(dir, "cloud-init.log")
	console := filepath.Join(dir, provider.ConsoleFile)

	g.Expect(os.WriteFile(cloudInitLog, []byte(
		"url_helper.py[DEBUG]: [0/11] open 'http://169.254.169.254/latest/vendor-data' with {} configuration\n"+
			"url_helper.py[DEBUG]: Read from http://169.254.169.254/latest/vendor-data (404, 9b) after 1 attempts\n"+
			"url_helper.py[DEBUG]: [1/11] open 'http://169.254.169.254/latest/vendor-data' with {} configuration\n"+
			"url_helper.py[DEBUG]: Read from http://169.254.169.254/latest/vendor-data (200, 16b) after 2 attempts\n",
	), 0o600)).To(Succeed())

	command := strings.ReplaceAll(commands[0], "/var/log/cloud-init.log", cloudInitLog)
	command = strings.ReplaceAll(command, "/dev/console", console)

	out, err := exec.Command("sh", "-c", command).CombinedOutput()
	g.Expect(err).NotTo(HaveOccurred(), string(out))

	tries, ok, err := u.VendorDataTries(dir, provider)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(tries).To(Equal(2))
	g.Expect(ok).To(Equal(1))
}

func TestNewMicroVMSpecAddsRunCommands(t *testing.T) {
	g := NewWithT(t)

	spec, err := u.NewMicroVMSpec(u.Firecracker(), "mvm0", "ns0", "echo one")
	g.Expect(err).NotTo(HaveOccurred())

	commands := runCommandsOfSpec(g, spec)
	g.Expect(commands).To(HaveLen(2))
	g.Expect(commands[0]).To(ContainSubstring(u.VendorDataTriesMarker))
	g.Expect(commands[1]).To(Equal("echo one"))
}

func TestMetadataInterfaceStateCommandRuns(t *testing.T) {
	g := NewWithT(t)

	provider := u.Firecracker()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	g.Expect(os.Mkdir(bin, 0o755)).To(Succeed())

	// Fakes with the output of networkctl and ip in a guest whose kernel
	// configured eth0.
	g.Expect(os.WriteFile(filepath.Join(bin, "networkctl"), []byte(
		"#!/bin/sh\necho '  2 eth0 ether routable unmanaged'\n"), 0o755)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(bin, "ip"), []byte(
		"#!/bin/sh\necho '2: eth0    inet 169.254.0.1/16 brd 169.254.255.255 scope global eth0'\n"), 0o755)).To(Succeed())

	console := filepath.Join(dir, provider.ConsoleFile)
	command := strings.ReplaceAll(u.MetadataInterfaceStateCommand(), "/dev/console", console)

	cmd := exec.Command("sh", "-c", command)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	g.Expect(err).NotTo(HaveOccurred(), string(out))

	setup, address, err := u.MetadataInterfaceState(dir, provider)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(setup).To(Equal("unmanaged"))
	g.Expect(address).To(Equal("169.254.0.1/16"))
}

func TestMetadataInterfaceStateWithoutLine(t *testing.T) {
	g := NewWithT(t)

	provider := u.Firecracker()
	dir := t.TempDir()
	g.Expect(os.WriteFile(filepath.Join(dir, provider.ConsoleFile), []byte("boot\n"), 0o600)).To(Succeed())

	_, _, err := u.MetadataInterfaceState(dir, provider)
	g.Expect(err).To(HaveOccurred())
}

func TestBalloonStateCommandRuns(t *testing.T) {
	tests := []struct {
		name          string
		features      string
		bound         bool
		wantDevice    string
		wantReporting bool
	}{
		// Bit 5 is VIRTIO_BALLOON_F_REPORTING.
		{name: "reporting", features: "0110010000000000", bound: true, wantDevice: "virtio3", wantReporting: true},
		{name: "no reporting", features: "0110000000000000", bound: true, wantDevice: "virtio3"},
		{name: "no device", wantDevice: "none"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)

			provider := u.Firecracker()
			dir := t.TempDir()
			sys := filepath.Join(dir, "virtio")
			g.Expect(os.MkdirAll(filepath.Join(sys, "drivers", "virtio_balloon"), 0o755)).To(Succeed())
			g.Expect(os.WriteFile(filepath.Join(sys, "drivers", "virtio_balloon", "bind"), nil, 0o600)).To(Succeed())

			if tt.bound {
				device := filepath.Join(sys, "devices", "virtio3")
				g.Expect(os.MkdirAll(device, 0o755)).To(Succeed())
				g.Expect(os.WriteFile(filepath.Join(device, "features"), []byte(tt.features+"\n"), 0o600)).To(Succeed())
				g.Expect(os.Symlink(device, filepath.Join(sys, "drivers", "virtio_balloon", "virtio3"))).To(Succeed())
			}

			console := filepath.Join(dir, provider.ConsoleFile)
			command := strings.ReplaceAll(u.BalloonStateCommand(), "/dev/console", console)
			command = strings.ReplaceAll(command, "/sys/bus/virtio", sys)

			out, err := exec.Command("sh", "-c", command).CombinedOutput()
			g.Expect(err).NotTo(HaveOccurred(), string(out))

			device, reporting, err := u.BalloonState(dir, provider)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(device).To(Equal(tt.wantDevice))
			g.Expect(reporting).To(Equal(tt.wantReporting))
		})
	}
}

// The flags are parsed with the flags of flintlockd, so the test fails if
// flintlockd does not have one of them.
func TestSnapshotFlagsAreFlagsOfFlintlockd(t *testing.T) {
	g := NewWithT(t)

	cfg := &config.Config{}
	cmd := &cobra.Command{}
	flags.AddGuestAgentAPIFlagsToCommand(cmd, cfg)
	flags.AddSnapshotFlagsToCommand(cmd, cfg)

	g.Expect(cmd.Flags().Parse(u.SnapshotFlags(7 * time.Second))).To(Succeed())
	g.Expect(cfg.EnableExecAPI).To(BeTrue())
	g.Expect(cfg.SnapshotMaxPause).To(Equal(7 * time.Second))
}

// The counter runs in the guest under systemd-run. The fake runs the command
// which it is given in the background, as systemd does.
func TestCounterScriptRuns(t *testing.T) {
	g := NewWithT(t)

	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	g.Expect(os.Mkdir(bin, 0o755)).To(Succeed())

	pidFile := filepath.Join(dir, "counter.pid")
	g.Expect(os.WriteFile(filepath.Join(bin, "systemd-run"), []byte(
		"#!/bin/sh\n"+
			`[ "$1" = --unit ] && [ "$2" = e2e-counter ] && [ "$3" = --collect ] || exit 2`+"\n"+
			"shift 3\n"+
			`"$@" > /dev/null 2>&1 &`+"\n"+
			"echo $! > "+pidFile+"\n"), 0o755)).To(Succeed())

	file := filepath.Join(dir, "guest", "counter")

	cmd := exec.Command("sh", "-c", u.CounterScript("e2e-counter", file))
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	g.Expect(err).NotTo(HaveOccurred(), string(out))

	defer func() {
		content, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}

		if pid, err := strconv.Atoi(strings.TrimSpace(string(content))); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}()

	var lines []u.CounterLine

	g.Eventually(func(g Gomega) {
		content, err := os.ReadFile(file)
		g.Expect(err).NotTo(HaveOccurred())

		lines, err = u.ParseCounter(string(content))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(len(lines)).To(BeNumerically(">=", 2))
	}, "5s", "100ms").Should(Succeed())

	g.Expect(lines[0].N).To(Equal(1))
	g.Expect(lines[0].Realtime).To(BeNumerically("~", float64(time.Now().Unix()), 10))
	g.Expect(lines[0].Uptime).To(BeNumerically(">", 0))
	g.Expect(lines[1].Realtime - lines[0].Realtime).To(BeNumerically("~", 1, 0.5))
}

func TestParseCounter(t *testing.T) {
	tt := []struct {
		name      string
		content   string
		expected  []u.CounterLine
		expectErr string
	}{
		{
			name:    "lines and a last line which is still being written",
			content: "1 100.25 10.50\n2 101.5 11.75\n3 10",
			expected: []u.CounterLine{
				{N: 1, Realtime: 100.25, Uptime: 10.5, Text: "1 100.25 10.50"},
				{N: 2, Realtime: 101.5, Uptime: 11.75, Text: "2 101.5 11.75"},
			},
		},
		{
			name:     "nothing written yet",
			content:  "",
			expected: []u.CounterLine{},
		},
		{
			name:      "counter which started again",
			content:   "1 100 10\n2 101 11\n1 102 1\n",
			expectErr: "line 3 of the counter has the count 1",
		},
		{
			name:      "line with a missing field",
			content:   "1 100\n",
			expectErr: "has 2 fields",
		},
		{
			name:      "line which is not a number",
			content:   "1 100 up\n",
			expectErr: "uptime",
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			lines, err := u.ParseCounter(tc.content)
			if tc.expectErr != "" {
				g.Expect(err).To(MatchError(ContainSubstring(tc.expectErr)))

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(lines).To(Equal(tc.expected))
		})
	}
}

func TestBalloonStateWithoutLine(t *testing.T) {
	g := NewWithT(t)

	provider := u.Firecracker()
	dir := t.TempDir()
	g.Expect(os.WriteFile(filepath.Join(dir, provider.ConsoleFile), []byte("boot\n"), 0o600)).To(Succeed())

	_, _, err := u.BalloonState(dir, provider)
	g.Expect(err).To(HaveOccurred())
}

func TestBalloonFillCommand(t *testing.T) {
	g := NewWithT(t)

	command := u.BalloonFillCommand(1024, 20)

	g.Expect(command).To(ContainSubstring("size=1088m"))
	g.Expect(command).To(ContainSubstring("count=1024"))
	g.Expect(command).To(ContainSubstring("sleep 20"))
	g.Expect(strings.Index(command, u.BalloonMarker+" filled")).To(
		BeNumerically("<", strings.Index(command, "rm ")), "the guest writes filled before it frees the memory")
	g.Expect(command).To(HaveSuffix(u.BalloonMarker + ` freed" > /dev/console`))
}

func TestVMMRSSMiB(t *testing.T) {
	g := NewWithT(t)

	rss, err := u.VMMRSSMiB(os.Getpid())
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(rss).To(BeNumerically(">", 0))

	_, err = u.VMMRSSMiB(-1)
	g.Expect(err).To(HaveOccurred())
}

func TestMaxCounterGap(t *testing.T) {
	g := NewWithT(t)

	lines, err := u.ParseCounter("1 100 10\n2 101 11\n3 105.5 15.5\n4 106.5 16.5\n")
	g.Expect(err).NotTo(HaveOccurred())

	gap, before := u.MaxCounterGap(lines)
	g.Expect(gap).To(Equal(4500 * time.Millisecond))
	g.Expect(before).To(Equal(1))

	gap, before = u.MaxCounterGap(lines[:1])
	g.Expect(gap).To(BeZero())
	g.Expect(before).To(Equal(-1))
}

func TestCommonCounterLines(t *testing.T) {
	g := NewWithT(t)

	source, err := u.ParseCounter("1 100 10\n2 101 11\n3 102 12\n4 103 13\n")
	g.Expect(err).NotTo(HaveOccurred())

	restored, err := u.ParseCounter("1 100 10\n2 101 11\n3 102.75 12.75\n")
	g.Expect(err).NotTo(HaveOccurred())

	g.Expect(u.CommonCounterLines(source, restored)).To(Equal(2))
	g.Expect(u.CommonCounterLines(restored, source)).To(Equal(2))
	g.Expect(u.CommonCounterLines(source, source[:3])).To(Equal(3))
	g.Expect(u.CommonCounterLines(source, nil)).To(Equal(0))
}

func TestParseUptime(t *testing.T) {
	g := NewWithT(t)

	uptime, err := u.ParseUptime("123.45 678.90\n")
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(uptime).To(Equal(123.45))

	_, err = u.ParseUptime("")
	g.Expect(err).To(HaveOccurred())
}

func TestSaveSnapshotFiles(t *testing.T) {
	g := NewWithT(t)

	dir := t.TempDir()
	snapshotDir := filepath.Join(dir, "snapshot")
	g.Expect(os.MkdirAll(filepath.Join(snapshotDir, "refs"), 0o700)).To(Succeed())
	g.Expect(os.MkdirAll(filepath.Join(snapshotDir, "vmstate"), 0o700)).To(Succeed())

	for _, name := range []string{
		"descriptor.json", "spec.json", "record.json", "memory", "root.rw",
		filepath.Join("vmstate", "config.json"),
		filepath.Join("vmstate", "state.json"),
		filepath.Join("vmstate", "memory-ranges"),
	} {
		g.Expect(os.WriteFile(filepath.Join(snapshotDir, name), []byte(name), 0o600)).To(Succeed())
	}

	g.Expect(os.Symlink("/nowhere", filepath.Join(snapshotDir, "root.base"))).To(Succeed())

	dest := filepath.Join(dir, "artefacts")

	saved, err := u.SaveSnapshotFiles(snapshotDir, dest)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(saved).To(ConsistOf(
		"descriptor.json", "spec.json", "record.json",
		filepath.Join("vmstate", "config.json"),
		filepath.Join("vmstate", "state.json"),
	))

	names, err := u.DirEntries(dest)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(names).To(Equal([]string{"descriptor.json", "record.json", "spec.json", "vmstate"}))

	nested, err := u.DirEntries(filepath.Join(dest, "vmstate"))
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(nested).To(Equal([]string{"config.json", "state.json"}))

	saved, err = u.SaveSnapshotFiles(filepath.Join(dir, "gone"), dest)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(saved).To(BeEmpty())
}

func TestFileModesAndPathsWith(t *testing.T) {
	g := NewWithT(t)

	dir := t.TempDir()
	g.Expect(os.MkdirAll(filepath.Join(dir, "refs"), 0o700)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(dir, "memory"), nil, 0o600)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(dir, "refs", "uid1"), nil, 0o644)).To(Succeed())
	g.Expect(os.Chmod(filepath.Join(dir, "refs", "uid1"), 0o644)).To(Succeed())
	g.Expect(os.Symlink("memory", filepath.Join(dir, "link"))).To(Succeed())

	modes, err := u.FileModes(dir)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(modes).To(Equal(map[string]os.FileMode{
		"memory":    0o600,
		"refs/uid1": 0o644,
	}))

	found, err := u.PathsWith(dir, "uid1", "nothing")
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(found).To(Equal([]string{filepath.Join(dir, "refs", "uid1")}))

	found, err = u.PathsWith(filepath.Join(dir, "gone"), "uid1")
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(found).To(BeEmpty())
}

// fakeSnapshotClient answers the requests of the snapshot helpers without a
// flintlockd.
type fakeSnapshotClient struct {
	snapv1.SnapshotServiceClient

	deadlines []time.Duration
}

func (f *fakeSnapshotClient) request(ctx context.Context) {
	left := time.Duration(0)
	if deadline, ok := ctx.Deadline(); ok {
		left = time.Until(deadline)
	}

	f.deadlines = append(f.deadlines, left)
}

func (f *fakeSnapshotClient) CreateSnapshot(
	ctx context.Context, in *snapv1.CreateSnapshotRequest, _ ...grpc.CallOption,
) (*snapv1.CreateSnapshotResponse, error) {
	f.request(ctx)

	return &snapv1.CreateSnapshotResponse{Snapshot: &types.Snapshot{Name: in.GetName()}}, nil
}

func (f *fakeSnapshotClient) GetSnapshot(
	ctx context.Context, _ *snapv1.GetSnapshotRequest, _ ...grpc.CallOption,
) (*snapv1.GetSnapshotResponse, error) {
	f.request(ctx)

	return &snapv1.GetSnapshotResponse{Snapshot: &types.Snapshot{}}, nil
}

func (f *fakeSnapshotClient) ListSnapshots(
	ctx context.Context, _ *snapv1.ListSnapshotsRequest, _ ...grpc.CallOption,
) (*snapv1.ListSnapshotsResponse, error) {
	f.request(ctx)

	return &snapv1.ListSnapshotsResponse{}, nil
}

func (f *fakeSnapshotClient) DeleteSnapshot(
	ctx context.Context, _ *snapv1.DeleteSnapshotRequest, _ ...grpc.CallOption,
) (*emptypb.Empty, error) {
	f.request(ctx)

	return &emptypb.Empty{}, nil
}

func TestRequestsOfTheSnapshotHelpersHaveADeadline(t *testing.T) {
	RegisterTestingT(t)

	tt := []struct {
		name    string
		request func(snapshots snapv1.SnapshotServiceClient, microvms v1alpha1.MicroVMClient)
	}{
		{
			name: "CreateSnapshot",
			request: func(snapshots snapv1.SnapshotServiceClient, _ v1alpha1.MicroVMClient) {
				Expect(u.CreateSnapshot(snapshots, "uid0", "snap0", nil).GetName()).To(Equal("snap0"))
			},
		},
		{
			name: "GetSnapshot",
			request: func(snapshots snapv1.SnapshotServiceClient, _ v1alpha1.MicroVMClient) {
				_, err := u.GetSnapshot(snapshots, "uid0")
				Expect(err).NotTo(HaveOccurred())
			},
		},
		{
			name: "ListSnapshots",
			request: func(snapshots snapv1.SnapshotServiceClient, _ v1alpha1.MicroVMClient) {
				u.ListSnapshots(snapshots, "ns0")
			},
		},
		{
			name: "DeleteSnapshot",
			request: func(snapshots snapv1.SnapshotServiceClient, _ v1alpha1.MicroVMClient) {
				Expect(u.DeleteSnapshot(snapshots, "uid0")).To(Succeed())
			},
		},
		{
			name: "RestoreMVM",
			request: func(_ snapv1.SnapshotServiceClient, microvms v1alpha1.MicroVMClient) {
				_, err := u.RestoreMVM(microvms, &types.SnapshotSource{Name: "mvm1"}, nil)
				Expect(err).NotTo(HaveOccurred())
			},
		},
		{
			name: "CreateMVMWithSpec",
			request: func(_ snapv1.SnapshotServiceClient, microvms v1alpha1.MicroVMClient) {
				u.CreateMVMWithSpec(microvms, &types.MicroVMSpec{Id: "mvm0"})
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			snapshots := &fakeSnapshotClient{}
			microvms := &fakeMicroVMClient{}
			tc.request(snapshots, microvms)

			deadlines := make([]time.Duration, 0, len(snapshots.deadlines)+len(microvms.deadlines))
			deadlines = append(deadlines, snapshots.deadlines...)
			deadlines = append(deadlines, microvms.deadlines...)

			Expect(deadlines).To(HaveLen(1))
			Expect(deadlines[0]).To(BeNumerically(">", 0), "the request has no deadline")
			Expect(deadlines[0]).To(BeNumerically("<=", 30*time.Second))
		})
	}
}

func TestProcessHasOpenFile(t *testing.T) {
	RegisterTestingT(t)

	dir := t.TempDir()
	openPath := filepath.Join(dir, "open.rw")
	closedPath := filepath.Join(dir, "closed.rw")

	openFile, err := os.Create(openPath)
	Expect(err).NotTo(HaveOccurred())

	defer openFile.Close()

	Expect(os.WriteFile(closedPath, []byte("data"), 0o600)).To(Succeed())

	pid := os.Getpid()

	hasOpen, err := u.ProcessHasOpenFile(pid, openPath)
	Expect(err).NotTo(HaveOccurred())
	Expect(hasOpen).To(BeTrue())

	hasClosed, err := u.ProcessHasOpenFile(pid, closedPath)
	Expect(err).NotTo(HaveOccurred())
	Expect(hasClosed).To(BeFalse())

	Expect(openFile.Close()).To(Succeed())

	hasAfterClose, err := u.ProcessHasOpenFile(pid, openPath)
	Expect(err).NotTo(HaveOccurred())
	Expect(hasAfterClose).To(BeFalse())
}

// The teardown of a runner which is set up runs when the tests are
// interrupted, in reverse registration order (LIFO), and only then. A runner
// which was already torn down by its test is not torn down again.
func TestInterruptCleanupsRunAll(t *testing.T) {
	g := NewWithT(t)

	cleanups := u.NewInterruptCleanups()

	ran := []string{}

	cleanups.Add(func() { ran = append(ran, "first") })
	unregisterSecond := cleanups.Add(func() { ran = append(ran, "second") })
	cleanups.Add(func() { ran = append(ran, "third") })
	unregisterSecond()
	// Unregistering again does nothing.
	unregisterSecond()

	g.Expect(ran).To(BeEmpty())

	cleanups.RunAll()
	g.Expect(ran).To(Equal([]string{"third", "first"}))

	// The cleanups which ran are not run again.
	cleanups.RunAll()
	g.Expect(ran).To(Equal([]string{"third", "first"}))
}

func TestInterruptCleanupsRunAllWithoutCleanups(_ *testing.T) {
	// Interrupting the tests before a runner is set up, or after the last
	// one was torn down, is not an error.
	u.NewInterruptCleanups().RunAll()
}

func TestInterruptCleanupsRunAllRecoversPanic(t *testing.T) {
	g := NewWithT(t)

	cleanups := u.NewInterruptCleanups()

	ran := []string{}

	cleanups.Add(func() { ran = append(ran, "first") })
	cleanups.Add(func() { panic("unexpected cleanup failure") })
	cleanups.Add(func() { ran = append(ran, "third") })

	cleanups.RunAll()
	g.Expect(ran).To(Equal([]string{"third", "first"}))
}

type customSignal string

func (s customSignal) String() string { return string(s) }
func (s customSignal) Signal()        {}

func TestSignalExitCode(t *testing.T) {
	g := NewWithT(t)

	// The exit codes a shell reports for Ctrl-C and for kill.
	g.Expect(u.SignalExitCode(os.Interrupt)).To(Equal(130))
	g.Expect(u.SignalExitCode(syscall.SIGTERM)).To(Equal(143))
	g.Expect(u.SignalExitCode(customSignal("other"))).To(Equal(1))
}

type interruptMicroVMClient struct {
	v1alpha1.MicroVMClient

	mu           sync.Mutex
	vms          map[string]*types.MicroVM
	listNS       []string
	deletedUIDs  []string
	listErr      error
	deleteErrUID string
}

func (c *interruptMicroVMClient) ListMicroVMs(
	_ context.Context, in *v1alpha1.ListMicroVMsRequest, _ ...grpc.CallOption,
) (*v1alpha1.ListMicroVMsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.listNS = append(c.listNS, in.GetNamespace())

	if c.listErr != nil {
		return nil, c.listErr
	}

	resp := &v1alpha1.ListMicroVMsResponse{}

	for _, vm := range c.vms {
		if in.GetNamespace() == "" || vm.GetSpec().GetNamespace() == in.GetNamespace() {
			resp.Microvm = append(resp.Microvm, vm)
		}
	}

	return resp, nil
}

func (c *interruptMicroVMClient) DeleteMicroVM(
	_ context.Context, in *v1alpha1.DeleteMicroVMRequest, _ ...grpc.CallOption,
) (*emptypb.Empty, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.deletedUIDs = append(c.deletedUIDs, in.GetUid())

	if c.deleteErrUID == in.GetUid() {
		return nil, errors.New("delete failed")
	}

	delete(c.vms, in.GetUid())

	return &emptypb.Empty{}, nil
}

type interruptSnapshotClient struct {
	snapv1.SnapshotServiceClient

	mu          sync.Mutex
	snapshots   []*types.Snapshot
	listNS      []string
	deletedUIDs []string
	listErr     error
	deleteErr   error
}

func (c *interruptSnapshotClient) ListSnapshots(
	_ context.Context, in *snapv1.ListSnapshotsRequest, _ ...grpc.CallOption,
) (*snapv1.ListSnapshotsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.listNS = append(c.listNS, in.GetNamespace())

	if c.listErr != nil {
		return nil, c.listErr
	}

	return &snapv1.ListSnapshotsResponse{Snapshots: c.snapshots}, nil
}

func (c *interruptSnapshotClient) DeleteSnapshot(
	_ context.Context, in *snapv1.DeleteSnapshotRequest, _ ...grpc.CallOption,
) (*emptypb.Empty, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.deletedUIDs = append(c.deletedUIDs, in.GetRef().GetUid())

	if c.deleteErr != nil {
		return nil, c.deleteErr
	}

	return &emptypb.Empty{}, nil
}

func TestCleanupActiveResources(t *testing.T) {
	t.Run("deletes all MicroVMs and snapshots across namespaces", func(t *testing.T) {
		g := NewWithT(t)

		mvms := &interruptMicroVMClient{
			vms: map[string]*types.MicroVM{
				"uid-1": {Spec: &types.MicroVMSpec{Id: "mvm0", Namespace: "ns-a", Uid: ptr.String("uid-1")}},
				"uid-2": {Spec: &types.MicroVMSpec{Id: "mvm1", Namespace: "ns-b", Uid: ptr.String("uid-2")}},
			},
		}
		snaps := &interruptSnapshotClient{
			snapshots: []*types.Snapshot{
				{Uid: "snap-1", Namespace: "ns-a"},
				{Uid: "snap-2", Namespace: "ns-b"},
			},
		}

		u.CleanupActiveResources(mvms, snaps)

		g.Expect(mvms.listNS).To(ContainElement(""))
		g.Expect(mvms.deletedUIDs).To(ConsistOf("uid-1", "uid-2"))
		g.Expect(mvms.vms).To(BeEmpty())

		g.Expect(snaps.listNS).To(Equal([]string{""}))
		g.Expect(snaps.deletedUIDs).To(Equal([]string{"snap-1", "snap-2"}))
	})

	t.Run("tolerates API errors and cleans up remaining resources", func(t *testing.T) {
		g := NewWithT(t)

		mvms := &interruptMicroVMClient{
			vms: map[string]*types.MicroVM{
				"uid-err": {Spec: &types.MicroVMSpec{Id: "mvm0", Namespace: "ns-a", Uid: ptr.String("uid-err")}},
				"uid-ok":  {Spec: &types.MicroVMSpec{Id: "mvm1", Namespace: "ns-b", Uid: ptr.String("uid-ok")}},
			},
			deleteErrUID: "uid-err",
		}
		snaps := &interruptSnapshotClient{
			snapshots: []*types.Snapshot{
				{Uid: "snap-1", Namespace: "ns-a"},
			},
			deleteErr: errors.New("snapshot delete failed"),
		}

		u.CleanupActiveResources(mvms, snaps)

		g.Expect(mvms.deletedUIDs).To(ContainElement("uid-ok"))
		g.Expect(mvms.vms).NotTo(HaveKey("uid-ok"))
		g.Expect(snaps.deletedUIDs).To(Equal([]string{"snap-1"}))
	})

	t.Run("tolerates list errors", func(_ *testing.T) {
		mvms := &interruptMicroVMClient{listErr: errors.New("unavailable")}
		snaps := &interruptSnapshotClient{listErr: errors.New("unavailable")}

		u.CleanupActiveResources(mvms, snaps)
	})
}

func TestInterruptHandlerRunsCleanupsAndExits(t *testing.T) {
	const helperEnv = "FLINTLOCK_E2E_SIGNAL_HELPER"

	appendLine := func(path, line string) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			panic(err)
		}

		_, _ = f.WriteString(line + "\n")
		_ = f.Close()
	}

	if logFile := os.Getenv(helperEnv); logFile != "" {
		u.RegisterInterruptCleanup(func() {
			appendLine(logFile, "first")
		})
		unregister := u.RegisterInterruptCleanup(func() {
			appendLine(logFile, "unregistered")
		})
		u.RegisterInterruptCleanup(func() {
			appendLine(logFile, "second")
		})
		unregister()

		appendLine(logFile, "ready")

		select {}
	}

	tt := []struct {
		name         string
		sig          syscall.Signal
		expectedCode int
	}{
		{
			name:         "SIGINT",
			sig:          syscall.SIGINT,
			expectedCode: 130,
		},
		{
			name:         "SIGTERM",
			sig:          syscall.SIGTERM,
			expectedCode: 143,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			logFile := filepath.Join(t.TempDir(), "signal.log")

			cmd := exec.Command(os.Args[0], "-test.run=^TestInterruptHandlerRunsCleanupsAndExits$")
			cmd.Env = append(os.Environ(), helperEnv+"="+logFile)
			g.Expect(cmd.Start()).To(Succeed())

			g.Eventually(func() string {
				content, err := os.ReadFile(logFile)
				if err != nil {
					return ""
				}

				return string(content)
			}, "10s", "20ms").Should(ContainSubstring("ready\n"))

			g.Expect(cmd.Process.Signal(tc.sig)).To(Succeed())

			err := cmd.Wait()

			var exitErr *exec.ExitError
			g.Expect(errors.As(err, &exitErr)).To(BeTrue(), "expected exit error, got: %v", err)
			g.Expect(exitErr.ExitCode()).To(Equal(tc.expectedCode))

			content, err := os.ReadFile(logFile)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(string(content)).To(Equal("ready\nsecond\nfirst\n"))
		})
	}
}
