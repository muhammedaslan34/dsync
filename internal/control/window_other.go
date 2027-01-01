//go:build !windows

package control

import (
	"os/exec"
	"syscall"
	"time"
)

func hideWindow(*exec.Cmd) {}

// detach puts the process in its own session, so it isn't stopped along
// with dsync.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// ownGroup gives the process its own group, so stopProcess reaches what it
// starts too: as a Flatpak, Moonlight is a grandchild.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// stopProcess asks the process and its children to quit, and ends them if
// they haven't after a few seconds.
func stopProcess(cmd *exec.Cmd, done <-chan struct{}) {
	group := -cmd.Process.Pid
	syscall.Kill(group, syscall.SIGTERM)
	for range 50 {
		if syscall.Kill(group, 0) != nil {
			break // nobody left in the group
		}
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(group, syscall.SIGKILL)
	<-done
}
