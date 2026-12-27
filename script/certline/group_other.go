// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build !unix

package main

import "os/exec"

// The suite does not run here (run-cert.sh is a bash script); lint and check do.
func ownGroup(*exec.Cmd)        {}
func killGroup(*exec.Cmd)       {}
func groupAlive(*exec.Cmd) bool { return false }
