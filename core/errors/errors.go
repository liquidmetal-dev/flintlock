package errors

import (
	"errors"
	"fmt"
)

var (
	ErrSpecRequired                       = errors.New("microvm spec is required")
	ErrVMIDRequired                       = errors.New("id for microvm is required")
	ErrNameRequired                       = errors.New("name is required")
	ErrUIDRequired                        = errors.New("uid is required")
	ErrNamespaceRequired                  = errors.New("namespace is required")
	ErrKernelImageRequired                = errors.New("kernel image is required")
	ErrVolumeRequired                     = errors.New("no volumes specified, at least 1 volume is required")
	ErrRootVolumeRequired                 = errors.New("a root volume is required")
	ErrNoMount                            = errors.New("no image mount point")
	ErrNoVolumeMount                      = errors.New("no volume mount point")
	ErrParentIfaceRequiredForMacvtap      = errors.New("a parent network device name is required for macvtap interfaces")
	ErrParentIfaceRequiredForAttachingTap = errors.New("a parent network device name is required for attaching a TAP interface") //nolint: lll // that is okay
	ErrGuestDeviceNameRequired            = errors.New("a guest device name is required")
	ErrUnsupportedIfaceType               = errors.New("unsupported network interface type")
	ErrIfaceNotFound                      = errors.New("network interface not found")
	ErrMissingStatusInfo                  = errors.New("status is not defined")
	ErrUnableToBoot                       = errors.New("microvm is unable to boot")
	ErrInvalidImageFilePath               = errors.New("invalid path to file in image")
)

// TopicNotFoundError is an error created when a topic with a specific name isn't found.
type TopicNotFoundError struct {
	Name string
}

// Error returns the error message.
func (e TopicNotFoundError) Error() string {
	return fmt.Sprintf("topic %s not found", e.Name)
}

type IncorrectVMIDFormatError struct {
	ActualID string
}

// Error returns the error message.
func (e IncorrectVMIDFormatError) Error() string {
	return "unexpected vmid format: " + e.ActualID
}

func NewErrUnsupportedInterface(ifaceType string) UnsupportedInterfaceError {
	return UnsupportedInterfaceError{
		ifaceType: ifaceType,
	}
}

type UnsupportedInterfaceError struct {
	ifaceType string
}

// Error returns the error message.
func (e UnsupportedInterfaceError) Error() string {
	return fmt.Sprintf("network interface type %s is unsupported", e.ifaceType)
}

func NewVolumeNotMounted(volumeID string) VolumeNotMountedError {
	return VolumeNotMountedError{
		id: volumeID,
	}
}

// VolumeNotMountedError is an error used when a volume hasn't been mounted.
type VolumeNotMountedError struct {
	id string
}

// Error returns the error message.
func (e VolumeNotMountedError) Error() string {
	return fmt.Sprintf("volume %s is not mounted", e.id)
}

func NewNetworkInterfaceStatusMissing(guestIface string) NetworkInterfaceStatusMissingError {
	return NetworkInterfaceStatusMissingError{
		guestIface: guestIface,
	}
}

// NetworkInterfaceStatusMissing is an error used when a network interfaces
// status cannot be found.
type NetworkInterfaceStatusMissingError struct {
	guestIface string
}

// Error returns the error message.
func (e NetworkInterfaceStatusMissingError) Error() string {
	return fmt.Sprintf("status for network interface %s is not found", e.guestIface)
}

func NewSpecNotFound(name, namespace, version, uid string) error {
	return specNotFoundError{
		name:      name,
		namespace: namespace,
		version:   version,
		uid:       uid,
	}
}

type specNotFoundError struct {
	name      string
	namespace string
	version   string
	uid       string
}

// Error returns the error message.
func (e specNotFoundError) Error() string {
	if e.version == "" {
		return fmt.Sprintf("microvm spec %s/%s/%s not found", e.namespace, e.name, e.uid)
	}

	return fmt.Sprintf("microvm spec %s/%s/%s not found with version %s", e.namespace, e.name, e.uid, e.version)
}

