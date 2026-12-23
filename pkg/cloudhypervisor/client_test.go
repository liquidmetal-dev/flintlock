package cloudhypervisor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/carlmjohnson/requests"
	. "github.com/onsi/gomega"
)

// TestRequestBodyIsConfig checks the path, HTTP method and request body of
// every client method. Methods that take a config must send it as the JSON
// body; methods without a config must send no body.
func TestRequestBodyIsConfig(t *testing.T) {
	dest := "file:///tmp/snapshot"
	src := "file:///tmp/snapshot"
	fs := "fs0"
	disk := "/var/lib/flintlock/disk.img"
	sock := "/tmp/vsock.sock"
	tap := "tap0"
	vdpa := "/dev/vhost-vdpa-0"
	vcpus := int32(2)
	zone := "zone0"
	ram := int64(1 << 30)
	devPath := "/dev/vfio/1"
	devID := "dev0"
	pmemFile := "/var/lib/flintlock/pmem.img"
	recv := "tcp:0.0.0.0:6000"
	kernel := "/var/lib/flintlock/vmlinux"

	cases := []struct {
		name   string
		method string
		path   string
		call   func(c *client) (any, error)
		// body is the config the call sends. A nil body means no body is sent.
		body any
	}{
		{
			name:   "VmmPing",
			method: http.MethodGet,
			path:   PathVmmPing,
			call: func(c *client) (any, error) {
				return c.VmmPing(context.Background())
			},
		},
		{
			name:   "VmmShutdown",
			method: http.MethodPut,
			path:   PathVmmShutdown,
			call: func(c *client) (any, error) {
				return nil, c.VmmShutdown(context.Background())
			},
		},
		{
			name:   "Info",
			method: http.MethodGet,
			path:   PathVMInfo,
			call: func(c *client) (any, error) {
				return c.Info(context.Background())
			},
		},
		{
			name:   "Counters",
			method: http.MethodGet,
			path:   PathVMCounters,
			call: func(c *client) (any, error) {
				return c.Counters(context.Background())
			},
		},
		{
			name:   "Create",
			method: http.MethodPut,
			path:   PathVMCreate,
			call: func(c *client) (any, error) {
				return nil, c.Create(context.Background(), &VMConfig{Payload: PayloadConfig{Kernel: kernel}})
			},
			body: &VMConfig{Payload: PayloadConfig{Kernel: kernel}},
		},
		{
			name:   "Delete",
			method: http.MethodPut,
			path:   PathVMDelete,
			call: func(c *client) (any, error) {
				return nil, c.Delete(context.Background())
			},
		},
		{
			name:   "Boot",
			method: http.MethodPut,
			path:   PathVMBoot,
			call: func(c *client) (any, error) {
				return nil, c.Boot(context.Background())
			},
		},
		{
			name:   "Pause",
			method: http.MethodPut,
			path:   PathVMPause,
			call: func(c *client) (any, error) {
				return nil, c.Pause(context.Background())
			},
		},
		{
			name:   "Resume",
			method: http.MethodPut,
			path:   PathVMResume,
			call: func(c *client) (any, error) {
				return nil, c.Resume(context.Background())
			},
		},
		{
			name:   "Shutdown",
			method: http.MethodPut,
			path:   PathVMShutdown,
			call: func(c *client) (any, error) {
				return nil, c.Shutdown(context.Background())
			},
		},
		{
			name:   "Reboot",
			method: http.MethodPut,
			path:   PathVMReboot,
			call: func(c *client) (any, error) {
				return nil, c.Reboot(context.Background())
			},
		},
		{
			name:   "PowerButton",
			method: http.MethodPut,
			path:   PathVMPowerButton,
			call: func(c *client) (any, error) {
				return nil, c.PowerButton(context.Background())
			},
		},
		{
			name:   "Snapshot",
			method: http.MethodPut,
			path:   PathSnapshotCreate,
			call: func(c *client) (any, error) {
				return nil, c.Snapshot(context.Background(), &VMSnapshotConfig{DestinationURL: &dest})
			},
			body: &VMSnapshotConfig{DestinationURL: &dest},
		},
		{
			name:   "Restore",
			method: http.MethodPut,
			path:   PathSnapshotRestore,
			call: func(c *client) (any, error) {
				return nil, c.Restore(context.Background(), &RestoreConfig{SourceURL: src})
			},
			body: &RestoreConfig{SourceURL: src},
		},
		{
			name:   "AddFs",
			method: http.MethodPut,
			path:   PathVMAddFs,
			call: func(c *client) (any, error) {
				return c.AddFs(context.Background(), &FsConfig{Tag: fs})
			},
			body: &FsConfig{Tag: fs},
		},
		{
			name:   "Resize",
			method: http.MethodPut,
			path:   PathVMResize,
			call: func(c *client) (any, error) {
				return nil, c.Resize(context.Background(), &VMResize{DesiredVcpus: &vcpus})
			},
			body: &VMResize{DesiredVcpus: &vcpus},
		},
		{
			name:   "AddDisk",
			method: http.MethodPut,
			path:   PathVMAddDisk,
			call: func(c *client) (any, error) {
				return c.AddDisk(context.Background(), &DiskConfig{Path: disk})
			},
			body: &DiskConfig{Path: disk},
		},
		{
			name:   "AddVsockDevice",
			method: http.MethodPut,
			path:   PathAddVsockDevice,
			call: func(c *client) (any, error) {
				return c.AddVsockDevice(context.Background(), &VsockConfig{Cid: 3, Socket: sock})
			},
			body: &VsockConfig{Cid: 3, Socket: sock},
		},
		{
			name:   "AddNetworkDevice",
			method: http.MethodPut,
			path:   PathAddNetworkDevice,
			call: func(c *client) (any, error) {
				return c.AddNetworkDevice(context.Background(), &NetConfig{Tap: &tap})
			},
			body: &NetConfig{Tap: &tap},
		},
		{
			name:   "AddVdpaDevice",
			method: http.MethodPut,
			path:   PathAddVdpaDevice,
			call: func(c *client) (any, error) {
				return c.AddVdpaDevice(context.Background(), &VdpaConfig{Path: vdpa, NumQueues: 2})
			},
			body: &VdpaConfig{Path: vdpa, NumQueues: 2},
		},
		{
			name:   "ResizeZone",
			method: http.MethodPut,
			path:   PathVMResizeZone,
			call: func(c *client) (any, error) {
				return nil, c.ResizeZone(context.Background(), &VMResizeZone{ID: &zone, DesiredRAM: &ram})
			},
			body: &VMResizeZone{ID: &zone, DesiredRAM: &ram},
		},
		{
			name:   "AddDevice",
			method: http.MethodPut,
			path:   PathVMAddDevice,
			call: func(c *client) (any, error) {
				return c.AddDevice(context.Background(), &VMAddDevice{Path: &devPath, ID: &devID})
			},
			body: &VMAddDevice{Path: &devPath, ID: &devID},
		},
		{
			name:   "RemoveDevice",
			method: http.MethodPut,
			path:   PathVMRemoveDevice,
			call: func(c *client) (any, error) {
				return nil, c.RemoveDevice(context.Background(), &VMRemoveDevice{ID: &devID})
			},
			body: &VMRemoveDevice{ID: &devID},
		},
		{
			name:   "AddPmemDevice",
			method: http.MethodPut,
			path:   PathVMAddPmem,
			call: func(c *client) (any, error) {
				return c.AddPmemDevice(context.Background(), &PmemConfig{File: pmemFile, ID: &devID})
			},
			body: &PmemConfig{File: pmemFile, ID: &devID},
		},
		{
			name:   "CoreDump",
			method: http.MethodPut,
			path:   PathCoreDumpCreate,
			call: func(c *client) (any, error) {
				return nil, c.CoreDump(context.Background(), &VMCoreDumpData{DestinationURL: dest})
			},
			body: &VMCoreDumpData{DestinationURL: dest},
		},
		{
			name:   "ReceiveMigration",
			method: http.MethodPut,
			path:   PathMigrationReceive,
			call: func(c *client) (any, error) {
				return nil, c.ReceiveMigration(context.Background(), &ReceiveMigrationData{ReceiverURL: recv})
			},
			body: &ReceiveMigrationData{ReceiverURL: recv},
		},
		{
			name:   "SendMigration",
			method: http.MethodPut,
			path:   PathMigrationSend,
			call: func(c *client) (any, error) {
				return nil, c.SendMigration(context.Background(), &SendMigrationData{DestinationURL: dest})
			},
			body: &SendMigrationData{DestinationURL: dest},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			var gotMethod, gotPath string
			var gotBody []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.Path
				gotBody, _ = io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()

			c := &client{builder: requests.URL(srv.URL)}
			_, err := tc.call(c)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(gotMethod).To(Equal(tc.method))
			g.Expect(gotPath).To(HaveSuffix(tc.path))

			if tc.body == nil {
				g.Expect(gotBody).To(BeEmpty(), "request body was %q", string(gotBody))
				return
			}

			want, err := json.Marshal(tc.body)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(gotBody).To(MatchJSON(want), "request body was %q", string(gotBody))
		})
	}
}

// TestNilConfigSendsEmptyBody checks that passing a nil config keeps the
// previous behaviour of sending a PUT with no body.
func TestNilConfigSendsEmptyBody(t *testing.T) {
	g := NewWithT(t)

	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := &client{builder: requests.URL(srv.URL)}
	g.Expect(c.Snapshot(context.Background(), nil)).To(Succeed())
	g.Expect(gotBody).To(BeEmpty(), "request body was %q", string(gotBody))
}
