//go:build windows

package realcenter

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// executableVersion reads the ProductVersion string from the executable's
// version resource. XVoice can be placed in any user-chosen folder, so its
// version must not depend on the directory name supplied by the user.
func executableVersion(path string) string {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return ""
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return ""
	}
	for _, lang := range []string{"040904b0", "040904e4", "080404b0", "000004b0"} {
		var ptr unsafe.Pointer
		var n uint32
		if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\StringFileInfo\`+lang+`\ProductVersion`, unsafe.Pointer(&ptr), &n); err == nil && ptr != nil {
			v := strings.TrimSpace(windows.UTF16PtrToString((*uint16)(ptr)))
			if i := strings.IndexAny(v, "+- "); i >= 0 {
				v = v[:i]
			}
			if v != "" {
				return v
			}
		}
	}
	return ""
}
