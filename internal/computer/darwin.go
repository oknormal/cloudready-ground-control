//go:build darwin

package computer

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func look(ctx context.Context) protocol.Computer {
	version, _ := unix.Sysctl("kern.osproductversion")
	name, _ := unix.Sysctl("machdep.cpu.brand_string")
	cores, err := unix.SysctlUint32("hw.physicalcpu")
	if err != nil {
		cores = uint32(runtime.NumCPU())
	}
	c := protocol.Computer{System: mac(version), CPU: name, Cores: int(cores)}
	if runtime.GOARCH == "arm64" { // the chip is all of it, and has no memory of its own
		if name != "" {
			c.Graphics = []protocol.Graphics{{Name: tidy(name)}}
		}
	} else if out, err := says(ctx, longestProgram, "/usr/sbin/system_profiler", "-json", "SPDisplaysDataType"); err == nil {
		c.Graphics = displays(out)
	}
	return c
}

func memory() (total, used int64, err error) {
	size, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0, 0, err
	}
	page, err := unix.SysctlUint32("vm.pagesize")
	if err != nil {
		page = uint32(os.Getpagesize())
	}
	// Free are the pages that nobody uses, and those that macOS only keeps: what it read from files, and what programs said that they can do without.
	free := uint64(0)
	for _, name := range []string{"vm.page_free_count", "vm.page_pageable_external_count", "vm.page_purgeable_count"} {
		n, err := unix.SysctlUint32(name)
		if err != nil {
			return 0, 0, err
		}
		free += uint64(n) * uint64(page)
	}
	if free > size {
		return 0, 0, errors.New("the system doesn't say how much memory is in use")
	}
	return int64(size), int64(size - free), nil
}

func disk(folder string) (total, used int64, err error) {
	var s unix.Statfs_t
	if err := unix.Statfs(folder, &s); err != nil {
		return 0, 0, err
	}
	return int64(s.Blocks) * int64(s.Bsize), int64(s.Blocks-s.Bfree) * int64(s.Bsize), nil
}

// busy asks iostat, which is part of macOS, because the counts themselves can only be read with C. It writes one line about all the time since the start of
// the computer, and one about the time that it waited.
func busy(ctx context.Context, over time.Duration) (float64, error) {
	seconds := max(1, int(over.Round(time.Second)/time.Second))
	out, err := says(ctx, time.Duration(seconds)*time.Second+longestProgram, "/usr/sbin/iostat", "-C", "-n", "0", "-c", "2", "-w", strconv.Itoa(seconds))
	if err != nil {
		return 0, err
	}
	return unidle(out)
}
