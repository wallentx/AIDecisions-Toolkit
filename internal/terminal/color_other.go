//go:build !windows

package terminal

import "golang.org/x/term"

func supportsColor(fd uintptr) bool {
	return term.IsTerminal(int(fd))
}
