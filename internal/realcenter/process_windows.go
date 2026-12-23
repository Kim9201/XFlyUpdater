//go:build windows

package realcenter

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// executableRunning also detects an XVoice process started outside the
// updater. Removing or replacing files underneath a running executable would
// either fail halfway or leave a broken installation.
func executableRunning(executable string) bool {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return false
	}
	want := strings.ToLower(executable)
	for {
		handle, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if openErr == nil {
			buf := make([]uint16, 32768)
			size := uint32(len(buf))
			queryErr := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size)
			_ = windows.CloseHandle(handle)
			if queryErr == nil && strings.EqualFold(windows.UTF16ToString(buf[:size]), want) {
				return true
			}
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			return false
		}
	}
}
