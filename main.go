//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
)

// @NOTE: Do not embed the path into the script; pass it via argv to avoid AppleScript injection.
const script = `on run argv
	set the clipboard to (read (POSIX file (item 1 of argv)) as %s)
end run`

var clipboardTypes = map[string]string{
	"image/png":  "«class PNGf»",
	"image/jpeg": "JPEG picture",
	"image/gif":  "GIF picture",
}

var errUsage = errors.New("usage: napy <image>")

type copier struct {
	abs     func(path string) (string, error)
	stat    func(path string) (fs.FileInfo, error)
	open    func(path string) (io.ReadCloser, error)
	command func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, newCopier(), os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func newCopier() copier {
	return copier{
		abs:  filepath.Abs,
		stat: os.Stat,
		open: func(path string) (io.ReadCloser, error) {
			file, err := os.Open(path)
			if err != nil {
				return nil, err
			}
			return file, nil
		},
		command: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
	}
}

func run(ctx context.Context, c copier, args []string, stdout, stderr io.Writer) int {
	out, msg, code := stdout, "image copied to clipboard", 0
	if err := c.Copy(ctx, args); err != nil {
		out, code = stderr, 1
		switch {
		case errors.Is(err, errUsage):
			msg = err.Error()
		case errors.Is(err, context.Canceled):
			msg = "interrupted"
		default:
			msg = "failed to copy image to clipboard: " + err.Error()
		}
	}
	if _, err := fmt.Fprintln(out, msg); err != nil {
		return 1
	}
	return code
}

func (c copier) Copy(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errUsage
	}

	path, err := c.abs(args[0])
	if err != nil {
		return fmt.Errorf("failed to resolve path: %w", err)
	}

	clipType, err := c.detectType(path)
	if err != nil {
		return err
	}

	out, err := c.command(ctx, "osascript", "-e", fmt.Sprintf(script, clipType), path)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("interrupted while running osascript: %w", ctxErr)
		}
		if detail := strings.TrimSpace(string(out)); detail != "" {
			err = fmt.Errorf("%w: %s", err, detail)
		}
		return fmt.Errorf("failed to run osascript: %w", err)
	}
	return nil
}

func (c copier) detectType(path string) (_ string, retErr error) {
	// @NOTE: Do not open before this check; opening a FIFO blocks and ignores Ctrl+C.
	info, err := c.stat(path)
	if err != nil {
		return "", fmt.Errorf("failed to read image file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file: %s", path)
	}

	file, err := c.open(path)
	if err != nil {
		return "", fmt.Errorf("failed to read image file: %w", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("failed to close image file: %w", err))
		}
	}()

	header := make([]byte, 512)
	n, err := io.ReadFull(file, header)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", fmt.Errorf("failed to read image file: %w", err)
	}

	mime := http.DetectContentType(header[:n])
	clipType, ok := clipboardTypes[mime]
	if !ok {
		return "", fmt.Errorf("unsupported format: %s (only PNG, JPEG, and GIF)", mime)
	}
	return clipType, nil
}
