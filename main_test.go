//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/iotest"
)

type fakeFile struct {
	io.Reader
	closeErr error
	closed   bool
}

func (f *fakeFile) Close() error {
	f.closed = true
	return f.closeErr
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) {
	return 0, errors.New("write")
}

func TestRun(t *testing.T) {
	const help = `Copy an image file to the clipboard

Usage:
  napy [-h] [-v] <image>

Flags:
  -h, --help      help for napy
  -v, --version   version for napy
`

	tests := []struct {
		name       string
		args       []string
		cmdErr     error
		writeErr   bool
		canceled   bool
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "success", args: []string{"a"}, wantStdout: "image copied to clipboard\n"},
		{name: "usage error", wantCode: 1, wantStderr: "usage: napy [-h] [-v] <image>\n"},
		{name: "short version", args: []string{"-v"}, wantStdout: "napy version v1.2.3\n"},
		{name: "long version", args: []string{"--version"}, wantStdout: "napy version v1.2.3\n"},
		{
			name:       "completion is a file",
			args:       []string{"completion"},
			wantStdout: "image copied to clipboard\n",
		},
		{
			name:       "copy error",
			args:       []string{"a"},
			cmdErr:     errors.New("command"),
			wantCode:   1,
			wantStderr: "failed to copy image to clipboard: failed to run osascript: command\n",
		},
		{
			name:       "interrupted",
			args:       []string{"a"},
			cmdErr:     errors.New("signal: killed"),
			canceled:   true,
			wantCode:   1,
			wantStderr: "interrupted\n",
		},
		{
			name:       "write error",
			args:       []string{"a"},
			writeErr:   true,
			wantCode:   1,
			wantStderr: "image copied to clipboard, but failed to write message\nwrite\n",
		},
		{name: "short help", args: []string{"-h"}, wantStdout: help},
		{name: "long help", args: []string{"--help"}, wantStdout: help},
		{
			name:       "end of options",
			args:       []string{"--", "a"},
			wantStdout: "image copied to clipboard\n",
		},
		{
			name:       "unknown flag",
			args:       []string{"--x", "a"},
			wantCode:   1,
			wantStderr: "unknown flag: --x\nusage: napy [-h] [-v] <image>\n",
		},
		{
			name:       "option after operand",
			args:       []string{"a", "-h"},
			wantCode:   1,
			wantStderr: "usage: napy [-h] [-v] <image>\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := copier{
				abs: func(path string) (string, error) {
					return path, nil
				},
				stat: func(path string) (fs.FileInfo, error) {
					return fstest.MapFS{"a": {}, "completion": {}}.Stat(path)
				},
				open: func(path string) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("GIF89a")), nil
				},
				command: func(ctx context.Context, name string, args ...string) ([]byte, error) {
					return nil, tt.cmdErr
				},
			}
			var stdout, stderr strings.Builder

			var out io.Writer = &stdout
			if tt.writeErr {
				out = errWriter{}
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.canceled {
				cancel()
			}

			// @NOTE: cobra reads os.Args when given a nil slice.
			code := run(ctx, c, "v1.2.3", append([]string{}, tt.args...), out, &stderr)

			if code != tt.wantCode {
				t.Errorf("got code %d, want %d", code, tt.wantCode)
			}
			if got := stdout.String(); got != tt.wantStdout {
				t.Errorf("got stdout %q, want %q", got, tt.wantStdout)
			}
			if got := stderr.String(); got != tt.wantStderr {
				t.Errorf("got stderr %q, want %q", got, tt.wantStderr)
			}
		})
	}
}

