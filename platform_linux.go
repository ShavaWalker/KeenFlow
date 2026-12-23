package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func keepOwner(f *os.File, path string) error {
	if info, e := os.Stat(path); e == nil {
		st := info.Sys().(*syscall.Stat_t)
		return f.Chown(int(st.Uid), int(st.Gid))
	} else if !os.IsNotExist(e) {
		return e
	}
	return nil
}
func openDemo() {}

func secureProbeParent(base string) error {
	for _, path := range []string{base, filepath.Join(base, "var"), filepath.Join(base, "var/lib")} {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.IsDir() || st.Uid != 0 || info.Mode().Perm()&0022 != 0 {
			return errors.New("unsafe probe directory")
		}
	}
	return nil
}

func probeIdentity(base string) (uint32, uint32, error) {
	for _, path := range []string{filepath.Join(base, "etc/passwd"), "/etc/passwd"} {
		for _, line := range strings.Split(read(path), "\n") {
			f := strings.Split(line, ":")
			if len(f) >= 4 && f[0] == "xkeen" {
				uid, e1 := strconv.ParseUint(f[2], 10, 32)
				gid, e2 := strconv.ParseUint(f[3], 10, 32)
				if e1 == nil && e2 == nil {
					return uint32(uid), uint32(gid), nil
				}
			}
		}
	}
	return 0, 0, errors.New("xkeen user not found")
}
func probeGroup(base string) (int, error) {
	_, gid, err := probeIdentity(base)
	return int(gid), err
}
func prepareProbeDir(base, dir string) error {
	gid, err := probeGroup(base)
	if err != nil {
		return err
	}
	if err = os.Chown(dir, -1, gid); err != nil {
		return err
	}
	return os.Chmod(dir, 0770)
}
func prepareProbeFile(base, file string) error {
	gid, err := probeGroup(base)
	if err != nil {
		return err
	}
	if err = os.Chown(file, -1, gid); err != nil {
		return err
	}
	return os.Chmod(file, 0640)
}
func prepareProbeProcess(base string, cmd *exec.Cmd) error {
	uid, gid, err := probeIdentity(base)
	if err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM,
		Credential: &syscall.Credential{Uid: uid, Gid: gid}}
	return nil
}
func stopProbeProcess(cmd *exec.Cmd, exited <-chan error) {
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(time.Second):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-exited
	}
}
