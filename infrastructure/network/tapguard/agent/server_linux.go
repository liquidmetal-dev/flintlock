package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard"
)

// Operations of the protocol.
const (
	OpAdd    = "add"
	OpDel    = "del"
	OpCheck  = "check"
	OpGC     = "gc"
	OpStatus = "status"
	// OpUpdate changes the policy of a live attachment. See Update.
	OpUpdate = "update"
	// OpState returns the state of an attachment. See State.
	OpState = "state"
)

// requestTimeout bounds one request on the socket.
const requestTimeout = 30 * time.Second

var errUnknownOp = errors.New("tapguard agent: unknown operation")

// Request is one request on the socket of the agent.
type Request struct {
	Op         string     `json:"op"`
	Attachment Attachment `json:"attachment"`
	// Valid lists the attachments of the network of Attachment that the
	// caller still knows, for gc.
	Valid []Valid `json:"valid,omitempty"`
	// Update is the change for update.
	Update *Update `json:"update,omitempty"`
}

// Update changes the policy of a live attachment. Each field that is set
// replaces that part of the policy; an empty list clears it. The change is
// recorded, so that the agent applies it again after a restart.
type Update struct {
	// Egress replaces the egress policy. The attachment must have been
	// added with one; adding or removing the egress program is a DEL and an
	// ADD.
	Egress *Egress `json:"egress,omitempty"`
	// Routed replaces the routed prefixes, for example with the prefixes
	// that the host accepts from the guest over BGP.
	Routed *[]netip.Prefix `json:"routed,omitempty"`
	// Shared replaces the shared addresses.
	Shared *[]netip.Addr `json:"shared,omitempty"`
	// Paused pauses or resumes probes and the expiry of learned addresses.
	Paused *bool `json:"paused,omitempty"`
}

// State is the state of an attachment, for state.
type State struct {
	Attachment Attachment               `json:"attachment"`
	Bindings   []Binding                `json:"bindings"`
	Routed     []netip.Prefix           `json:"routed"`
	Stats      tapguard.Stats           `json:"stats"`
	Counters   tapguard.Counters        `json:"counters"`
	Egress     *tapguard.EgressCounters `json:"egressCounters,omitempty"`
}

// Binding is an address bound to an attachment.
type Binding struct {
	Addr      netip.Addr `json:"addr"`
	Static    bool       `json:"static,omitempty"`
	Shared    bool       `json:"shared,omitempty"`
	LastClaim time.Time  `json:"lastClaim,omitzero"`
}

// Valid identifies an attachment within a network.
type Valid struct {
	ContainerID string `json:"containerID"`
	IfName      string `json:"ifName"`
}

// Response is the answer to a Request. Error is empty on success.
type Response struct {
	Error string `json:"error,omitempty"`
	// State is the answer to state.
	State *State `json:"state,omitempty"`
}

// Serve answers requests on a listener until ctx is done. Each connection
// carries one request and one response.
func (a *Agent) Serve(ctx context.Context, listener net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()

	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil //nolint:nilerr // the listener was closed because ctx is done
			}

			return fmt.Errorf("accepting connection: %w", err)
		}

		go a.handle(conn)
	}
}

func (a *Agent) handle(conn net.Conn) {
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(requestTimeout))

	var request Request

	decoder := json.NewDecoder(conn)
	decoder.DisallowUnknownFields()

	response := Response{}
	if err := decoder.Decode(&request); err != nil {
		response.Error = fmt.Sprintf("decoding request: %v", err)
	} else if state, err := a.Do(request); err != nil {
		response.Error = err.Error()
	} else {
		response.State = state
	}

	if err := json.NewEncoder(conn).Encode(response); err != nil {
		a.config.Logger.Debug("writing response", "error", err)
	}
}

// Do runs one request. Only state returns a State.
func (a *Agent) Do(request Request) (*State, error) {
	switch request.Op {
	case OpAdd:
		return nil, a.Add(request.Attachment)
	case OpDel:
		return nil, a.Del(request.Attachment)
	case OpCheck:
		return nil, a.Check(request.Attachment)
	case OpGC:
		return nil, a.GC(request.Attachment.Network, request.Valid)
	case OpStatus:
		return nil, a.Status()
	case OpUpdate:
		if request.Update == nil {
			return nil, fmt.Errorf("%w: update needs an update", errInvalidAttachment)
		}

		return nil, a.Update(request.Attachment, *request.Update)
	case OpState:
		return a.State(request.Attachment)
	default:
		return nil, fmt.Errorf("%w: %q", errUnknownOp, request.Op)
	}
}

// ErrUnreachable is returned by Call when no agent answers on the socket.
var ErrUnreachable = errors.New("tapguard agent: no agent on the socket")

// Call sends a request to the agent on a socket and returns its error.
func Call(socket string, request Request) error {
	_, err := Query(socket, request)

	return err
}

// Query sends a request to the agent on a socket and returns its response,
// or the error of the agent.
func Query(socket string, request Request) (*Response, error) {
	conn, err := net.DialTimeout("unix", socket, requestTimeout)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return nil, fmt.Errorf("%w: %s", ErrUnreachable, socket)
		}

		return nil, fmt.Errorf("connecting to %s: %w", socket, err)
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(requestTimeout))

	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}

	var response Response
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if response.Error != "" {
		return nil, errors.New(response.Error)
	}

	return &response, nil
}

// RemoveOffline removes the state of an attachment when no agent runs: its
// pins, which detaches its programs, and its record. The next agent then
// does not adopt it. The kernel frees a link whose last pin is removed from a
// work queue, so the detach completes shortly after RemoveOffline returns.
func RemoveOffline(stateDir, pinRoot string, attachment Attachment) error {
	if err := attachment.validateKey(); err != nil {
		return err
	}

	path := filepath.Join(recordsDir(stateDir), attachment.ID()+".json")

	// The record knows the segment if the caller does not.
	if data, err := os.ReadFile(path); err == nil {
		var recorded Attachment
		if json.Unmarshal(data, &recorded) == nil {
			attachment.Segment = recorded.Segment
		}
	}

	return errors.Join(
		tapguard.RemoveGuestPins(pinRoot, attachment.Segment, attachment.ID()),
		ignoreNotExist(os.Remove(path)),
	)
}
