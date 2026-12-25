//go:build !windows

package stream

import "os/exec"

func hideCommandWindow(_ *exec.Cmd) {}
