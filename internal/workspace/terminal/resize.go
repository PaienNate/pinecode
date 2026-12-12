package terminal

import "github.com/charmbracelet/x/xpty"

type sizeStep struct {
	cols int
	rows int
}

func resizeSequence(goos string, currentCols, currentRows, targetCols, targetRows int) []sizeStep {
	if targetCols <= 0 || targetRows <= 0 {
		return nil
	}
	// Unix kernels can drop a same-size TIOCSWINSZ ioctl, leaving a reconnecting
	// shell or TUI without SIGWINCH. Briefly nudge rows by +1 and restore.
	if (goos == "linux" || goos == "darwin") && currentCols == targetCols && currentRows == targetRows {
		return []sizeStep{
			{cols: targetCols, rows: targetRows + 1},
			{cols: targetCols, rows: targetRows},
		}
	}
	return []sizeStep{{cols: targetCols, rows: targetRows}}
}

func resizePTY(pty xpty.Pty, goos string, currentCols, currentRows, targetCols, targetRows int) error {
	for _, step := range resizeSequence(goos, currentCols, currentRows, targetCols, targetRows) {
		if err := pty.Resize(step.cols, step.rows); err != nil {
			return err
		}
	}
	return nil
}
