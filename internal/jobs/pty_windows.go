//go:build windows

package jobs

import "os/exec"

func configurePTYCommand(*exec.Cmd) {}
