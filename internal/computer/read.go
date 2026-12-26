package computer

import (
	"encoding/json/v2"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// What programs and lists of macOS and Windows say.

// mac gives "macOS 26.1" for 26.1.2: the last part only has repairs.
func mac(version string) string {
	parts := strings.SplitN(version, ".", 3)
	return strings.TrimSpace("macOS " + strings.Join(parts[:min(len(parts), 2)], "."))
}

// unidle reads what iostat of macOS wrote, and gives how busy the processors were in the last line of it. The names over the numbers say which is which:
//
//	     cpu    load average
//	us sy id   1m   5m   15m
//	 5  3 92  1.80 1.90 2.00
func unidle(out string) (float64, error) {
	at, last := -1, ""
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if i := slices.Index(f, "id"); i >= 0 {
			at = i
		} else if at >= 0 && len(f) > at {
			last = f[at]
		}
	}
	free, err := strconv.ParseFloat(last, 64)
	if err != nil || !(free >= 0 && free <= 100) {
		return 0, errors.New("the system doesn't say what its processors do")
	}
	return 100 - free, nil
}

// displays reads what system_profiler says about graphics cards. Those in the processor have the memory of the computer, which is called shared.
func displays(out string) (list []protocol.Graphics) {
	var all struct {
		Displays []struct {
			Model string `json:"sppci_model"`
			VRAM  string `json:"spdisplays_vram"`
		} `json:"SPDisplaysDataType"`
	}
	if json.Unmarshal([]byte(out), &all) != nil {
		return nil
	}
	for _, d := range all.Displays {
		maker := ""
		if strings.HasPrefix(d.Model, "Radeon") {
			maker = "AMD"
		} else if strings.HasPrefix(d.Model, "GeForce") {
			maker = "NVIDIA"
		}
		list = append(list, protocol.Graphics{Name: card(maker, d.Model), Memory: size(d.VRAM)})
	}
	return list
}

// size reads one such as "8 GB" or "1536 MB".
func size(said string) int64 {
	number, unit, _ := strings.Cut(strings.TrimSpace(said), " ")
	n, err := strconv.ParseInt(number, 10, 32)
	switch {
	case err != nil || n < 0:
		return 0
	case unit == "GB":
		return n << 30
	case unit == "MB":
		return n << 20
	}
	return 0
}

// makerOf gives who made a card of Windows, from an id such as "PCI\VEN_10DE&DEV_2684&SUBSYS_...". What isn't in a PCI slot is no card, but a program that shows
// this computer to another one.
func makerOf(id string) string {
	number, ok := cutFold(id, `PCI\VEN_`)
	if !ok || len(number) < 4 {
		return ""
	}
	return makers[strings.ToLower(number[:4])]
}

// cutFold is strings.CutPrefix for names in which capitals don't matter.
func cutFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}
