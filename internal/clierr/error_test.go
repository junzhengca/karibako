package clierr

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestOf(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want Code
	}{
		{errors.New("boom"), CommandFailed},
		{fmt.Errorf("wait: %w", context.DeadlineExceeded), Timeout},
		{fmt.Errorf("start: %w", With(context.DeadlineExceeded, GuestUnreachable)), GuestUnreachable},
	} {
		if got := Of(tc.err); got != tc.want {
			t.Errorf("Of(%v) = %s, want %s", tc.err, got, tc.want)
		}
	}
}
