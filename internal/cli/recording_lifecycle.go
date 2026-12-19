package cli

import (
	"context"
	"errors"
	"fmt"
)

// finishRecordingExit closes a recording according to how the command ended.
// A cancellation is a normal stop, but a close failure during cancellation is
// still a real error and must not be hidden behind context.Canceled (which the
// top-level main function treats as a clean signal exit).
func finishRecordingExit(runErr error, closeClean, closeIncomplete func() error) error {
	switch {
	case runErr == nil:
		return closeClean()
	case errors.Is(runErr, context.Canceled):
		if closeErr := closeClean(); closeErr != nil {
			return fmt.Errorf("close recording after cancellation: %w", closeErr)
		}
		return runErr
	default:
		if closeErr := closeIncomplete(); closeErr != nil {
			return errors.Join(runErr, closeErr)
		}
		return runErr
	}
}
