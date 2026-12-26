//go:build linux

package computer

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func look(ctx context.Context) protocol.Computer {
	release, err := os.ReadFile("/etc/os-release")
	if err != nil {
		release, _ = os.ReadFile("/usr/lib/os-release")
	}
	info, _ := os.ReadFile("/proc/cpuinfo")
	c := protocol.Computer{System: system(string(release)), Graphics: graphics(ctx, "/")}
	c.CPU, c.Cores = processors(string(info))
	return c
}

// system gives a name such as "Ubuntu 24.04", from the content of /etc/os-release.
func system(release string) string {
	value := map[string]string{}
	for line := range strings.Lines(release) {
		if name, is, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			value[name] = strings.Trim(is, `"'`)
		}
	}
	name := strings.TrimSuffix(cmp.Or(value["NAME"], "Linux"), " GNU/Linux")
	return strings.TrimSpace(name + " " + value["VERSION_ID"])
}

// processors gives the name of the first one and how many cores there are, from the content of /proc/cpuinfo. Where it doesn't say which of them share a core,
// as on ARM, each is one.
func processors(info string) (name string, cores int) {
	all, real, sure := 0, map[string]bool{}, true
	for one := range strings.SplitSeq(info, "\n\n") {
		value := map[string]string{}
		for line := range strings.Lines(one) {
			if key, is, ok := strings.Cut(line, ":"); ok {
				value[strings.TrimSpace(key)] = strings.TrimSpace(is)
			}
		}
		if _, ok := value["processor"]; !ok {
			continue
		}
		all++
		name = cmp.Or(name, value["model name"])
		id, ok := value["core id"]
		sure = sure && ok
		real[value["physical id"]+"/"+id] = true
	}
	if sure {
		return name, len(real)
	}
	return name, all
}

func memory() (total, used int64, err error) {
	info, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	return inMemory(string(info))
}

func inMemory(info string) (total, used int64, err error) {
	total, free := int64(-1), int64(-1)
	for line := range strings.Lines(info) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, no := strconv.ParseInt(f[1], 10, 64)
		if no != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			free = n * 1024
		}
	}
	if total <= 0 || free < 0 || free > total {
		return 0, 0, errors.New("the system doesn't say how much memory is in use")
	}
	return total, total - free, nil
}

func disk(folder string) (total, used int64, err error) {
	var s unix.Statfs_t
	if err := unix.Statfs(folder, &s); err != nil {
		return 0, 0, err
	}
	size := int64(s.Frsize)
	if size == 0 {
		size = int64(s.Bsize)
	}
	return int64(s.Blocks) * size, int64(s.Blocks-s.Bfree) * size, nil
}

func busy(ctx context.Context, over time.Duration) (float64, error) {
	return between(ctx, over, func() (counted, error) {
		stat, err := os.ReadFile("/proc/stat")
		if err != nil {
			return counted{}, err
		}
		return count(string(stat))
	})
}

// count reads the first line of /proc/stat: user, nice, system, idle, iowait, irq, softirq and steal. What comes after those is in them already. A processor
// that waits for a disk does nothing, and one that was taken away from a virtual computer isn't free.
func count(stat string) (c counted, err error) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return counted{}, errors.New("the system doesn't say what its processors do")
	}
	for i, value := range f[1:min(len(f), 9)] {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return counted{}, err
		}
		if c.all += n; i != 3 && i != 4 {
			c.busy += n
		}
	}
	return c, nil
}

// ---- Graphics cards

