// Command xflyupdater-demo-runner is the harmless synthetic product executable used
// by the local prototype. It opens a native confirmation window showing which
// installed version the update manager launched. It does not use the network.
package main

import (
	"flag"
	"fmt"
	"syscall"
	"unsafe"
)

func main() {
	name := flag.String("name", "XFS 演示产品", "display name")
	version := flag.String("version", "未知", "installed version")
	flag.Parse()

	text := fmt.Sprintf("%s 已启动\n\n当前运行版本：%s\n\n这是 XFlyUpdater的合成演示程序，\n用来确认“启动”打开的是当前生效版本。\n关闭此窗口即可退出。", *name, *version)
	title := *name + " · 演示运行中"
	text16, _ := syscall.UTF16PtrFromString(text)
	title16, _ := syscall.UTF16PtrFromString(title)
	user32 := syscall.NewLazyDLL("user32.dll")
	proc := user32.NewProc("MessageBoxW")
	const mbOK = 0x00000000
	const mbIconInformation = 0x00000040
	const mbSetForeground = 0x00010000
	_, _, _ = proc.Call(0, uintptr(unsafe.Pointer(text16)), uintptr(unsafe.Pointer(title16)), mbOK|mbIconInformation|mbSetForeground)
}
