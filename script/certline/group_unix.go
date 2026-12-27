// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build unix

package main

import (
	"os/exec"
	"syscall"
)

// ownGroup gives the command a process group and stops the group at the limit:
// the suite's node, devices and controllers are its children.
func ownGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
}

// groupAlive reports whether a process of the group is left.
func groupAlive(c *exec.Cmd) bool {
	return syscall.Kill(-c.Process.Pid, 0) == nil
}

// killGroup ends what a finished command left of its group.
func killGroup(c *exec.Cmd) {
	_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
}
