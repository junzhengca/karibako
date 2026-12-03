//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/junzhengca/karibako/internal/task"
	"golang.org/x/crypto/ssh"
)

type taskResultWriter struct {
	out           io.Writer
	timeoutRecord []byte
	cancelRecord  []byte
	pending       []byte
	expired       bool
	cancelled     bool
	after         time.Duration
}

// Only saved deadline wrappers get a per-call result token. Ordinary exit 124
// continues to pass through SSH as the program's own exit status.
func taskResultArgs(argv []string, output io.Writer) ([]string, *taskResultWriter, error) {
	if len(argv) < 4 || (argv[0] != "/usr/local/bin/karibako-guestbridge" && argv[0] != WindowsGuestBridgePath) || argv[1] != "exec-task" {
		return argv, nil, nil
	}
	opt, err := task.DecodeOptions(argv[2])
	if err != nil {
		return nil, nil, err
	}
	after, err := opt.Duration()
	if err != nil || after == 0 {
		return argv, nil, err
	}
	opt.ResultToken = newID()
	encoded, err := json.Marshal(opt)
	if err != nil {
		return nil, nil, err
	}
	if output == nil {
		output = io.Discard
	}
	argv = append([]string(nil), argv...)
	argv[2] = base64.RawURLEncoding.EncodeToString(encoded)
	return argv, &taskResultWriter{
		out: output, after: after,
		timeoutRecord: []byte(task.TimeoutRecord(opt.ResultToken)),
		cancelRecord:  []byte(task.CancelledRecord(opt.ResultToken)),
	}, nil
}

// Retain only a suffix that might begin a record. Normal stderr stays live
// even when the SSH writer splits the machine record between packets.
func (w *taskResultWriter) Write(p []byte) (int, error) {
	data := append(w.pending, p...)
	for {
		i := bytes.Index(data, w.timeoutRecord)
		j := bytes.Index(data, w.cancelRecord)
		if i < 0 && j < 0 {
			break
		}
		record := w.timeoutRecord
		if j >= 0 && (i < 0 || j < i) {
			i, record = j, w.cancelRecord
			w.cancelled = true
		} else {
			w.expired = true
		}
		if _, err := w.out.Write(data[:i]); err != nil {
			return 0, err
		}
		data = data[i+len(record):]
	}
	keep := max(recordPrefixLength(data, w.timeoutRecord), recordPrefixLength(data, w.cancelRecord))
	if _, err := w.out.Write(data[:len(data)-keep]); err != nil {
		return 0, err
	}
	w.pending = append(w.pending[:0], data[len(data)-keep:]...)
	return len(p), nil
}

func recordPrefixLength(data, record []byte) int {
	keep := min(len(data), len(record)-1)
	for keep > 0 && !bytes.Equal(data[len(data)-keep:], record[:keep]) {
		keep--
	}
	return keep
}

func (w *taskResultWriter) finish(err error) error {
	if len(w.pending) != 0 {
		if _, writeErr := w.out.Write(w.pending); writeErr != nil {
			return errors.Join(err, writeErr)
		}
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		switch {
		case w.expired && exit.ExitStatus() == task.TimeoutExitCode:
			return &task.TimeoutError{After: w.after}
		case w.cancelled && exit.ExitStatus() == task.CancelledExitCode:
			return context.Canceled
		}
	}
	return err
}
