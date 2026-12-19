//go:build !windows && !linux

package xray

import "os/exec"

func attachChildLifetime(_ *exec.Cmd) {}

func startAndWaitWithLifetime(cmd *exec.Cmd, onStarted func(), onExited func(error)) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	onStarted()
	go func() {
		onExited(cmd.Wait())
	}()
	return nil
}

// KillStrayXrayProcesses is a no-op outside Linux.
func KillStrayXrayProcesses(_ string) int { return 0 }
