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
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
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

var (
	errUsage  = errors.New("usage: napy [-h] [-v] <image>")
	errReport = errors.New("image copied to clipboard, but failed to write message")
)

type copier struct {
	abs     func(path string) (string, error)
	stat    func(path string) (fs.FileInfo, error)
	open    func(path string) (io.ReadCloser, error)
	command func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	version := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		version = info.Main.Version
	}
	code := run(ctx, newCopier(), version, os.Args[1:], os.Stdout, os.Stderr)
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

func run(
	ctx context.Context,
	c copier,
	version string,
	args []string,
	stdout, stderr io.Writer,
) int {
	cmd := newCommand(c, version)
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	err := cmd.ExecuteContext(ctx)
	if err == nil {
		return 0
	}

	var msg string
	switch {
	case errors.Is(err, errUsage), errors.Is(err, errReport):
		msg = err.Error()
	case errors.Is(err, context.Canceled):
		msg = "interrupted"
	default:
		msg = "failed to copy image to clipboard: " + err.Error()
	}
	if _, err := fmt.Fprintln(stderr, msg); err != nil {
		return 1
	}
	return 1
}

func newCommand(c copier, version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:                   "napy [-h] [-v] <image>",
		Version:               version,
		Short:                 "Copy an image file to the clipboard",
		DisableFlagsInUseLine: true,
		SilenceErrors:         true,
		SilenceUsage:          true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := c.Copy(cmd.Context(), args); err != nil {
				return err
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "image copied to clipboard"); err != nil {
				return errors.Join(errReport, err)
			}
			return nil
		},
	}
	// @NOTE: Without this, a "completion" argument runs cobra's subcommand instead of naming a file.
	cmd.CompletionOptions.DisableDefaultCmd = true
	// @NOTE: POSIX requires options to precede operands.
	cmd.Flags().SetInterspersed(false)
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return errors.Join(err, errUsage)
	})
	return cmd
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
