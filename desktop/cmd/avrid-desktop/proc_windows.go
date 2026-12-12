//go:build windows

package main

import (
	"os/exec"
	"strconv"
	"syscall"
)

// shell is the command line s, run by cmd.
func shell(s string) *exec.Cmd {
	c := exec.Command("cmd")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: "/c " + s}
	return c
}

// group leaves c as it is: end and kill end its tree with taskkill.
func group(*exec.Cmd) {}

// alive is false: end and kill end c's tree whole.
func alive(*exec.Cmd) bool { return false }

func end(c *exec.Cmd) { exec.Command("taskkill", "/T", "/PID", strconv.Itoa(c.Process.Pid)).Run() }

func kill(c *exec.Cmd) {
	exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
}
