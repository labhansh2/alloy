//go:build !unix

package stdio

import "os/exec"

func prepare(*exec.Cmd) {}
func cleanup(*exec.Cmd) {}
