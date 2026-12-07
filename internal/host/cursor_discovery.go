package host

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func locateCursorCLI() (string, error) {
	home, _ := os.UserHomeDir()
	dirs := filepath.SplitList(os.Getenv("PATH"))
	if cursorOS == "windows" {
		if appData := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(appData) {
			dirs = append(dirs, filepath.Join(appData, "cursor-agent"))
		}
	} else if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	if path := cursorCLIIn(dirs, cursorOS); path != "" {
		return path, nil
	}
	return "", fmt.Errorf("locate Cursor Agent CLI: %w", exec.ErrNotFound)
}

func cursorCLIIn(dirs []string, goos string) string {
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		if goos == "windows" {
			if exe := cursorWindowsCLI(dir); exe != "" {
				return exe
			}
			continue
		}
		for _, name := range []string{"cursor-agent", "agent"} {
			path, err := filepath.EvalSymlinks(filepath.Join(dir, name))
			if err != nil || !cursorCLIPackage(path) {
				continue
			}
			if exe, err := exec.LookPath(path); err == nil {
				return exe
			}
		}
	}
	return ""
}

func cursorCLIPackage(path string) bool {
	dir, base := filepath.Dir(path), filepath.Base(path)
	if base != "cursor-agent" {
		return false
	}
	versions := filepath.Dir(dir)
	packaged := filepath.Base(versions) == "versions" && filepath.Base(filepath.Dir(versions)) == "cursor-agent"
	legacyRuntime := isRegularFile(filepath.Join(dir, "node")) && isRegularFile(filepath.Join(dir, "index.js"))
	if packaged && legacyRuntime {
		return true
	}
	return (legacyRuntime || isRegularFile(filepath.Join(dir, "cursor-agent-sea"))) && cursorCLIProduct(dir)
}

var cursorRelease = regexp.MustCompile(`^(\d{4}\.\d{1,2}\.\d{1,2})(-\d{2}-\d{2}-\d{2})?-[a-f0-9]+$`)

func cursorWindowsCLI(dir string) string {
	if exe := cursorWindowsPackage(dir); exe != "" {
		return exe
	}
	if !isRegularFile(filepath.Join(dir, "cursor-agent.cmd")) && !isRegularFile(filepath.Join(dir, "cursor-agent.ps1")) {
		return ""
	}
	versions := filepath.Join(dir, "versions")
	dirs, err := os.ReadDir(versions)
	if err != nil {
		return ""
	}
	var latest time.Time
	var binary string
	for _, dir := range dirs {
		release := cursorRelease.FindStringSubmatch(dir.Name())
		if !dir.IsDir() || release == nil {
			continue
		}
		stamp := release[2]
		if stamp == "" {
			stamp = "-00-00-00"
		}
		date, err := time.Parse("2006.1.2-15-04-05", release[1]+stamp)
		if err != nil || date.Before(latest) {
			continue
		}
		if exe := cursorWindowsPackage(filepath.Join(versions, dir.Name())); exe != "" {
			latest, binary = date, exe
		}
	}
	return binary
}

func cursorWindowsPackage(dir string) string {
	if !cursorCLIProduct(dir) || !isRegularFile(filepath.Join(dir, "index.js")) {
		return ""
	}
	path, err := filepath.EvalSymlinks(filepath.Join(dir, "node.exe"))
	if err != nil || !strings.EqualFold(filepath.Base(path), "node.exe") || !isRegularFile(path) {
		return ""
	}
	if !cursorCLIProduct(filepath.Dir(path)) || !isRegularFile(filepath.Join(filepath.Dir(path), "index.js")) {
		return ""
	}
	exe, _ := exec.LookPath(path)
	return exe
}

func cursorCommandArgs(binary string, args []string) []string {
	if strings.EqualFold(filepath.Base(binary), "node.exe") {
		return append([]string{filepath.Join(filepath.Dir(binary), "index.js")}, args...)
	}
	return args
}

func cursorCLIProduct(dir string) bool {
	var product struct {
		Name string `json:"name"`
	}
	return readCursorMetadata(filepath.Join(dir, "package.json"), &product) && product.Name == "@anysphere/agent-cli-runtime"
}

func locateCursorDesktop() string { return locateCursorDesktopFor(cursorOS) }

// locateCursorDesktopFor takes the OS as a parameter so each platform's search runs in tests on
// any machine. A platform with no known install location reports the editor as not found.
func locateCursorDesktopFor(goos string) string {
	home, _ := os.UserHomeDir()
	switch goos {
	case "darwin":
		apps := []string{filepath.Join("/Applications", "Cursor.app")}
		if home != "" {
			apps = append(apps, filepath.Join(home, "Applications", "Cursor.app"))
		}
		for _, app := range apps {
			meta := filepath.Join(app, "Contents", "Resources", "app", "product.json")
			exe := filepath.Join(app, "Contents", "MacOS", "Cursor")
			if cursorDesktopProduct(meta, goos) && isRegularFile(exe) {
				return app
			}
		}
	case "windows":
		for _, parent := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"), os.Getenv("ProgramFiles")} {
			if !filepath.IsAbs(parent) {
				continue
			}
			app := filepath.Join(parent, "cursor")
			meta := filepath.Join(app, "resources", "app", "product.json")
			if exe := filepath.Join(app, "Cursor.exe"); cursorDesktopProduct(meta, goos) && isRegularFile(exe) {
				return exe
			}
		}
	case "linux":
		apps := []string{"/usr/share/cursor", "/opt/Cursor", "/opt/cursor"}
		if command, err := exec.LookPath("cursor"); err == nil {
			if path, err := filepath.EvalSymlinks(command); err == nil {
				apps = append(apps, filepath.Dir(path), filepath.Dir(filepath.Dir(path)))
			}
		}
		for _, app := range apps {
			meta := filepath.Join(app, "resources", "app", "product.json")
			if exe := filepath.Join(app, "cursor"); cursorDesktopProduct(meta, goos) && isRegularFile(exe) {
				return exe
			}
		}
	}
	return ""
}

func cursorDesktopProduct(path, goos string) bool {
	var product struct {
		ApplicationName        string `json:"applicationName"`
		DarwinBundleIdentifier string `json:"darwinBundleIdentifier"`
		WindowsAppID           string `json:"win32AppUserModelId"`
		LinuxIcon              string `json:"linuxIconName"`
	}
	if !readCursorMetadata(path, &product) || product.ApplicationName != "cursor" {
		return false
	}
	switch goos {
	case "darwin":
		return product.DarwinBundleIdentifier == "com.todesktop.230313mzl4w4u92"
	case "windows":
		return product.WindowsAppID == "Anysphere.Cursor"
	case "linux":
		return product.LinuxIcon == "co.anysphere.cursor"
	}
	return false
}

func readCursorMetadata(path string, target any) bool {
	if !isRegularFile(path) {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 128<<10)).Decode(target) == nil
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
