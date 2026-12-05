//go:build !windows

package app

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func runChildPlatform(ctx context.Context, cmd *exec.Cmd) (int, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}

	if err := cmd.Start(); err != nil {
		return 1, err
	}

	pgid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	select {
	case err := <-waitCh:
		return exitCodeFromErr(err), err
	case <-ctx.Done():
		// Terminate the entire child process group cleanly, then force-kill if stubborn.
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case err := <-waitCh:
			return exitCodeFromErr(err), ctx.Err()
		case <-time.After(defaultChildKillGrace):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			err := <-waitCh
			return exitCodeFromErr(err), ctx.Err()
		}
	}
}