func TestCopierCopy(t *testing.T) {
	const (
		png  = "\x89PNG\r\n\x1a\n"
		jpeg = "\xff\xd8\xff"
		gif  = "GIF89a"
	)
	var (
		errAbs     = errors.New("abs")
		errStat    = errors.New("stat")
		errOpen    = errors.New("open")
		errRead    = errors.New("read")
		errClose   = errors.New("close")
		errCommand = errors.New("command")
	)

	tests := []struct {
		name     string
		args     []string
		content  string
		absErr   error
		statErr  error
		mode     fs.FileMode
		openErr  error
		readErr  error
		closeErr error
		cmdErr   error
		cmdOut   string
		clipType string
		wantErr  error
		wantMsg  string
	}{
		{name: "png", args: []string{"a"}, content: png, clipType: "«class PNGf»"},
		{name: "jpeg", args: []string{"a"}, content: jpeg, clipType: "JPEG picture"},
		{name: "gif", args: []string{"a"}, content: gif, clipType: "GIF picture"},
		{
			name:     "larger than header",
			args:     []string{"a"},
			content:  png + strings.Repeat("a", 1024),
			clipType: "«class PNGf»",
		},
		{name: "no argument", wantErr: errUsage, wantMsg: "usage: napy [-h] [-v] <image>"},
		{
			name:    "too many arguments",
			args:    []string{"a", "b"},
			wantErr: errUsage,
			wantMsg: "usage: napy [-h] [-v] <image>",
		},
		{
			name:    "stat error",
			args:    []string{"a"},
			statErr: errStat,
			wantErr: errStat,
			wantMsg: "failed to read image file",
		},
		{
			name:    "named pipe",
			args:    []string{"a"},
			mode:    fs.ModeNamedPipe,
			wantMsg: "not a regular file: /abs/a",
		},
		{
			name:    "directory",
			args:    []string{"a"},
			mode:    fs.ModeDir,
			wantMsg: "not a regular file: /abs/a",
		},
		{
			name:    "abs error",
			args:    []string{"a"},
			absErr:  errAbs,
			wantErr: errAbs,
			wantMsg: "failed to resolve path",
		},
		{
			name:    "open error",
			args:    []string{"a"},
			openErr: errOpen,
			wantErr: errOpen,
			wantMsg: "failed to read image file",
		},
		{
			name:    "read error",
			args:    []string{"a"},
			readErr: errRead,
			wantErr: errRead,
			wantMsg: "failed to read image file",
		},
		{name: "empty", args: []string{"a"}, wantMsg: "unsupported format: text/plain"},
		{
			name:    "unsupported",
			args:    []string{"a"},
			content: "plain text",
			wantMsg: "unsupported format: text/plain",
		},
		{
			name:     "close error",
			args:     []string{"a"},
			content:  png,
			closeErr: errClose,
			wantErr:  errClose,
			wantMsg:  "failed to close image file",
		},
		{
			name:     "command error",
			args:     []string{"a"},
			content:  png,
			cmdErr:   errCommand,
			cmdOut:   "boom\n",
			clipType: "«class PNGf»",
			wantErr:  errCommand,
			wantMsg:  "failed to run osascript: command: boom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := &fakeFile{Reader: strings.NewReader(tt.content), closeErr: tt.closeErr}
			if tt.readErr != nil {
				file.Reader = iotest.ErrReader(tt.readErr)
			}
			opened := false
			var got []string
			c := copier{
				abs: func(path string) (string, error) {
					return "/abs/" + path, tt.absErr
				},
				stat: func(path string) (fs.FileInfo, error) {
					if path != "/abs/a" {
						t.Errorf("got stat path %q", path)
					}
					if tt.statErr != nil {
						return nil, tt.statErr
					}
					return fstest.MapFS{"a": {Mode: tt.mode}}.Stat("a")
				},
				open: func(path string) (io.ReadCloser, error) {
					if tt.mode != 0 {
						t.Error("non-regular file must not be opened")
					}
					if path != "/abs/a" {
						t.Errorf("got path %q", path)
					}
					if tt.openErr != nil {
						return nil, tt.openErr
					}
					opened = true
					return file, nil
				},
				command: func(ctx context.Context, name string, args ...string) ([]byte, error) {
					if ctx != t.Context() {
						t.Error("context is not propagated")
					}
					got = append([]string{name}, args...)
					return []byte(tt.cmdOut), tt.cmdErr
				},
			}

			err := c.Copy(t.Context(), tt.args)

			if tt.wantMsg == "" && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if tt.wantMsg != "" && (err == nil || !strings.Contains(err.Error(), tt.wantMsg)) {
				t.Errorf("got error %v, want %q", err, tt.wantMsg)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Errorf("got error %v, want wrapped %v", err, tt.wantErr)
			}
			var want []string
			if tt.clipType != "" {
				want = []string{"osascript", "-e", fmt.Sprintf(script, tt.clipType), "/abs/a"}
			}
			if !slices.Equal(got, want) {
				t.Errorf("got command %q, want %q", got, want)
			}
			if opened != file.closed {
				t.Errorf("opened %v, closed %v", opened, file.closed)
			}
		})
	}
}
