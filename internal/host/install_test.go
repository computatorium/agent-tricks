package host

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestNativeIntegrationLifecycle(t *testing.T) {
	isolateIntegrationCache(t)
	hosts := List()
	names := make([]string, 0, len(hosts))
	for _, a := range hosts {
		names = append(names, a.Name)
	}
	slices.Sort(names)
	if want := []string{"agy", "claude", "codex", "cursor", "hermes", "opencode", "pi", "vscode", "zed"}; !slices.Equal(names, want) {
		t.Fatalf("registered native integrations = %v, want %v", names, want)
	}
	for _, a := range hosts {
		t.Run(a.Name, func(t *testing.T) {
			home := tempDir(t)
			installed, err := Install(a.Name, home)
			if err != nil || len(installed) == 0 {
				t.Fatalf("install = %v, %v", installed, err)
			}
			p, err := integrationPaths(mustAdapter(t, a.Name), home)
			if err != nil {
				t.Fatal(err)
			}
			contents, err := os.ReadFile(filepath.Join(p.base, p.skill))
			if err != nil || !strings.HasPrefix(string(contents), Skill()) {
				t.Fatalf("installed skill = %q, %v", contents, err)
			}
			if installed, err = Install(a.Name, home); err != nil || len(installed) != 0 {
				t.Fatalf("repeat install = %v, %v", installed, err)
			}
			unrelated := filepath.Join(p.base, filepath.Dir(p.skill), "notes.md")
			writeTestFile(t, unrelated, "keep")
			removed, err := Remove(a.Name, home)
			if err != nil || len(removed) != len(p.files) {
				t.Fatalf("remove = %v, %v", removed, err)
			}
			for _, file := range append(removed, filepath.Join(p.base, p.manifest)) {
				if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("removed path %s stat = %v", file, err)
				}
			}
			if b, err := os.ReadFile(unrelated); err != nil || string(b) != "keep" {
				t.Fatalf("unrelated file = %q, %v", b, err)
			}
			if removed, err = Remove(a.Name, home); err != nil || len(removed) != 0 {
				t.Fatalf("repeat remove = %v, %v", removed, err)
			}
		})
	}
}

func TestPiPreservesExistingAndEditedFiles(t *testing.T) {
	isolateIntegrationCache(t)
	home := tempDir(t)
	dir := filepath.Join(home, ".pi", "agent")
	extension := filepath.Join(dir, "extensions", "ax.ts")
	if err := os.MkdirAll(filepath.Dir(extension), 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, extension, piExtension)
	if removed, err := Remove("pi", home); err != nil || len(removed) != 0 {
		t.Fatalf("remove unowned file = %v, %v", removed, err)
	}
	if _, err := Install("pi", home); err == nil {
		t.Fatal("installed over an unowned extension")
	}
	skillFile := filepath.Join(dir, "skills", "ax", "SKILL.md")
	if _, err := os.Stat(skillFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed install published a skill: %v", err)
	}
	if err := os.Remove(extension); err != nil {
		t.Fatal(err)
	}
	if paths, err := Install("pi", home); err != nil || len(paths) != 2 {
		t.Fatalf("install = %v, %v", paths, err)
	}
	writeTestFile(t, extension, "user-edited")
	if _, err := Install("pi", home); err == nil {
		t.Fatal("installed over an edited extension")
	}
	if paths, err := Remove("pi", home); err == nil || len(paths) != 1 || paths[0] != skillFile {
		t.Fatalf("remove edited integration = %v, %v", paths, err)
	}
	if got, err := os.ReadFile(extension); err != nil || string(got) != "user-edited" {
		t.Fatalf("modified content = %q, %v", got, err)
	}
	writeTestFile(t, extension, piExtension)
	if paths, err := Remove("pi", home); err != nil || len(paths) != 1 || paths[0] != extension {
		t.Fatalf("retry remove = %v, %v", paths, err)
	}
}

