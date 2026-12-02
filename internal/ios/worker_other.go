//go:build !darwin

package ios

import (
	"context"
	"errors"
	"io"
)

func Worker(context.Context, []string, Pipes, io.Writer) error {
	return errors.New("the iOS Simulator worker requires macOS and Xcode")
}
