//go:build windows

package realcenter

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// shellExecuteInfo mirrors SHELLEXECUTEINFOW in shellapi.h.
type shellExecuteInfo struct {
	size          uint32
	mask          uint32
	window        uintptr
	verb          *uint16
	file          *uint16
	parameters    *uint16
	directory     *uint16
	show          int32
	instance      uintptr
	idList        uintptr
	class         *uint16
	classKey      uintptr
	hotKey        uint32
	iconOrMonitor uintptr
	process       syscall.Handle
}

// startApplication starts a normal executable directly. XVoice.exe requests
// administrator privileges in its manifest; plain CreateProcess returns
// ERROR_ELEVATION_REQUIRED in that case, so fall back to the shell's "runas"
// verb, which shows the standard Windows UAC prompt. ShellExecuteEx gives a
// process handle, letting the update center keep tracking the real process.
func startApplication(executable, workingDir string) (int, func(), error) {
	cmd := exec.Command(executable)
	cmd.Dir = workingDir
	if err := cmd.Start(); err == nil {
		pid := cmd.Process.Pid
		return pid, func() { _ = cmd.Wait() }, nil
	} else {
		var errno syscall.Errno
		if !errors.As(err, &errno) || errno != syscall.Errno(740) {
			return 0, nil, err
		}
	}
	verb, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return 0, nil, err
	}
	file, err := syscall.UTF16PtrFromString(executable)
	if err != nil {
		return 0, nil, err
	}
	dir, err := syscall.UTF16PtrFromString(workingDir)
	if err != nil {
		return 0, nil, err
	}
	info := shellExecuteInfo{size: uint32(unsafe.Sizeof(shellExecuteInfo{})), mask: 0x00000040, verb: verb, file: file, directory: dir, show: 1}
	shell32 := syscall.NewLazyDLL("shell32.dll")
	result, _, callErr := shell32.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if result == 0 {
		if errors.Is(callErr, syscall.Errno(1223)) {
			return 0, nil, errors.New("已取消管理员授权")
		}
		if callErr != nil && callErr != syscall.Errno(0) {
			return 0, nil, fmt.Errorf("请求管理员权限失败: %w", callErr)
		}
		return 0, nil, errors.New("请求管理员权限失败")
	}
	if info.process == 0 {
		return 0, nil, errors.New("系统没有返回 XVoice 进程")
	}
	handle := windows.Handle(info.process)
	pid, err := windows.GetProcessId(handle)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return 0, nil, err
	}
	return int(pid), func() {
		_, _ = windows.WaitForSingleObject(handle, windows.INFINITE)
		_ = windows.CloseHandle(handle)
	}, nil
}
