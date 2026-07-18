package main

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestPrepareChildCommandSetsParentDeathSignal(t *testing.T) {
	cmd := exec.Command("true")
	prepareChildCommand(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr is nil")
	}
	if cmd.SysProcAttr.Pdeathsig != syscall.SIGTERM {
		t.Fatalf("Pdeathsig=%v want %v", cmd.SysProcAttr.Pdeathsig, syscall.SIGTERM)
	}
}
