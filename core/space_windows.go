package core

import "golang.org/x/sys/windows"

func freeBytes(path string) (int64, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var free uint64
	err = windows.GetDiskFreeSpaceEx(ptr, &free, nil, nil)
	return int64(free), err
}