func TestInstallRespectsNativeHomeOverrideAndFollowsLinkedConfigDirectory(t *testing.T) {
	isolateIntegrationCache(t)
	home, native := tempDir(t), tempDir(t)
	t.Setenv("CODEX_HOME", native)
	if paths, err := Install("codex", home); err != nil || len(paths) != 1 || !strings.HasPrefix(paths[0], home+string(os.PathSeparator)) {
		t.Fatalf("explicit home install = %v, %v", paths, err)
	}
	status, err := Probe("codex")
	if err != nil || status.SkillInstalled || status.SkillPath != filepath.Join(native, "skills", "ax", "SKILL.md") {
		t.Fatalf("probe = %+v, %v", status, err)
	}
	if _, err := Install("codex", ""); err != nil {
		t.Fatal(err)
	}
	if status, err := Probe("codex"); err != nil || !status.SkillInstalled {
		t.Fatalf("probe native install = %+v, %v", status, err)
	}
	if _, err := Remove("codex", ""); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	other := tempDir(t)
	home = tempDir(t)
	if err := os.Symlink(other, filepath.Join(home, ".codex")); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("codex", home); err != nil {
		t.Fatalf("install through a linked config directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(other, "skills", "ax", "SKILL.md")); err != nil {
		t.Fatalf("skill missing in the link target: %v", err)
	}
	if _, err := Remove("codex", home); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(other); err != nil || len(entries) != 0 {
		t.Fatalf("link target after remove = %v, %v", entries, err)
	}
}

func TestConcurrentNativeInstall(t *testing.T) {
	isolateIntegrationCache(t)
	home := tempDir(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := Install("pi", home); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if paths, err := Remove("pi", home); err != nil || len(paths) != 2 {
		t.Fatalf("remove = %v, %v", paths, err)
	}
}

func TestIncompletePiInstallRepairsMissingArtifact(t *testing.T) {
	isolateIntegrationCache(t)
	base := tempDir(t)
	t.Setenv("PI_CODING_AGENT_DIR", base)
	if _, err := Install("pi", ""); err != nil {
		t.Fatal(err)
	}
	extension := filepath.Join(base, "extensions", "ax.ts")
	if err := os.Remove(extension); err != nil {
		t.Fatal(err)
	}
	if status, err := Probe("pi"); err != nil || status.SkillInstalled || status.SkillIssue == "" {
		t.Fatalf("incomplete integration probe = %+v, %v", status, err)
	}
	if paths, err := Install("pi", ""); err != nil || len(paths) != 1 || paths[0] != extension {
		t.Fatalf("repair install = %v, %v", paths, err)
	}
	if status, err := Probe("pi"); err != nil || !status.SkillInstalled || status.SkillIssue != "" {
		t.Fatalf("repaired integration probe = %+v, %v", status, err)
	}
}

func TestAGYUpgradesLegacyIntegration(t *testing.T) {
	for _, migrated := range []bool{false, true} {
		t.Run(fmt.Sprintf("migrated=%t", migrated), func(t *testing.T) {
			if migrated && runtime.GOOS == "windows" {
				t.Skip("symbolic links may require elevated privileges on Windows")
			}
			isolateIntegrationCache(t)
			home := tempDir(t)
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			currentSkills := filepath.Join(home, ".gemini", "config", "skills")
			legacySkills := filepath.Join(agyConfigDir(home), "skills")
			seedLegacyAGY(t, home, legacySkills)

			expectedSkills := legacySkills
			if migrated {
				if err := os.Rename(legacySkills, currentSkills); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(currentSkills, legacySkills); err != nil {
					t.Fatal(err)
				}
				expectedSkills = currentSkills
			}
			userFile := filepath.Join(filepath.Dir(currentSkills), "agents", "user.md")
			writeTestFile(t, userFile, "keep this agent")
			expectedSkill := filepath.Join(expectedSkills, "ax", "SKILL.md")
			if status, err := Probe("agy"); err != nil || !status.SkillInstalled || status.SkillPath != expectedSkill {
				t.Fatalf("legacy probe = %+v, %v", status, err)
			}
			if err := CheckInstall("agy"); err != nil {
				t.Fatalf("legacy install check = %v", err)
			}
			if paths, err := Install("agy", home); err != nil || len(paths) != 2 {
				t.Fatalf("upgrade in place = %v, %v", paths, err)
			}
			if !migrated {
				if _, err := os.Stat(expectedSkill); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("legacy skill remains: %v", err)
				}
			}
			if migrated {
				if target, err := os.Readlink(legacySkills); err != nil || target != currentSkills {
					t.Fatalf("AGY compatibility symlink = %q, %v", target, err)
				}
				if info, err := os.Stat(currentSkills); err != nil || !info.IsDir() {
					t.Fatalf("AGY skills directory = %v, %v", info, err)
				}
			}
			if got, err := os.ReadFile(userFile); err != nil || string(got) != "keep this agent" {
				t.Fatalf("user agent = %q, %v", got, err)
			}
			if status, err := Probe("agy"); err != nil || !status.SkillInstalled || status.SkillPath != filepath.Join(currentSkills, "ax", "SKILL.md") {
				t.Fatalf("updated probe = %+v, %v", status, err)
			}
		})
	}
}

func seedLegacyAGY(t *testing.T, home, skills string) {
	t.Helper()
	a := agyAdapter()
	a.skillDir = func(string) string { return skills }
	p, err := integrationPaths(a, home)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(p.base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	receipt := installation{Host: "agy", Stage: "0011223344556677", SHA256: map[string]string{}}
	var paths []string
	for path := range p.files {
		paths = append(paths, path)
	}
	receipt.Dirs, err = absentParents(root, p, paths)
	if err != nil {
		t.Fatal(err)
	}
	for path, text := range p.files {
		if path == p.skill {
			text += "\nOld ax skill content.\n"
		}
		if err := ensureDir(root, filepath.Dir(path), true); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(home, path), text)
		receipt.SHA256[p.receiptKeys[path]] = fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
	}
	if err := writeReceipt(root, p.manifest, receipt, receipt.Stage); err != nil {
		t.Fatal(err)
	}
	state, pending, unlock, err := lockIntegration(p, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := writeReceipt(state, pending, receipt, ""); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitAndNativeHomesShareOwnership(t *testing.T) {
	isolateIntegrationCache(t)
	home := tempDir(t)
	if _, err := Install("codex", home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	if status, err := Probe("codex"); err != nil || !status.SkillInstalled {
		t.Fatalf("matching native home = %+v, %v", status, err)
	}
	if paths, err := Remove("codex", ""); err != nil || len(paths) != 1 {
		t.Fatalf("remove = %v, %v", paths, err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("leftover native paths = %v, %v", entries, err)
	}
}

func TestNativeUninstallCleansOnlyCreatedDirectories(t *testing.T) {
	isolateIntegrationCache(t)
	hosts := List()
	fresh := tempDir(t)
	for _, a := range hosts {
		if _, err := Install(a.Name, fresh); err != nil {
			t.Fatalf("install %s: %v", a.Name, err)
		}
	}
	for _, a := range hosts {
		if _, err := Remove(a.Name, fresh); err != nil {
			t.Fatalf("remove %s: %v", a.Name, err)
		}
	}
	if entries, err := os.ReadDir(fresh); err != nil || len(entries) != 0 {
		t.Fatalf("leftover native paths = %v, %v", entries, err)
	}
	for _, a := range hosts {
		t.Run(a.Name, func(t *testing.T) {
			home := tempDir(t)
			p, err := integrationPaths(mustAdapter(t, a.Name), home)
			if err != nil {
				t.Fatal(err)
			}
			skillDir := filepath.Dir(filepath.Join(p.base, p.skill))
			if err := os.MkdirAll(skillDir, 0755); err != nil {
				t.Fatal(err)
			}
			if _, err := Install(a.Name, home); err != nil {
				t.Fatal(err)
			}
			if _, err := Remove(a.Name, home); err != nil {
				t.Fatal(err)
			}
			if entries, err := os.ReadDir(skillDir); err != nil || len(entries) != 0 {
				t.Fatalf("pre-existing empty skill dir = %v, %v", entries, err)
			}
			for path := range p.files {
				abs := filepath.Join(p.base, path)
				if filepath.Dir(abs) != skillDir {
					if _, err := os.Stat(filepath.Dir(abs)); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("created directory remains at %s: %v", abs, err)
					}
				}
			}
		})
	}
}

func TestRemoveRecoversInterruptedNativeInstall(t *testing.T) {
	isolateIntegrationCache(t)
	home := tempDir(t)
	a := mustAdapter(t, "codex")
	p, err := integrationPaths(a, home)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(p.base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	dirs, err := absentParents(root, p, []string{p.skill})
	if err != nil {
		t.Fatal(err)
	}
	state, pending, unlock, err := lockIntegration(p, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	const id = "0011223344556677"
	err = writeReceipt(state, pending, installation{
		Host: a.Name, Stage: id, Dirs: dirs,
		SHA256: map[string]string{p.receiptKeys[p.skill]: fmt.Sprintf("%x", sha256.Sum256([]byte(p.files[p.skill])))},
	}, "")
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(home, stagePath(p.skill, id))
	if err := os.MkdirAll(filepath.Dir(staged), 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, staged, "interrupted partial write")
	if _, err := Remove(a.Name, home); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("leftover interrupted staging paths = %v, %v", entries, err)
	}
}

func TestRemoveLegacyReceiptWithFewerArtifacts(t *testing.T) {
	isolateIntegrationCache(t)
	home := tempDir(t)
	a := mustAdapter(t, "pi")
	p, err := integrationPaths(a, home)
	if err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Dir(filepath.Join(p.base, p.skill))
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(p.base, p.skill), p.files[p.skill])
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	err = writeReceipt(root, p.manifest, installation{
		Host:   a.Name,
		SHA256: map[string]string{p.receiptKeys[p.skill]: fmt.Sprintf("%x", sha256.Sum256([]byte(p.files[p.skill])))},
	}, "")
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	if paths, err := Remove(a.Name, home); err != nil || len(paths) != 1 {
		t.Fatalf("remove = %v, %v", paths, err)
	}
	if entries, err := os.ReadDir(skillDir); err != nil || len(entries) != 0 {
		t.Fatalf("legacy directories without ownership = %v, %v", entries, err)
	}
}

func TestNoopRemovalLeavesNoCache(t *testing.T) {
	isolateIntegrationCache(t)
	home := tempDir(t)
	if paths, err := Remove("codex", home); err != nil || len(paths) != 0 {
		t.Fatalf("remove = %v, %v", paths, err)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cache, "ax", "harness-integrations")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unneeded integration state = %v", err)
	}
}

func isolateIntegrationCache(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", tempDir(t))
	t.Helper()
	cache := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CACHE_HOME", "LOCALAPPDATA"} {
		t.Setenv(key, cache)
	}
}

func mustAdapter(t *testing.T, name string) adapter {
	t.Helper()
	a, err := lookup(name)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func writeTestFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationAcrossCacheRoots(t *testing.T) {
	if action := os.Getenv("AX_FIXTURE_INTEGRATION_ACTION"); action != "" {
		var err error
		switch action {
		case "install":
			_, err = Install("pi", "")
		case "remove":
			_, err = Remove("pi", "")
		default:
			t.Fatalf("unknown fixture operation %q", action)
		}
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	isolateIntegrationCache(t)
	base := filepath.Join(tempDir(t), "native-pi")
	t.Setenv("PI_CODING_AGENT_DIR", base)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	caches := []string{tempDir(t), tempDir(t)}
	command := func(cache, action string) *exec.Cmd {
		cmd := exec.Command(binary, "-test.run=^TestIntegrationAcrossCacheRoots$")
		cmd.Env = append(os.Environ(), "AX_FIXTURE_INTEGRATION_ACTION="+action, "XDG_CACHE_HOME="+cache, "LOCALAPPDATA="+cache)
		return cmd
	}
	results := make(chan error, len(caches))
	for _, cache := range caches {
		go func() {
			output, err := command(cache, "install").CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, output)
			}
			results <- err
		}()
	}
	for range caches {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	for _, cache := range caches {
		for _, action := range []string{"install", "remove", "install"} {
			if output, err := command(cache, action).CombinedOutput(); err != nil {
				t.Fatalf("%s using %s: %s, %v", action, cache, output, err)
			}
		}
	}
	if _, err := Remove("pi", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(base); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("installation left artifacts: %v", err)
	}
}

// tempDir returns a canonical temporary directory; ax reports resolved paths and macOS
// temporary directories sit behind a symbolic link.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUpgradeRestoresEarlierFileAfterRemovalFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory write permission fixture requires an unprivileged POSIX user")
	}
	home := isolateHome(t)
	current := skill
	t.Cleanup(func() { skill = current })
	skill = current + "\nolder fixture\n"
	if _, err := Install("pi", ""); err != nil {
		t.Fatal(err)
	}
	skill = current
	base := filepath.Join(home, ".pi", "agent")
	extension := filepath.Join(base, "extensions", "ax.ts")
	before, err := os.ReadFile(extension)
	if err != nil {
		t.Fatal(err)
	}
	// extensions/ax.ts is removed before skills/ax/SKILL.md.
	protected := filepath.Join(base, "skills", "ax")
	if err := os.Chmod(protected, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(protected, 0700) })
	if _, err := Install("pi", ""); err == nil {
		t.Fatal("expected removal failure")
	}
	after, err := os.ReadFile(extension)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatal("partly removed bundle was not restored", err)
	}
}
