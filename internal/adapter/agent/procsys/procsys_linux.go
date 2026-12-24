package procsys

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// keptFlags は、読むだけの指定を外すときに残す、/proc の mount の指定。
const keptFlags = unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC

// MakeWritable は、sysctl の name のファイルを書けるようにする。もう書けるなら何もしない。
func MakeWritable(name string) error {
	file, err := Path(name)
	if err != nil {
		return err
	}
	var st unix.Statfs_t
	if err := unix.Statfs(file, &st); err != nil {
		return fmt.Errorf("procsys: stat %s: %w", file, err)
	}
	if st.Flags&unix.ST_RDONLY == 0 {
		return nil
	}
	if err := unix.Mount(file, file, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("procsys: bind %s: %w", file, err)
	}
	if err := unix.Mount("", file, "", unix.MS_REMOUNT|unix.MS_BIND|keptFlags, ""); err != nil {
		return fmt.Errorf("procsys: remount %s for writing: %w", file, err)
	}
	return nil
}
