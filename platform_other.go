//go:build !linux

package main

import (
	"errors"
	"os"
	"os/exec"
)

func syncUpdateTree(_ string) error              { return nil }
func secureUpdateFile(_ string, _ bool) error    { return errors.New("Linux required") }
func lockUpdate(_ string) (*os.File, error)      { return nil, errors.New("Linux required") }
func detachUpdate(_ *exec.Cmd, _ *os.File) error { return errors.New("Linux required") }
func inheritedUpdateLock(_ string) error         { return errors.New("Linux required") }

func secureProbeParent(_ string) error { return errors.New("Linux required") }

func keepOwner(_ *os.File, _ string) error            { return nil }
func prepareProbeDir(_, _ string) error               { return errors.New("Linux required") }
func prepareProbeFile(_, _ string) error              { return errors.New("Linux required") }
func prepareProbeProcess(_ string, _ *exec.Cmd) error { return errors.New("Linux required") }
func stopProbeProcess(_ *exec.Cmd, _ <-chan error)    {}
func openDemo() {
	_ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", "http://127.0.0.1:8787/").Run()
}
