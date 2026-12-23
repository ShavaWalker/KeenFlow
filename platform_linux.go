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

func syncUpdateTree(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, _, errno := syscall.Syscall(syscall.SYS_SYNCFS, f.Fd(), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
func secureUpdateFile(path string, executable bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 ||
		(executable && info.Mode().Perm()&0111 == 0) {
		return errors.New("Файл обновления должен принадлежать root и быть защищён от записи")
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return err
	}
	d, ok := dir.Sys().(*syscall.Stat_t)
	if !ok || d.Uid != 0 || !dir.IsDir() || dir.Mode().Perm()&0022 != 0 {
		return errors.New("Каталог обновления должен быть защищён от записи")
	}
	return nil
}
func lockUpdate(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func detachUpdate(cmd *exec.Cmd, lock *os.File) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.ExtraFiles = []*os.File{lock}
	return nil
}
func inheritedUpdateLock(path string) error {
	var a syscall.Stat_t
	b, err := os.Stat(path)
	if syscall.Fstat(3, &a) != nil || err != nil {
		return errors.New("Нет блокировки обновления")
	}
	st, ok := b.Sys().(*syscall.Stat_t)
	if !ok || a.Dev != st.Dev || a.Ino != st.Ino {
		return errors.New("Некорректная блокировка обновления")
	}
	if err := syscall.Flock(3, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	// Service commands must not inherit the lock.
	syscall.CloseOnExec(3)
	return nil
}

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
