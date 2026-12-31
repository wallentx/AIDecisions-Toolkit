package terminal

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsOutputMode(t *testing.T) {
	const legacy = windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_WRAP_AT_EOL_OUTPUT
	if virtualTerminalEnabled(legacy) || !virtualTerminalEnabled(legacy|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) {
		t.Fatal("Windows color requires virtual terminal processing")
	}
}