// IsSpecNotFound tests an error to see if its a spec not found error.
func IsSpecNotFound(err error) bool {
	e := &specNotFoundError{}

	return errors.As(err, e)
}

// NewSpecAlreadyExists returns the error for a microvm spec whose identifier is already taken.
func NewSpecAlreadyExists(name, namespace, uid string) error {
	return specAlreadyExistsError{
		name:      name,
		namespace: namespace,
		uid:       uid,
	}
}

type specAlreadyExistsError struct {
	name      string
	namespace string
	uid       string
}

// Error returns the error message.
func (e specAlreadyExistsError) Error() string {
	return fmt.Sprintf("microvm spec %s/%s/%s already exists", e.namespace, e.name, e.uid)
}

// IsSpecAlreadyExists tests an error to see if it is a spec already exists error.
func IsSpecAlreadyExists(err error) bool {
	e := &specAlreadyExistsError{}

	return errors.As(err, e)
}

func NewNotSupported(featureName string) error {
	return notSupportedError{
		unsupported: featureName,
	}
}

type notSupportedError struct {
	unsupported string
}

// Error returns the error message.
func (e notSupportedError) Error() string {
	return e.unsupported + " is not supported"
}

// IsNotSupported tests an error to see if its a not supported error.
func IsNotSupported(err error) bool {
	e := &notSupportedError{}

	return errors.As(err, e)
}

// NewSnapshotNotFound returns the error for a snapshot that does not exist or is deleted.
func NewSnapshotNotFound(ref string) error {
	return snapshotNotFoundError{ref: ref}
}

type snapshotNotFoundError struct {
	ref string
}

// Error returns the error message.
func (e snapshotNotFoundError) Error() string {
	return fmt.Sprintf("snapshot %s not found", e.ref)
}

// IsSnapshotNotFound tests an error to see if its a snapshot not found error.
func IsSnapshotNotFound(err error) bool {
	e := &snapshotNotFoundError{}

	return errors.As(err, e)
}

// NewSnapshotAlreadyExists returns the error for a snapshot whose name or uid is taken.
func NewSnapshotAlreadyExists(ref string) error {
	return snapshotAlreadyExistsError{ref: ref}
}

type snapshotAlreadyExistsError struct {
	ref string
}

// Error returns the error message.
func (e snapshotAlreadyExistsError) Error() string {
	return fmt.Sprintf("snapshot %s already exists", e.ref)
}

// IsSnapshotAlreadyExists tests an error to see if its a snapshot already exists error.
func IsSnapshotAlreadyExists(err error) bool {
	e := &snapshotAlreadyExistsError{}

	return errors.As(err, e)
}

// NewFailedPrecondition returns the error for a request that the current state of the
// system refuses. The reason names what is not as the request needs it.
func NewFailedPrecondition(reason string) error {
	return failedPreconditionError{reason: reason}
}

type failedPreconditionError struct {
	reason string
}

// Error returns the error message.
func (e failedPreconditionError) Error() string {
	return e.reason
}

// IsFailedPrecondition tests an error to see if its a failed precondition error.
func IsFailedPrecondition(err error) bool {
	e := &failedPreconditionError{}

	return errors.As(err, e)
}

// NewInvalidArgument returns the error for a request with a value that is not valid,
// whatever the state of the system. The reason names the value.
func NewInvalidArgument(reason string) error {
	return invalidArgumentError{reason: reason}
}

type invalidArgumentError struct {
	reason string
}

// Error returns the error message.
func (e invalidArgumentError) Error() string {
	return e.reason
}

// IsInvalidArgument tests an error to see if its an invalid argument error.
func IsInvalidArgument(err error) bool {
	e := &invalidArgumentError{}

	return errors.As(err, e)
}
