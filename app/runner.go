package app

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"time"
)

const defaultChildKillGrace = 2 * time.Second

// ChildSpec describes a wrapped subprocess to launch under MockForge.
type ChildSpec struct {
	Args   []string
	Env    []string
	Dir    string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// RunChild launches the child command, forwards context cancellation to its process group
// or tree, and returns the child's exit code cleanly.
func RunChild(ctx context.Context, spec ChildSpec) (int, error) {
	if len(spec.Args) == 0 {
		return 1, errors.New("child command args must not be empty")
	}

	cmd := exec.Command(spec.Args[0], spec.Args[1:]...)
	cmd.Env = spec.Env
	cmd.Dir = spec.Dir
	cmd.Stdin = spec.Stdin
	cmd.Stdout = spec.Stdout
	cmd.Stderr = spec.Stderr

	return runChildPlatform(ctx, cmd)
}

func exitCodeFromErr(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return 1
}
