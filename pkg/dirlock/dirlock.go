// Package dirlock serialises directory creation under the microvm state root
// against the pruning of empty parent directories after a delete.
//
// os.MkdirAll creates each path segment in turn, so a concurrent rmdir of a
// parent between two of those steps makes the create fail with ENOENT. Creates
// hold the read lock and pruning holds the write lock, so a prune never runs
// while a create is in flight.
package dirlock

import (
	"os"
	"sync"

	"github.com/spf13/afero"
)

var mu sync.RWMutex

// MkdirAll is afero's MkdirAll, made safe against a concurrent Prune.
func MkdirAll(fs afero.Fs, path string, perm os.FileMode) error {
	mu.RLock()
	defer mu.RUnlock()

	return fs.MkdirAll(path, perm)
}

// OSMkdirAll is os.MkdirAll, made safe against a concurrent Prune.
func OSMkdirAll(path string, perm os.FileMode) error {
	mu.RLock()
	defer mu.RUnlock()

	return os.MkdirAll(path, perm)
}

// Prune runs fn, which removes directories, with no creates in flight.
func Prune(fn func()) {
	mu.Lock()
	defer mu.Unlock()

	fn()
}
