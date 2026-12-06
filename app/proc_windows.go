//go:build windows

package app

import (
	"context"
	"os/exec"
	"syscall"
)

const createNewProcessGroup = 0x00000200

func runChildPlatform(ctx context.Context, cmd *exec.Cmd) (int, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup,
	}

	if err := cmd.Start(); err != nil {
		return 1, err
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	select {
	case err := <-waitCh:
		return exitCodeFromErr(err), err
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		err := <-waitCh
		return exitCodeFromErr(err), ctx.Err()
	}
}
