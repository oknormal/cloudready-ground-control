//go:build linux

package computer

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestNamesOfSystems(t *testing.T) {
	for release, want := range map[string]string{
		"PRETTY_NAME=\"Ubuntu 24.04.3 LTS\"\nNAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\n": "Ubuntu 24.04",
		"NAME=\"Debian GNU/Linux\"\nVERSION_ID='12'\n":                                "Debian 12",
		"NAME=\"Fedora Linux\"\nVERSION_ID=43\n":                                      "Fedora Linux 43",
		"NAME=\"Arch Linux\"\n":                                                       "Arch Linux",
		"":                                                                            "Linux",
	} {
		if got := system(release); got != want {
			t.Errorf("%q, and not %q", got, want)
		}
	}
}

func TestCores(t *testing.T) {
	// Two cores with two threads each
	name, cores := processors("processor\t: 0\nmodel name\t: One\nphysical id\t: 0\ncore id\t\t: 0\n\nprocessor\t: 1\nmodel name\t: One\nphysical id\t: 0\ncore id\t\t: 1\n\n" +
		"processor\t: 2\nmodel name\t: One\nphysical id\t: 0\ncore id\t\t: 0\n\nprocessor\t: 3\nmodel name\t: One\nphysical id\t: 0\ncore id\t\t: 1\n\n")
	if name != "One" || cores != 2 {
		t.Error(name, cores)
	}
	// ARM, with something about the board at the end
	name, cores = processors("processor\t: 0\nBogoMIPS\t: 108.00\n\nprocessor\t: 1\nBogoMIPS\t: 108.00\n\nRevision\t: c04170\nModel\t\t: Raspberry Pi 5 Model B Rev 1.0\n")
	if name != "" || cores != 2 {
		t.Error(name, cores)
	}
}

func TestMemoryInUse(t *testing.T) {
	total, used, err := inMemory("MemTotal:       63376240 kB\nMemFree:        12350820 kB\nMemAvailable:   40615380 kB\nHugePages_Total:       0\n")
	if err != nil || total != 63376240<<10 || used != (63376240-40615380)<<10 {
		t.Error(total, used, err)
	}
	for _, bad := range []string{"", "MemTotal: 100 kB\nMemFree: 10 kB\n", "MemTotal: 100 kB\nMemAvailable: 200 kB\n"} {
		if _, _, err := inMemory(bad); err == nil {
			t.Errorf("%q says how much", bad)
		}
	}
}

func TestCountsOfTheProcessors(t *testing.T) {
	c, err := count("cpu  100 20 30 1000 50 1 2 3 40 5\ncpu0 1 2 3 4 5 6 7 8 9 10\n")
	if err != nil || c != (counted{busy: 156, all: 1206}) {
		t.Error(c, err)
	}
	for _, bad := range []string{"", "cpu 1 2\n", "cpu0 1 2 3 4 5\n", "cpu 1 2 3 x 5\n"} {
		if _, err := count(bad); err == nil {
			t.Errorf("%q counts", bad)
		}
	}
}

func TestWhatTheDriverOfNVIDIASays(t *testing.T) {
	got := ofNVIDIA("NVIDIA GeForce RTX 4090, 24564\nNVIDIA GH200 480GB, [N/A]\n, 5\nno answer\n")
	want := []protocol.Graphics{{Name: "NVIDIA RTX 4090", Memory: 24564 << 20}, {Name: "NVIDIA GH200 480GB"}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("%v", got)
	}
}

func TestCardsWithoutTheDriverOfNVIDIA(t *testing.T) {
	root := t.TempDir()
	put := func(file, text string) {
		file = filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("usr/share/libdrm/amdgpu.ids", "# List\n1.0.0\n73BF,\tC1,\tAMD Radeon RX 6800 XT\n73BF,\tC3,\tAMD Radeon RX 6800\n")
	put("usr/share/hwdata/pci.ids", "# List\n1002  Advanced Micro Devices, Inc. [AMD/ATI]\n\t13c0  Granite Ridge [Radeon Graphics]\n10de  NVIDIA Corporation\n\t1234  Other [Other]\n"+
		"\t2684  AD102 [GeForce RTX 4090]\n\t\t1043 88e2  A board [Board]\n\t9999  AD999\n8086  Intel Corporation\n\t56a0  DG2 [Arc A770]\nC 03  Display controller\n")
	card := func(name, vendor, device, revision string) {
		put("sys/class/drm/"+name+"/device/vendor", vendor+"\n")
		put("sys/class/drm/"+name+"/device/device", device+"\n")
		put("sys/class/drm/"+name+"/device/revision", revision+"\n")
	}
	card("card0", "0x1002", "0x73bf", "0xc3")
	put("sys/class/drm/card0/device/mem_info_vram_total", "17163091968\n")
	card("card0-DP-1", "0x1002", "0x73bf", "0xc3") // a plug of it
	card("card1", "0x10de", "0x2684", "0xa1")
	card("card2", "0x8086", "0x56a0", "0x08")
	card("card3", "0x10de", "0x9999", "0xa1") // nobody knows its name
	card("card4", "0x1002", "0x13c0", "0xcb")
	card("card5", "0x1a03", "0x2000", "0x41") // the screen of a server
	got := cards(graphics(context.Background(), root))
	want := []protocol.Graphics{{Name: "AMD Radeon RX 6800", Memory: 17163091968}, {Name: "NVIDIA RTX 4090"}, {Name: "Intel Arc A770"}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%v, and not %v", got[i], want[i])
		}
	}
}
