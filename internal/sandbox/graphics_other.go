//go:build !linux

package sandbox

import "runtime"

// Graphics says whether this computer has a graphics card that agents could use, and whether the sandbox closes it unless Config.Graphics is set. Every Mac
// has one. The sandbox of Windows has nothing that closes it by itself, only one for everything that draws, without which many programs don't start.
func Graphics() (there, closes bool) {
	return runtime.GOOS == "darwin" || runtime.GOOS == "windows", runtime.GOOS == "darwin"
}