// graphics looks for them below root. The driver of NVIDIA knows the names and the memory of its own. Without it, and for all others, the names are in lists.
func graphics(ctx context.Context, root string) []protocol.Graphics {
	list := ofDriver(ctx, root)
	known := len(list) > 0
	found, _ := filepath.Glob(filepath.Join(root, "sys/class/drm/card*/device/vendor"))
	slices.Sort(found)
	for _, at := range found {
		at = filepath.Dir(at)
		if !screens.MatchString(filepath.Base(filepath.Dir(at))) { // the others are the plugs of a card
			continue
		}
		vendor, device, revision := number(at, "vendor"), number(at, "device"), number(at, "revision")
		maker := makers[vendor]
		if maker == "" || maker == "NVIDIA" && known {
			continue
		}
		name := ""
		if maker == "AMD" {
			name = ofAMD(filepath.Join(root, "usr/share/libdrm/amdgpu.ids"), device, revision)
		}
		if name == "" {
			name = ofPCI([]string{filepath.Join(root, "usr/share/misc/pci.ids"), filepath.Join(root, "usr/share/hwdata/pci.ids")}, vendor, device)
		}
		size, _ := os.ReadFile(filepath.Join(at, "mem_info_vram_total")) // only the driver of AMD has it
		bytes, _ := strconv.ParseInt(strings.TrimSpace(string(size)), 10, 64)
		list = append(list, protocol.Graphics{Name: card(maker, name), Memory: bytes})
	}
	return list
}

var screens = regexp.MustCompile(`^card\d+$`)

// number reads one such as 0x10de.
func number(folder, name string) string {
	data, _ := os.ReadFile(filepath.Join(folder, name))
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(string(data)), "0x"))
}

func ofDriver(ctx context.Context, root string) []protocol.Graphics {
	at, _ := filepath.Glob(filepath.Join(root, "proc/driver/nvidia/gpus/*/information"))
	if len(at) == 0 {
		return nil
	}
	if out, err := says(ctx, longestProgram, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits"); err == nil {
		if list := ofNVIDIA(out); len(list) > 0 {
			return list
		}
	}
	var list []protocol.Graphics
	for _, file := range at {
		data, _ := os.ReadFile(file)
		for line := range strings.Lines(string(data)) {
			if name, ok := strings.CutPrefix(line, "Model:"); ok && tidy(name) != "" {
				list = append(list, protocol.Graphics{Name: card("NVIDIA", name)})
			}
		}
	}
	return list
}

// ofNVIDIA reads lines such as "NVIDIA GeForce RTX 4090, 24564". The memory is in MiB, and isn't a number for a card that shares that of the computer.
func ofNVIDIA(out string) (list []protocol.Graphics) {
	for line := range strings.Lines(out) {
		i := strings.LastIndex(line, ",")
		if i < 0 || tidy(line[:i]) == "" {
			continue
		}
		size, err := strconv.ParseInt(strings.TrimSpace(line[i+1:]), 10, 32)
		if err != nil {
			size = 0
		}
		list = append(list, protocol.Graphics{Name: card("NVIDIA", line[:i]), Memory: size << 20})
	}
	return list
}

// ofAMD looks in the list of the driver, with lines such as "73BF,	C1,	AMD Radeon RX 6800 XT".
func ofAMD(file, device, revision string) (name string) {
	lines(file, func(line string) bool {
		f := strings.SplitN(line, ",", 3)
		if len(f) == 3 && strings.EqualFold(strings.TrimSpace(f[0]), device) && strings.EqualFold(strings.TrimSpace(f[1]), revision) {
			name = f[2]
		}
		return name == ""
	})
	return name
}

// ofPCI looks in the list of all devices. People know the name in brackets, such as in "AD102 [GeForce RTX 4090]", and not the one of the chip.
func ofPCI(files []string, vendor, device string) (name string) {
	for _, file := range files {
		in := false
		lines(file, func(line string) bool {
			switch {
			case line == "" || line[0] == '#' || strings.HasPrefix(line, "\t\t"):
			case line[0] != '\t':
				if in {
					return false
				}
				in = strings.HasPrefix(line, vendor+" ")
			case in && strings.HasPrefix(line, "\t"+device+" "):
				if from, to := strings.LastIndex(line, "["), strings.LastIndex(line, "]"); from >= 0 && from < to {
					name = line[from+1 : to]
				}
				return false
			}
			return true
		})
		if name != "" {
			break
		}
	}
	return name
}

// lines reads a file for as long as more says so.
func lines(file string, more func(string) bool) {
	f, err := os.Open(file)
	if err != nil {
		return
	}
	defer f.Close()
	for s := bufio.NewScanner(io.LimitReader(f, 16<<20)); s.Scan() && more(s.Text()); {
	}
}
