package task

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

const (
	TimeoutExitCode   = 124
	CancelledExitCode = 143
)

type TimeoutError struct{ After time.Duration }

func (e *TimeoutError) Error() string { return fmt.Sprintf("task timed out after %s", e.After) }

func (opt Options) Duration() (time.Duration, error) {
	if opt.Timeout == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(opt.Timeout)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("timeout %q must be a positive duration such as 30s", opt.Timeout)
	}
	return d, nil
}

var resultTokenPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func DecodeOptions(encoded string) (Options, error) {
	var options Options
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || !json.Valid(data) {
		return options, errors.New("invalid encoded task options")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&options); err != nil {
		return options, fmt.Errorf("decode task options: %w", err)
	}
	if options.ResultToken != "" && !resultTokenPattern.MatchString(options.ResultToken) {
		return options, errors.New("invalid task result token")
	}
	return options, nil
}

func TimeoutRecord(token string) string {
	return "\x1eKaribako task timeout " + token + "\x1f\n"
}

func CancelledRecord(token string) string {
	return "\x1eKaribako task cancelled " + token + "\x1f\n"
}
