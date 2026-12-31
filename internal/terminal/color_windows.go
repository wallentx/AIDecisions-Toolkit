package terminal

import "golang.org/x/sys/windows"

// Older consoles accept GetConsoleMode but print ANSI escapes literally.
// Leave the calling shell's console settings untouched.
func supportsColor(fd uintptr) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(fd), &mode) == nil && virtualTerminalEnabled(mode)
}

func virtualTerminalEnabled(mode uint32) bool {
	return mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0
}
