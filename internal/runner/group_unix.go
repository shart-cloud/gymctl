//go:build unix

package runner

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// isolateGroup starts cmd as the leader of a new process group and makes
// cancelling its context kill that whole group.
func isolateGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// A session leader (a command started on its own terminal) already
	// leads a group, and may not be moved into another.
	if !cmd.SysProcAttr.Setsid {
		cmd.SysProcAttr.Setpgid = true
		cmd.SysProcAttr.Pgid = 0
	}
	cmd.Cancel = func() error {
		killGroup(cmd.Process.Pid)
		return cmd.Process.Kill()
	}
}

// leadSession marks cmd as the leader of a new session, which a command
// started on its own terminal becomes.
func leadSession(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}

// killGroup kills every process left in the group led by pid.
func killGroup(pid int) {
	if pid > 1 {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
}

// relayInterrupt kills the group led by pid when gymctl is interrupted or
// told to terminate. The group no longer shares the terminal's foreground
// group, so Ctrl+C would otherwise end gymctl and leave the command running.
// The signal is then delivered to gymctl again so that it ends as it would
// have without the relay. The returned function stops the relay.
func relayInterrupt(pid int) (stop func()) {
	var watched []os.Signal
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(sig) {
			watched = append(watched, sig)
		}
	}
	if len(watched) == 0 {
		return func() {}
	}
	signals := make(chan os.Signal, 1)
	done := make(chan struct{})
	finished := make(chan struct{})
	signal.Notify(signals, watched...)
	go func() {
		defer close(finished)
		select {
		case sig := <-signals:
			killGroup(pid)
			signal.Stop(signals)
			if number, ok := sig.(syscall.Signal); ok {
				_ = syscall.Kill(os.Getpid(), number)
			}
		case <-done:
			signal.Stop(signals)
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}
