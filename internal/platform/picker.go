package platform

import "errors"

// ErrPickerUnavailable is returned when the host has no interactive OS
// directory picker (for example, a headless Linux server or an unsupported OS).
var ErrPickerUnavailable = errors.New("native directory picker is unavailable on this host")
