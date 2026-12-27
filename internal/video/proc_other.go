//go:build !windows

package video

import "os/exec"

func hide(*exec.Cmd) {}

func hideBackground(*exec.Cmd) {}
