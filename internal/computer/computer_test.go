package computer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestNamesOfProcessors(t *testing.T) {
	for name, want := range map[string]string{
		"AMD Ryzen 9 7950X 16-Core Processor":              "Ryzen 9 7950X",
		"AMD Ryzen 7 9800X3D 8-Core Processor            ": "Ryzen 7 9800X3D",
		"AMD Ryzen Threadripper PRO 5995WX 64-Cores":       "Ryzen Threadripper PRO 5995WX",
		"AMD Ryzen 5 5600G with Radeon Graphics":           "Ryzen 5 5600G",
		"AMD Ryzen AI 9 HX 370 w/ Radeon 890M":             "Ryzen AI 9 HX 370",
		"AMD EPYC 7763 64-Core Processor":                  "EPYC 7763",
		"AMD Phenom(tm) II X6 1090T Processor":             "Phenom II X6 1090T",
		"Intel(R) Core(TM) i7-10700K CPU @ 3.80GHz":        "Intel Core i7-10700K",
		"13th Gen Intel(R) Core(TM) i9-13900K":             "Intel Core i9-13900K",
		"Intel(R) Core(TM) Ultra 7 155H":                   "Intel Core Ultra 7 155H",
		"Intel(R) Xeon(R) CPU E5-2680 v4 @ 2.40GHz":        "Intel Xeon E5-2680 v4",
		"Intel(R) Xeon(R) CPU @ 2.20GHz":                   "Intel Xeon",
		"Apple M4 Max":                                     "Apple M4 Max",
		"":                                                 "",
	} {
		if got := processor(name); got != want {
			t.Errorf("%q is %q, and not %q", name, got, want)
		}
	}
}

func TestNamesOfCards(t *testing.T) {
	for _, one := range [][3]string{
		{"NVIDIA", "NVIDIA GeForce RTX 4090", "NVIDIA RTX 4090"},
		{"NVIDIA", "GeForce GTX 1080 Ti", "NVIDIA GTX 1080 Ti"},
		{"NVIDIA", "NVIDIA GeForce RTX 4090 Laptop GPU", "NVIDIA RTX 4090 Laptop GPU"},
		{"NVIDIA", "Tesla T4", "NVIDIA Tesla T4"},
		{"AMD", "AMD Radeon RX 7900 XTX", "AMD Radeon RX 7900 XTX"},
		{"AMD", "Radeon(TM) Graphics", "AMD Radeon Graphics"},
		{"Intel", "Intel(R) UHD Graphics 770", "Intel UHD Graphics 770"},
		{"Intel", " ", ""},
	} {
		if got := card(one[0], one[1]); got != one[2] {
			t.Errorf("%q is %q, and not %q", one[1], got, one[2])
		}
	}
}

