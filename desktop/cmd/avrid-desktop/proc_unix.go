//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// shell is the command line s, run by the shell.
func shell(s string) *exec.Cmd { return exec.Command("sh", "-c", s) }

// group has c start a process group of its own, which end and kill
// signal whole: npm's children with it.
func group(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func end(c *exec.Cmd) { syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }

func kill(c *exec.Cmd) { syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }

// alive reports whether a process of c's group is left.
func alive(c *exec.Cmd) bool { return syscall.Kill(-c.Process.Pid, 0) == nil }
