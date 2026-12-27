//go:build windows

// proc_windows.go: Windows 平台进程组空实现。

package core

import "os/exec"

func configureProcessGroup(cmd *exec.Cmd) {}
