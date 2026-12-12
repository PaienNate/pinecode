//go:build linux

package platform

import (
	"os"

	"golang.org/x/sys/unix"
)

// HardenProcess disables core dumps and ptrace attachment from same-UID
// processes so secrets held in memory (provider API keys, broker credentials)
// cannot be trivially scraped, and strips dangerous dynamic-linker injection
// environment variables from the process environment.
func HardenProcess() {
	_ = unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
	_ = unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{Cur: 0, Max: 0})
	for _, key := range dangerousLoaderEnvKeys {
		_ = os.Unsetenv(key)
	}
}
