//go:build !unix

package runner

import "os/exec"

// isolateGroup has no process group to set up here: cancelling the context
// kills the command alone, which is exec's default.
func isolateGroup(*exec.Cmd) {}

func leadSession(*exec.Cmd) {}

func killGroup(int) {}

func relayInterrupt(int) (stop func()) { return func() {} }
