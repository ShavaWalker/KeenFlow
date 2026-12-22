package main

import (
	"os"
	"syscall"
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