func TestGraphicsInTheProcessorOnlyCountWhenThereIsNoCard(t *testing.T) {
	of := func(names ...string) (list []protocol.Graphics) {
		for _, name := range names {
			list = append(list, protocol.Graphics{Name: name, Memory: 1 << 30})
		}
		return list
	}
	for _, name := range []string{
		"Intel UHD Graphics 770", "Intel HD Graphics 4600", "Intel Iris Xe Graphics", "Intel Graphics", "Intel Arc Graphics", "Intel Arc 140V GPU",
		"AMD Radeon Graphics", "AMD Radeon 780M Graphics", "AMD Radeon 890M", "AMD Radeon 8060S Graphics", "AMD Radeon Vega 8 Graphics",
	} {
		if got := cards(of(name, "NVIDIA RTX 4090")); len(got) != 1 || got[0] != (protocol.Graphics{Name: "NVIDIA RTX 4090", Memory: 1 << 30}) {
			t.Errorf("%s next to a card: %v", name, got)
		}
		if got := cards(of(name)); len(got) != 1 || got[0] != (protocol.Graphics{Name: name}) { // the memory is that of the computer
			t.Errorf("%s alone: %v", name, got)
		}
	}
	for _, name := range []string{"AMD Radeon RX 7900 XTX", "AMD Radeon RX 480 Graphics", "AMD Radeon Pro WX 7100 Graphics", "AMD Radeon RX Vega 64", "Intel Arc A770", "Intel Arc B580", "NVIDIA RTX A6000"} {
		if got := cards(of("AMD Radeon Graphics", name)); len(got) != 1 || got[0].Name != name || got[0].Memory != 1<<30 {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := cards(of(slices.Repeat([]string{"NVIDIA A100"}, 10)...)); len(got) != protocol.MaxGraphics {
		t.Errorf("%d cards", len(got))
	}
	if got := cards(of("")); got == nil || len(got) != 0 {
		t.Errorf("a card without a name: %#v", got)
	}
}

func TestANameFitsInAMessage(t *testing.T) {
	name := tidy("  A\tcard\n\u202ewith\x00 \xff" + strings.Repeat("ü", 200))
	if !strings.HasPrefix(name, "A card with ü") || len([]rune(name)) != protocol.MaxPartName {
		t.Errorf("%q", name)
	}
}

func TestTheMeanOfTheLastMinute(t *testing.T) {
	start, l := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), Load{Of: time.Minute}
	add := func(from, long int, percent float64) bool {
		began := start.Add(time.Duration(from) * time.Second)
		return l.Add(began, began.Add(time.Duration(long)*time.Second), 15*time.Second, percent)
	}
	mean := func(want int) {
		t.Helper()
		if got, ok := l.Mean(); !ok || got != want {
			t.Errorf("%d %v, and not %d", got, ok, want)
		}
	}
	if _, ok := l.Mean(); ok {
		t.Error("there is a mean of nothing")
	}
	add(0, 3, 100)
	mean(100)
	add(3, 15, 10)
	mean(25) // a short one counts for less
	for i := range 4 {
		add(18+15*i, 15, 40)
	}
	mean(40) // and what is older than a minute doesn't count
	if add(78, 3600, 5) {
		t.Error("it counts what was measured over an hour of sleep")
	}
	if _, ok := l.Mean(); ok {
		t.Error("what was before it still counts")
	}
	add(5000, 15, 20)
	add(9000, 15, 60) // it slept between two of them
	mean(60)
	if add(9015, -100, 10) || add(9015, 15, 101) || add(9015, 15, -1) {
		t.Error("nonsense counts")
	}
}

func TestWhatWasCounted(t *testing.T) {
	if p, err := share(counted{100, 1000}, counted{150, 1200}); err != nil || p != 25 {
		t.Error(p, err)
	}
	for _, b := range []counted{{100, 1000}, {50, 1200}, {150, 900}, {400, 1200}} {
		if p, err := share(counted{100, 1000}, b); err == nil {
			t.Errorf("%v is %v percent", b, p)
		}
	}
}

func TestWhatMacOSSays(t *testing.T) {
	for version, want := range map[string]string{"26.1": "macOS 26.1", "15.7.2": "macOS 15.7", "": "macOS"} {
		if got := mac(version); got != want {
			t.Errorf("%q is %q", version, got)
		}
	}
	const out = "       cpu    load average\n us sy id   1m   5m   15m\n  5  3 92  1.80 1.90 2.00\n 20 10 70  1.80 1.90 2.00\n"
	if p, err := unidle(out); err != nil || p != 30 {
		t.Error(p, err)
	}
	for _, bad := range []string{"", " us sy id\n", " us sy id\n 1 2 x\n", "1 2 3\n", " us sy id\n 1 2 300\n"} {
		if p, err := unidle(bad); err == nil {
			t.Errorf("%q is %v percent", bad, p)
		}
	}
	got := cards(displays(`{"SPDisplaysDataType": [
		{"_name": "a", "sppci_model": "Intel UHD Graphics 630", "spdisplays_vram_shared": "1536 MB"},
		{"_name": "b", "sppci_model": "Radeon Pro 5500M", "spdisplays_vram": "8 GB"}]}`))
	if len(got) != 1 || got[0] != (protocol.Graphics{Name: "AMD Radeon Pro 5500M", Memory: 8 << 30}) {
		t.Errorf("%v", got)
	}
	if got := displays("not JSON"); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

func TestWhoMadeACardOfWindows(t *testing.T) {
	for id, want := range map[string]string{
		`PCI\VEN_10DE&DEV_2684&SUBSYS_88E21043&REV_A1`: "NVIDIA", `pci\ven_1002&dev_744c`: "AMD", `PCI\VEN_8086&DEV_A780`: "Intel",
		`PCI\VEN_1234&DEV_1111`: "", `ROOT\BasicRender`: "", `PCI\VEN_`: "", "": "",
	} {
		if got := makerOf(id); got != want {
			t.Errorf("%q is of %q", id, got)
		}
	}
}

// On whatever this runs.
func TestThisComputer(t *testing.T) {
	m := &Machine{Docker: func(sandboxed bool) bool { return !sandboxed }, Browser: func() bool { return true }}
	folder := filepath.Join(t.TempDir(), "isn't", "there", "yet")
	c := m.Look(context.Background(), folder, true)
	if c.System == "" || c.Cores < 1 || c.Memory < 1<<28 || c.Storage < 1<<28 || c.Graphics == nil || c.Docker || !c.Browser {
		t.Errorf("%+v", c)
	}
	if c := m.Look(context.Background(), folder, false); !c.Docker || c.Browser { // there is no browser of Outpost without a sandbox
		t.Errorf("%+v", c)
	}
	inMemory, stored, err := m.Used(context.Background(), folder)
	if err != nil || inMemory <= 0 || inMemory > c.Memory || stored <= 0 || stored > c.Storage {
		t.Errorf("%d of %d, %d of %d, %v", inMemory, c.Memory, stored, c.Storage, err)
	}
	if percent, err := m.Busy(context.Background(), time.Second); err != nil || percent < 0 || percent > 100 {
		t.Error(percent, err)
	}
	over, end := context.WithCancel(context.Background())
	end()
	if _, err := m.Busy(over, time.Hour); err == nil {
		t.Error("it measures after it should have ended")
	}
	if os.Getenv("OUTPOST_SHOW_COMPUTER") != "" {
		percent, _ := m.Busy(context.Background(), 3*time.Second)
		t.Logf("%+v\n%.1f percent, %d bytes in memory, %d bytes stored", c, percent, inMemory, stored)
	}
}

func TestADiskWithoutAnEnd(t *testing.T) {
	for _, c := range []struct {
		total, used int64
		is          bool
	}{{2e12, 1e12, true}, {0, 0, true}, {protocol.MaxBytes, 0, true}, {1<<63 - 1<<20, 1 << 30, false}, {-1, 0, false}, {10, 11, false}, {10, -1, false}} {
		if sane(c.total, c.used) != c.is {
			t.Errorf("%d of %d", c.used, c.total)
		}
	}
}
