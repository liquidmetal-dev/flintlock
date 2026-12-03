// Package cni is a chained CNI plugin that guards the interface that the
// plugins before it created. It finds the guest interface in the previous
// result, follows its veth pair to the host end, and asks the tap guard agent
// to attach the guard, and the egress program if the configuration has an
// egress policy, to the host end. The addresses that IPAM assigned become
// static addresses of the guard.
//
// It suits a veth pair, as the bridge, ptp and vrf plugins create, and the
// tc-redirect-tap layout for virtual machines, where a tap in the sandbox is
// redirected to the sandbox end of a veth pair.
package cni

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"

	"github.com/containernetworking/cni/pkg/skel"
	"github.com/containernetworking/cni/pkg/types"
	types100 "github.com/containernetworking/cni/pkg/types/100"
	"github.com/containernetworking/cni/pkg/version"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard/agent"
)

// Defaults of the configuration.
const (
	DefaultSocket   = "/run/tapguard/agent.sock"
	DefaultStateDir = "/var/lib/tapguard"
	DefaultPinRoot  = "/sys/fs/bpf/tapguard"
)

var errConfig = errors.New("tapguard cni: invalid configuration")

// NetConf is the configuration of the plugin.
type NetConf struct {
	types.NetConf

	// Socket is the socket of the agent.
	Socket string `json:"socket,omitempty"`
	// StateDir and PinRoot are those of the agent. DEL uses them to remove
	// the state of an attachment when the agent is not running.
	StateDir string `json:"stateDir,omitempty"`
	PinRoot  string `json:"pinRoot,omitempty"`
	// Segment is the address space of the network, such as its VRF.
	Segment string `json:"segment,omitempty"`
	// Policy and Egress are the policies of every attachment of the
	// network. The addresses that IPAM assigned are added to the static
	// addresses.
	Policy json.RawMessage `json:"policy,omitempty"`
	Egress json.RawMessage `json:"egress,omitempty"`
	// RuntimeConfig carries policies for one attachment, which replace
	// those of the network.
	RuntimeConfig struct {
		Tapguard *struct {
			Policy json.RawMessage `json:"policy,omitempty"`
			Egress json.RawMessage `json:"egress,omitempty"`
		} `json:"tapguard,omitempty"`
	} `json:"runtimeConfig,omitempty"`
}

// parse reads the configuration and fills the defaults.
func parse(data []byte) (*NetConf, error) {
	conf := &NetConf{}
	if err := json.Unmarshal(data, conf); err != nil {
		return nil, fmt.Errorf("%w: %w", errConfig, err)
	}

	if conf.Name == "" {
		return nil, fmt.Errorf("%w: name is required", errConfig)
	}

	if conf.Socket == "" {
		conf.Socket = DefaultSocket
	}

	if conf.StateDir == "" {
		conf.StateDir = DefaultStateDir
	}

	if conf.PinRoot == "" {
		conf.PinRoot = DefaultPinRoot
	}

	return conf, nil
}

// strict decodes a policy and refuses unknown fields, so that a typing
// mistake does not turn into a weaker policy.
func strict(data json.RawMessage, target any) error {
	if len(data) == 0 {
		return nil
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%w: %w", errConfig, err)
	}

	return nil
}

// policies returns the policies of an attachment: those of the runtime
// configuration if it has them, otherwise those of the network.
func (c *NetConf) policies() (agent.Policy, *agent.Egress, error) {
	policyData, egressData := c.Policy, c.Egress

	if runtime := c.RuntimeConfig.Tapguard; runtime != nil {
		if len(runtime.Policy) > 0 {
			policyData = runtime.Policy
		}

		if len(runtime.Egress) > 0 {
			egressData = runtime.Egress
		}
	}

	var policy agent.Policy
	if err := strict(policyData, &policy); err != nil {
		return agent.Policy{}, nil, err
	}

	if len(egressData) == 0 {
		return policy, nil, nil
	}

	egress := &agent.Egress{}
	if err := strict(egressData, egress); err != nil {
		return agent.Policy{}, nil, err
	}

	return policy, egress, nil
}

func (c *NetConf) attachment(args *skel.CmdArgs) agent.Attachment {
	return agent.Attachment{
		Network:     c.Name,
		ContainerID: args.ContainerID,
		IfName:      args.IfName,
		Segment:     c.Segment,
	}
}

// Add guards the interface of the previous result and returns that result
// unchanged.
func Add(args *skel.CmdArgs) (types.Result, error) {
	conf, err := parse(args.StdinData)
	if err != nil {
		return nil, err
	}

	if err := version.ParsePrevResult(&conf.NetConf); err != nil {
		return nil, fmt.Errorf("%w: %w", errConfig, err)
	}

	if conf.PrevResult == nil {
		return nil, fmt.Errorf("%w: tapguard is a chained plugin and needs a previous result", errConfig)
	}

	result, err := types100.NewResultFromResult(conf.PrevResult)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errConfig, err)
	}

	policy, egress, err := conf.policies()
	if err != nil {
		return nil, err
	}

	attachment := conf.attachment(args)
	attachment.Egress = egress
	attachment.Policy = policy

	if err := describe(args, result, &attachment); err != nil {
		return nil, err
	}

	if err := agent.Call(conf.Socket, agent.Request{Op: agent.OpAdd, Attachment: attachment}); err != nil {
		return nil, fmt.Errorf("guarding %s: %w", args.IfName, err)
	}

	return result, nil
}

