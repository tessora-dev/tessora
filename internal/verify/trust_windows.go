package verify

import (
	"os"
	"syscall"
)

// Open the leaf itself. Refuse reparse points and multiple names on the
// handle used for reading. Do not share writes or deletion during intake.
func openTrustFile(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func singleTrustLink(file *os.File, _ os.FileInfo) bool {
	h := syscall.Handle(file.Fd())
	kind, err := syscall.GetFileType(h)
	if err != nil || kind != syscall.FILE_TYPE_DISK {
		return false
	}
	var info syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(h, &info) == nil && info.NumberOfLinks == 1 &&
		info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0
}
