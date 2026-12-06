package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRunChildSuccessAndExitCodeParity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses /bin/sh")
	}

	var stdout bytes.Buffer
	code, err := RunChild(context.Background(), ChildSpec{
		Args:   []string{"/bin/sh", "-c", "printf hello-wrap"},
		Env:    os.Environ(),
		Stdout: &stdout,
	})
	if err != nil {
		t.Fatalf("RunChild(success) failed: %v", err)
	}
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d", code)
	}
	if strings.TrimSpace(stdout.String()) != "hello-wrap" {
		t.Fatalf("unexpected stdout %q", stdout.String())
	}

	code, err = RunChild(context.Background(), ChildSpec{
		Args: []string{"/bin/sh", "-c", "exit 42"},
		Env:  os.Environ(),
	})
	if err == nil {
		t.Fatal("expected non-nil error for exit 42")
	}
	if code != 42 {
		t.Fatalf("expected mirrored exit code 42, got %d", code)
	}
}

func TestRunChildCancelTerminatesProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process group test uses /bin/sh")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := RunChild(ctx, ChildSpec{
		Args: []string{"/bin/sh", "-c", "sleep 30"},
		Env:  os.Environ(),
	})
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on cancelled child, got %v", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("child cancellation took too long (%v)", elapsed)
	}
}
