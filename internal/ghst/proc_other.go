//go:build !unix

package ghst

import "os/exec"

func detach(*exec.Cmd) {}

func interrupt(cmd *exec.Cmd) error {
	return cmd.Process.Kill()
}
