//go:build linux

package xray

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func attachChildLifetime(_ *exec.Cmd) {}

// startAndWaitWithLifetime pins a single OS thread across cmd.Start and cmd.Wait
// so Linux PR_SET_PDEATHSIG=SIGKILL fires only if Firehawk terminates unexpectedly
// (including SIGKILL/OOM), never from Go migrating the starting goroutine to a
// different OS thread that later exits.
func startAndWaitWithLifetime(cmd *exec.Cmd, onStarted func(), onExited func(error)) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL

	startErrCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		if err := cmd.Start(); err != nil {
			startErrCh <- err
			return
		}
		onStarted()
		startErrCh <- nil
		onExited(cmd.Wait())
	}()

	return <-startErrCh
}

// KillStrayXrayProcesses terminates orphaned xray child processes whose resolved
// executable path matches binaryPath (including "(deleted)" after an upgrade),
// so a prior crash or reparenting race cannot leave ports occupied.
func KillStrayXrayProcesses(binaryPath string) int {
	absTarget, err := filepath.Abs(binaryPath)
	if err != nil || absTarget == "" {
		return 0
	}
	self := os.Getpid()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	killed := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
		if err != nil {
			continue
		}
		cleanExe := strings.TrimSuffix(exe, " (deleted)")
		if cleanExe != absTarget {
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err == nil {
			killed++
		}
	}
	return killed
}
