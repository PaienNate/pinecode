//go:build !linux && !darwin

package platform

import "os"

// HardenProcess strips dangerous dynamic-linker injection environment variables.
func HardenProcess() {
	for _, key := range dangerousLoaderEnvKeys {
		_ = os.Unsetenv(key)
	}
}
