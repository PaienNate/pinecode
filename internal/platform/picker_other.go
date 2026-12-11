//go:build !windows && !darwin && (!linux || android)

package platform

// PickDirectory is unavailable on headless/mobile platforms.
func PickDirectory(_ string) (string, error) {
	return "", ErrPickerUnavailable
}