// describe fills the guest MAC, the IPAM addresses and the host interface of
// an attachment from the previous result and the sandbox.
func describe(args *skel.CmdArgs, result *types100.Result, attachment *agent.Attachment) error {
	index := -1

	for i, iface := range result.Interfaces {
		if iface.Name == args.IfName && iface.Sandbox != "" {
			index = i
			attachment.MAC = iface.Mac

			break
		}
	}

	if index < 0 {
		return fmt.Errorf("%w: the previous result has no sandbox interface %s", errConfig, args.IfName)
	}

	for _, ip := range result.IPs {
		if ip.Interface == nil || *ip.Interface != index {
			continue
		}

		addr, ok := netip.AddrFromSlice(ip.Address.IP)
		if !ok {
			return fmt.Errorf("%w: address %s", errConfig, ip.Address.IP)
		}

		attachment.Policy.Static = append(attachment.Policy.Static, addr.Unmap())
	}

	peer, mac, err := vethPeer(args.Netns, args.IfName)
	if err != nil {
		return err
	}

	if attachment.MAC == "" {
		attachment.MAC = mac
	}

	host, err := net.InterfaceByIndex(peer)
	if err != nil {
		return fmt.Errorf("finding the host end of %s: %w", args.IfName, err)
	}

	attachment.HostIfindex = host.Index
	attachment.HostIfName = host.Name

	return nil
}

// vethPeer returns the ifindex of the peer of a veth in a network namespace,
// and the MAC of the veth.
func vethPeer(netnsPath, name string) (int, string, error) {
	var (
		peer int
		mac  string
	)

	err := inNetns(netnsPath, func() error {
		link, err := netlink.LinkByName(name)
		if err != nil {
			return fmt.Errorf("finding %s in the sandbox: %w", name, err)
		}

		if link.Type() != "veth" {
			return fmt.Errorf("%w: %s is a %s, not a veth", errConfig, name, link.Type())
		}

		peer = link.Attrs().ParentIndex
		mac = link.Attrs().HardwareAddr.String()

		return nil
	})

	return peer, mac, err
}

// inNetns runs fn on a thread in a network namespace. The thread ends with
// fn, so that no other goroutine runs in the namespace.
func inNetns(path string, fn func() error) error {
	errs := make(chan error, 1)

	go func() {
		// Not unlocked: the thread ends with the goroutine.
		runtime.LockOSThread()

		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			errs <- fmt.Errorf("opening network namespace %s: %w", path, err)

			return
		}
		defer unix.Close(fd)

		if err := unix.Setns(fd, unix.CLONE_NEWNET); err != nil {
			errs <- fmt.Errorf("entering network namespace %s: %w", path, err)

			return
		}

		errs <- fn()
	}()

	return <-errs
}

// Del removes the guard of an attachment. When no agent runs, it removes the
// pinned state of the attachment directly, which detaches its programs.
func Del(args *skel.CmdArgs) error {
	conf, err := parse(args.StdinData)
	if err != nil {
		return err
	}

	attachment := conf.attachment(args)

	err = agent.Call(conf.Socket, agent.Request{Op: agent.OpDel, Attachment: attachment})
	if errors.Is(err, agent.ErrUnreachable) {
		return agent.RemoveOffline(conf.StateDir, conf.PinRoot, attachment)
	}

	return err
}

// GC removes the attachments of the network that the runtime no longer
// knows, and pinned state that a failed operation left behind.
func GC(args *skel.CmdArgs) error {
	conf, err := parse(args.StdinData)
	if err != nil {
		return err
	}

	valid := make([]agent.Valid, 0, len(conf.ValidAttachments))
	for _, attachment := range conf.ValidAttachments {
		valid = append(valid, agent.Valid{ContainerID: attachment.ContainerID, IfName: attachment.IfName})
	}

	return agent.Call(conf.Socket, agent.Request{
		Op:         agent.OpGC,
		Attachment: agent.Attachment{Network: conf.Name},
		Valid:      valid,
	})
}

// Status reports whether the plugin can guard new attachments: the agent
// answers and the kernel can run the programs. Otherwise it returns the
// CNI error for a plugin that is not available, so that the runtime does
// not send ADD.
func Status(args *skel.CmdArgs) error {
	conf, err := parse(args.StdinData)
	if err != nil {
		return err
	}

	if err := agent.Call(conf.Socket, agent.Request{Op: agent.OpStatus}); err != nil {
		return types.NewError(types.ErrPluginNotAvailable, "the tap guard is not available", err.Error())
	}

	return nil
}

// Check verifies that the guard of an attachment is attached and is the
// first program on its hook.
func Check(args *skel.CmdArgs) error {
	conf, err := parse(args.StdinData)
	if err != nil {
		return err
	}

	return agent.Call(conf.Socket, agent.Request{Op: agent.OpCheck, Attachment: conf.attachment(args)})
}
