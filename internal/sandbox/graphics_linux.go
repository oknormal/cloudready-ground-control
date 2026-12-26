package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"
)

// Graphics says whether this computer has a graphics card that agents could use, and whether the sandbox closes it unless Config.Graphics is set.
func Graphics() (there, closes bool) { return len(cards()) > 0, true }

// cards are the files of the graphics cards that programs need for rendering and computing, as far as this user can open them. The other files of a card
// also set what a screen shows, and stay closed: /dev/dri/card* and /dev/nvidia-modeset.
func cards() (list []string) {
	for _, name := range []string{"/dev/dri/renderD[0-9]*", "/dev/nvidia[0-9]*", "/dev/nvidiactl", "/dev/nvidia-uvm", "/dev/nvidia-uvm-tools"} {
		found, _ := filepath.Glob(name)
		for _, file := range found {
			if info, err := os.Lstat(file); err == nil && info.Mode()&os.ModeCharDevice != 0 && unix.Access(file, unix.R_OK|unix.W_OK) == nil {
				list = append(list, file)
			}
		}
	}
	return list
}

// graphics opens the cards. The files are only for the outer box, because the inner one gets the /dev of that. What says which card it is, is for both: the
// drivers of Mesa look for that in /sys, which is closed otherwise. Those of NVIDIA only need /proc, which is there.
func graphics() (devices, both []mount) {
	for _, file := range cards() {
		devices = append(devices, mount{"--dev-bind", file, file})
		var info unix.Stat_t
		if filepath.Dir(file) != "/dev/dri" || unix.Stat(file, &info) != nil {
			continue
		}
		named := fmt.Sprintf("/sys/dev/char/%d:%d", unix.Major(info.Rdev), unix.Minor(info.Rdev))
		node, err := filepath.EvalSymlinks(named)
		if err != nil {
			continue
		}
		card, err := filepath.EvalSymlinks(filepath.Join(node, "device"))
		if err != nil {
			continue
		}
		both = append(both, mount{"--symlink", node, named}, mount{"--symlink", card, filepath.Join(node, "device")})
		if kind, err := filepath.EvalSymlinks(filepath.Join(card, "subsystem")); err == nil {
			both = append(both, mount{"--symlink", kind, filepath.Join(card, "subsystem")})
		}
		for _, name := range []string{"uevent", "vendor", "device", "subsystem_vendor", "subsystem_device", "revision", "class", "config"} {
			if name := filepath.Join(card, name); exists(name) {
				both = append(both, mount{"--ro-bind", name, name})
			}
		}
		for _, name := range []string{"dev", "uevent"} {
			both = append(both, mount{"--ro-bind", filepath.Join(node, name), filepath.Join(node, name)})
		}
	}
	// NixOS has its drivers there
	for _, name := range []string{"/run/opengl-driver", "/run/opengl-driver-32"} {
		if to, err := os.Readlink(name); err == nil {
			both = append(both, mount{"--symlink", to, name})
		}
	}
	return devices, slices.Clip(both)
}
