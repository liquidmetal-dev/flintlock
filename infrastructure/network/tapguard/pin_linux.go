package tapguard

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
)

// linkPinName is the name of the pinned tcx link in the pin directory of an
// instance.
const linkPinName = "link"

// ErrPinnedElsewhere is returned when the pinned link of an instance is
// attached to another interface that still exists.
var ErrPinnedElsewhere = errors.New("tapguard: the pinned link is attached to another interface")

// pinMaps marks the maps of a spec to be pinned by name, except data
// sections and the maps that are replaced.
func pinMaps(spec *ebpf.CollectionSpec, replaced map[string]*ebpf.Map) {
	for name, m := range spec.Maps {
		if strings.HasPrefix(name, ".") || replaced[name] != nil {
			continue
		}

		m.Pinning = ebpf.PinByName
	}
}

// adoptPinnedLink opens the tcx link pinned in dir. It returns the link when
// it is attached to ifindex on the hook of attach, and nil when no link is
// pinned. A pinned link of an interface that no longer exists is removed, and
// its ifindex is returned as stale so that the caller can delete its state.
func adoptPinnedLink(dir string, ifindex int, attach ebpf.AttachType) (link.Link, int, error) {
	path := filepath.Join(dir, linkPinName)

	pinned, err := link.LoadPinnedLink(path, nil)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}

	if err != nil {
		return nil, 0, fmt.Errorf("opening pinned link %s: %w", path, err)
	}

	info, err := pinned.Info()
	if err != nil {
		return nil, 0, errors.Join(fmt.Errorf("reading pinned link %s: %w", path, err), pinned.Close())
	}

	tcx := info.TCX()
	if tcx == nil {
		return nil, 0, errors.Join(fmt.Errorf("%w: %s is not a tcx link", ErrPinnedElsewhere, path), pinned.Close())
	}

	if int(tcx.Ifindex) == ifindex && ebpf.AttachType(tcx.AttachType) == attach {
		return pinned, 0, nil
	}

	// A link whose interface is gone no longer filters anything, so it can
	// be removed without a gap.
	if _, err := net.InterfaceByIndex(int(tcx.Ifindex)); err == nil {
		return nil, 0, errors.Join(
			fmt.Errorf("%w: %s is attached to %d", ErrPinnedElsewhere, path, tcx.Ifindex),
			pinned.Close(),
		)
	}

	return nil, int(tcx.Ifindex), errors.Join(pinned.Unpin(), pinned.Close())
}

// pinLink pins a new link in dir.
func pinLink(dir string, tcx link.Link) error {
	if err := tcx.Pin(filepath.Join(dir, linkPinName)); err != nil {
		return fmt.Errorf("pinning link in %s: %w", dir, err)
	}

	return nil
}
