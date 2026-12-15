//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/vm"
)

const maxLogSnapshot = 2 << 20

// ansiEscape matches CSI, OSC, and two-byte terminal escape sequences.
var ansiEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)

// logText drops terminal escapes and control characters from untrusted guest output.
// shortcut: a sequence split across two follow reads leaves its tail as text; hold back a partial escape if that shows up.
func logText(data []byte) string {
	return strings.Map(func(r rune) rune {
		if (r < 32 && r != '\n' && r != '\t') || (r >= 127 && r <= 159) {
			return -1
		}
		return r
	}, string(ansiEscape.ReplaceAll(data, nil)))
}

func readLogs(ctx context.Context, dir string, args []string, out, errout io.Writer) error {
	if len(args) == 0 {
		for _, name := range []string{"supervisor", "console", "android"} {
			file, err := os.Open(filepath.Join(dir, name+".log"))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			data, err := io.ReadAll(io.LimitReader(file, maxLogSnapshot))
			file.Close()
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(out, logText(data)); err != nil {
				return err
			}
		}
		return nil
	}
	flags := flag.NewFlagSet("logs", flag.ContinueOnError)
	flags.SetOutput(errout)
	source := flags.String("source", "console", "console, supervisor, or android")
	lines := flags.Int("tail", 50, "number of initial lines")
	follow := flags.Bool("follow", false, "follow the open log")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *lines < 0 {
		return errors.New("usage: logs NAME [--source console|supervisor|android] [--tail LINES] [--follow]")
	}
	switch *source {
	case "console", "supervisor", "android":
	default:
		return errors.New("invalid log source (use console, supervisor, or android)")
	}
	file, err := os.Open(filepath.Join(dir, *source+".log"))
	if err != nil {
		return err
	}
	defer file.Close()
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if *lines > 0 {
		start := max(offset-maxLogSnapshot, 0)
		data, err := io.ReadAll(io.NewSectionReader(file, start, offset-start))
		if err != nil {
			return err
		}
		if _, err := io.WriteString(out, logText(logTail(data, *lines))); err != nil {
			return err
		}
	}
	if !*follow {
		return nil
	}
	return followLog(ctx, file, offset, out)
}

// readLogTail returns up to the last limit bytes of path without reading the rest.
func readLogTail(path string, limit int64) []byte {
	log, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer log.Close()
	info, err := log.Stat()
	if err != nil {
		return nil
	}
	start := max(0, info.Size()-limit)
	data, _ := io.ReadAll(io.NewSectionReader(log, start, limit))
	return data
}

func logTail(data []byte, lines int) []byte {
	end := len(data)
	if end > 0 && data[end-1] == '\n' {
		end--
	}
	for range lines {
		end = bytes.LastIndexByte(data[:end], '\n')
		if end < 0 {
			return data
		}
	}
	return data[end+1:]
}

func followLog(ctx context.Context, file *os.File, offset int64, out io.Writer) error {
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	var buffer [32*1024 + utf8.UTFMax]byte
	pending := 0
	for ctx.Err() == nil {
		n, err := file.Read(buffer[pending:])
		offset += int64(n)
		end := pending + n
		complete := end
		// A write can split a UTF-8 rune across reads. Retain just its bytes.
		for i := max(0, end-utf8.UTFMax+1); i < end; i++ {
			if utf8.RuneStart(buffer[i]) && !utf8.FullRune(buffer[i:end]) {
				complete = i
				break
			}
		}
		if complete > 0 {
			if _, writeErr := io.WriteString(out, logText(buffer[:complete])); writeErr != nil {
				return writeErr
			}
		}
		pending = copy(buffer[:], buffer[complete:end])
		if err == nil {
			continue
		}
		if !errors.Is(err, io.EOF) {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-poll.C:
		}
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.Size() < offset {
			offset, err = file.Seek(0, io.SeekStart)
			if err != nil {
				return err
			}
			pending = 0
		}
	}
	return nil
}

// dashboardLogs streams a log like logs NAME --source SOURCE --tail TAIL --follow as chunked text.
// The follower stops when the browser closes the request, which cancels r.Context().
func dashboardLogs(w http.ResponseWriter, r *http.Request) {
	name, source, tail := r.PathValue("name"), r.URL.Query().Get("source"), r.URL.Query().Get("tail")
	s, err := vm.Open()
	if err == nil && vm.ValidName(name) {
		_, err = s.Read(name)
	}
	if (err == nil && !vm.ValidName(name)) || clierr.Of(err) == clierr.UnknownInstance {
		apiJSON(w, http.StatusNotFound, apiError{clierr.UnknownInstance, fmt.Sprintf("no sandbox named %q", name)})
		return
	}
	if err != nil {
		apiJSON(w, http.StatusInternalServerError, apiError{clierr.Of(err), err.Error()})
		return
	}
	if lines, err := strconv.Atoi(tail); err != nil || lines < 0 || (source != "console" && source != "supervisor" && source != "android") {
		apiJSON(w, http.StatusBadRequest, apiError{clierr.InvalidInput, "use ?source=console|supervisor|android&tail=LINES"})
		return
	}
	dir, _ := s.Dir(name)
	if _, err := os.Stat(filepath.Join(dir, source+".log")); err != nil {
		apiJSON(w, http.StatusNotFound, apiError{clierr.InvalidInput, fmt.Sprintf("%s has no %s log yet", name, source)})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	out := flushWriter{w, http.NewResponseController(w)}
	if out.flush.Flush() != nil {
		return
	}
	_ = readLogs(r.Context(), dir, []string{"--source", source, "--tail", tail, "--follow"}, out, io.Discard)
}

// flushWriter sends each write to the browser at once.
type flushWriter struct {
	io.Writer
	flush *http.ResponseController
}

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.Writer.Write(p)
	if err == nil {
		err = f.flush.Flush()
	}
	return n, err
}
