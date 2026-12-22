//go:build !linux

package main

import (
	"os"
	"os/exec"
)

func keepOwner(_ *os.File, _ string) error { return nil }
func openDemo() {
	_ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", "http://127.0.0.1:8787/").Run()
}
