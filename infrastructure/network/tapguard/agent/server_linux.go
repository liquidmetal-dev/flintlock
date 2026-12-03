package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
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
}

// Valid identifies an attachment within a network.
type Valid struct {
	ContainerID string `json:"containerID"`
	IfName      string `json:"ifName"`
}

// Response is the answer to a Request. Error is empty on success.
type Response struct {
	Error string `json:"error,omitempty"`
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
	} else if err := a.Do(request); err != nil {
		response.Error = err.Error()
	}

	if err := json.NewEncoder(conn).Encode(response); err != nil {
		a.config.Logger.Debug("writing response", "error", err)
	}
}

// Do runs one request.
func (a *Agent) Do(request Request) error {
	switch request.Op {
	case OpAdd:
		return a.Add(request.Attachment)
	case OpDel:
		return a.Del(request.Attachment)
	case OpCheck:
		return a.Check(request.Attachment)
	case OpGC:
		return a.GC(request.Attachment.Network, request.Valid)
	case OpStatus:
		return a.Status()
	default:
		return fmt.Errorf("%w: %q", errUnknownOp, request.Op)
	}
}

// ErrUnreachable is returned by Call when no agent answers on the socket.
var ErrUnreachable = errors.New("tapguard agent: no agent on the socket")

// Call sends a request to the agent on a socket and returns its error.
func Call(socket string, request Request) error {
	conn, err := net.DialTimeout("unix", socket, requestTimeout)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return fmt.Errorf("%w: %s", ErrUnreachable, socket)
		}

		return fmt.Errorf("connecting to %s: %w", socket, err)
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(requestTimeout))

	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return fmt.Errorf("sending request: %w", err)
	}

	var response Response
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		return fmt.Errorf("reading response: %w", err)
	}

	if response.Error != "" {
		return errors.New(response.Error)
	}

	return nil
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
