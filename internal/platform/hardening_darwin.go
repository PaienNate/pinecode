//go:build darwin

package platform

import (
	"os"

	"golang.org/x/sys/unix"
)

// HardenProcess disables core dumps and strips dangerous dynamic-linker
// injection environment variables from the process environment.
func HardenProcess() {
	_ = unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{Cur: 0, Max: 0})
	for _, key := range dangerousLoaderEnvKeys {
		_ = os.Unsetenv(key)
	}
}
