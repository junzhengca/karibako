//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const maxLogSnapshot = 2 << 20

func logText(data []byte) string {
	return strings.Map(func(r rune) rune {
		if (r < 32 && r != '\n' && r != '\t') || (r >= 127 && r <= 159) {
			return -1
		}
		return r
	}, string(data))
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
