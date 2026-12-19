//go:build linux

package xray

import (
	"os/exec"
	"testing"
	"time"
)

func TestLinuxStartAndWaitWithLifetimeDoesNotKillPrematurely(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	started := make(chan struct{})
	exited := make(chan error, 1)

	if err := startAndWaitWithLifetime(cmd, func() {
		close(started)
	}, func(err error) {
		exited <- err
	}); err != nil {
		t.Fatalf("startAndWaitWithLifetime failed: %v", err)
	}
	<-started

	// Confirm the child stays alive while the parent process is alive (no premature Pdeathsig).
	select {
	case err := <-exited:
		t.Fatalf("child exited prematurely: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	_ = cmd.Process.Kill()
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("child did not exit after Kill")
	}
}

func TestKillStrayXrayProcessesIgnoresNonMatchingPath(t *testing.T) {
	if killed := KillStrayXrayProcesses("/nonexistent/firehawk-xray-binary-check"); killed != 0 {
		t.Fatalf("expected 0 killed for nonexistent path, got %d", killed)
	}
}
