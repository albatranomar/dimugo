package main

import (
	"bufio"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var consoleProcesses = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")

// keepWindowOpen waits for Enter if the bot was started by double-clicking it.
// Its window would otherwise close before anyone could read the error.
func keepWindowOpen() {
	var ids [2]uint32
	n, _, _ := consoleProcesses.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	if n != 1 { // started from a terminal, which is in the list too, or without a window
		return
	}
	fmt.Fprint(os.Stderr, "\nPress Enter to close this window.")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}
