//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"time"

	"github.com/junzhengca/karibako/internal/task"
)

type taskResultWriter struct {
	out     io.Writer
	record  []byte
	pending []byte
	expired bool
	after   time.Duration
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
	return argv, &taskResultWriter{out: output, record: []byte(task.TimeoutRecord(opt.ResultToken)), after: after}, nil
}

// Retain only a suffix that might begin a record. Normal stderr stays live
// even when the SSH writer splits the machine record between packets.
func (w *taskResultWriter) Write(p []byte) (int, error) {
	data := append(w.pending, p...)
	for i := bytes.Index(data, w.record); i >= 0; i = bytes.Index(data, w.record) {
		if _, err := w.out.Write(data[:i]); err != nil {
			return 0, err
		}
		w.expired = true
		data = data[i+len(w.record):]
	}
	keep := min(len(data), len(w.record)-1)
	for keep > 0 && !bytes.Equal(data[len(data)-keep:], w.record[:keep]) {
		keep--
	}
	if _, err := w.out.Write(data[:len(data)-keep]); err != nil {
		return 0, err
	}
	w.pending = append(w.pending[:0], data[len(data)-keep:]...)
	return len(p), nil
}

func (w *taskResultWriter) flush() error {
	if len(w.pending) == 0 {
		return nil
	}
	_, err := w.out.Write(w.pending)
	return err
}
