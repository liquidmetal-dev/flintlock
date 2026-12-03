// Command tapguard is a chained CNI plugin that guards the interfaces of
// virtual machines and containers with eBPF, and, as "tapguard daemon", the
// agent that holds their state.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/containernetworking/cni/pkg/skel"
	"github.com/containernetworking/cni/pkg/types"
	"github.com/containernetworking/cni/pkg/version"

	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard"
	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard/agent"
	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard/cni"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "daemon" {
		if err := daemon(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		return
	}

	skel.PluginMainFuncs(skel.CNIFuncs{
		Add:    add,
		Del:    cni.Del,
		Check:  cni.Check,
		GC:     cni.GC,
		Status: cni.Status,
	},
		version.PluginSupports("0.3.0", "0.3.1", "0.4.0", "1.0.0", "1.1.0"),
		"tapguard: eBPF anti-spoofing and egress policy for guest interfaces")
}

func add(args *skel.CmdArgs) error {
	result, err := cni.Add(args)
	if err != nil {
		return err
	}

	var conf types.NetConf
	if err := json.Unmarshal(args.StdinData, &conf); err != nil {
		return err
	}

	return types.PrintResult(result, conf.CNIVersion)
}

func daemon(args []string) error {
	flags := flag.NewFlagSet("daemon", flag.ContinueOnError)
	socket := flags.String("socket", cni.DefaultSocket, "socket of the agent")
	stateDir := flags.String("state-dir", cni.DefaultStateDir, "directory for the records and the lock")
	pinRoot := flags.String("pin-root", cni.DefaultPinRoot, "directory in a bpffs for pinned state")

	if err := flags.Parse(args); err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// The lock of the state directory makes sure that only this agent owns
	// the socket, so a stale socket can be removed.
	server, err := agent.New(agent.Config{
		StateDir: *stateDir,
		PinRoot:  *pinRoot,
		Prober:   tapguard.NewRawProber(),
		Logger:   logger,
	})
	if err != nil {
		return err
	}

	defer server.Close()

	if err := os.MkdirAll(filepath.Dir(*socket), 0o700); err != nil {
		return fmt.Errorf("creating socket directory: %w", err)
	}

	if err := os.Remove(*socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing stale socket: %w", err)
	}

	listener, err := net.Listen("unix", *socket)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", *socket, err)
	}

	// The socket changes the policies of every tenant, so only root may use
	// it.
	if err := os.Chmod(*socket, 0o600); err != nil {
		return errors.Join(fmt.Errorf("restricting socket: %w", err), listener.Close())
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger.Info("tapguard agent started", "socket", *socket, "state-dir", *stateDir, "pin-root", *pinRoot)

	return server.Serve(ctx, listener)
}
