package awake

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// PowerState is where the machine's power comes from.
type PowerState struct {
	OnBattery bool
	Percent   int // battery charge, or -1 when unknown
}

var percentPattern = regexp.MustCompile(`(\d+)%`)

// parsePmset reads `pmset -g batt`, whose first line names the source:
// "Now drawing from 'AC Power'" or "... 'Battery Power'".
func parsePmset(text string) (PowerState, error) {
	state := PowerState{Percent: -1}
	switch {
	case strings.Contains(text, "'Battery Power'"):
		state.OnBattery = true
	case strings.Contains(text, "'AC Power'"):
	default:
		return state, fmt.Errorf("read pmset output: no power source in %q", firstLine(text))
	}
	if m := percentPattern.FindStringSubmatch(text); m != nil {
		state.Percent, _ = strconv.Atoi(m[1]) // the pattern matched digits only
	}
	return state, nil
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// readSysfs reads /sys/class/power_supply under root: on battery means a
// battery exists and no mains supply is online.
func readSysfs(root string) (PowerState, error) {
	state := PowerState{Percent: -1}
	entries, err := os.ReadDir(root)
	if err != nil {
		return state, fmt.Errorf("read power supplies: %w", err)
	}
	var mains, online, battery bool
	for _, entry := range entries {
		dir := filepath.Join(root, entry.Name())
		switch strings.TrimSpace(readFile(filepath.Join(dir, "type"))) {
		case "Mains", "USB":
			mains = true
			online = online || strings.TrimSpace(readFile(filepath.Join(dir, "online"))) == "1"
		case "Battery":
			battery = true
			if n, err := strconv.Atoi(strings.TrimSpace(readFile(filepath.Join(dir, "capacity")))); err == nil {
				state.Percent = n
			}
		}
	}
	state.OnBattery = battery && !(mains && online)
	return state, nil
}

// readFile returns "" when the file is absent: sysfs attributes vary by device.
func readFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func (m *Manager) readPower(ctx context.Context) (PowerState, error) {
	switch m.Platform {
	case PlatformDarwin:
		out, err := m.Output(ctx, []string{"pmset", "-g", "batt"})
		if err != nil {
			return PowerState{Percent: -1}, fmt.Errorf("read power source: %w", err)
		}
		return parsePmset(string(out))
	case PlatformLinux:
		return readSysfs(m.SysPower)
	default:
		return windowsPower()
	}
}

// parseLidIndexes reads the AC and battery values out of
// `powercfg /query ... LIDACTION`: the last two hexadecimal numbers, which
// does not depend on the display language.
func parseLidIndexes(text string) (ac, dc string, err error) {
	var values []string
	for _, field := range strings.Fields(text) {
		if hex, ok := strings.CutPrefix(field, "0x"); ok {
			n, parseErr := strconv.ParseUint(hex, 16, 32)
			if parseErr == nil {
				values = append(values, strconv.FormatUint(n, 10))
			}
		}
	}
	if len(values) < 2 {
		return "", "", fmt.Errorf("read lid action: no power setting indexes in powercfg output")
	}
	return values[len(values)-2], values[len(values)-1], nil
}
