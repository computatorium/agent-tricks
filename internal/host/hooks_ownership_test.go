package host

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"agenttricks/internal/hook"
)

func TestHookReceiptKeepsOnlyInsertedSpansAndCommands(t *testing.T) {
	const marker = "synthetic-user-setting"
	before := `{ "env" : {"EXAMPLE": "` + marker + `"}, "hooks": null }`
	path := hookTestSetup(t, before)
	for _, event := range []hook.Event{hook.EventStop, hook.EventPrompt} {
		if _, err := InstallHooks(t.Context(), "claude", []hook.Event{event}, false); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := readHookReceipt("claude")
	if err != nil || rec == nil {
		t.Fatal(rec, err)
	}
	file := rec.record(path)
	if file == nil || len(file.Original) != 0 || len(file.Edits) != 2 || len(file.Groups) != 2 {
		t.Fatal(file)
	}
	if _, err := RemoveHooks(t.Context(), "claude", false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != before {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestRemoveHooksPreservesUserWrapper(t *testing.T) {
	const before = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"ax-wrapper hook run stop --host claude"}]}]}}`
	for _, installed := range []bool{false, true} {
		path := hookTestSetup(t, before)
		if installed {
			if _, err := InstallHooks(t.Context(), "claude", []hook.Event{hook.EventStop}, false); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, path, string(data)+"\n")
		}
		if _, err := RemoveHooks(t.Context(), "claude", false); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || strings.TrimSpace(string(data)) != before {
			t.Fatalf("%s %v", data, err)
		}
	}
}

func TestLegacyHookReceiptMigratesWithoutRetainingSettings(t *testing.T) {
	for _, extra := range []bool{false, true} {
		t.Run(fmt.Sprintf("extra=%t", extra), func(t *testing.T) {
			const before = `{ "env" : {"example":"synthetic-setting-only"}, "hooks": null }`
			path := hookTestSetup(t, before)
			spec, _, _ := hookSpecFor("claude")
			doc, err := parseHookDocument([]byte(before), path)
			if err != nil {
				t.Fatal(err)
			}
			command, err := hookCommand(spec, hook.EventStop, "claude")
			if err != nil {
				t.Fatal(err)
			}
			if err := doc.add(spec, hook.EventStop, command); err != nil {
				t.Fatal(err)
			}
			legacy, err := doc.encode()
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, path, string(legacy))
			rec := hookReceipt{Host: "claude", Files: []hookFileRecord{{Path: path, Existed: true, Mode: 0600, Original: []byte(before), After: digest(legacy), Events: []string{"stop"}}}}
			if err := writeHookReceipt(rec); err != nil {
				t.Fatal(err)
			}
			events := []hook.Event{hook.EventStop}
			if extra {
				events = append(events, hook.EventPrompt)
			}
			if _, err := InstallHooks(t.Context(), "claude", events, false); err != nil {
				t.Fatal(err)
			}
			r, err := readHookReceipt("claude")
			if err != nil || len(r.Files) != 1 || len(r.Files[0].Original) != 0 || len(r.Files[0].Groups) != len(events) {
				t.Fatal(r, err)
			}
			if _, err := RemoveHooks(t.Context(), "claude", false); err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(path)
			if err != nil || string(out) != before {
				t.Fatalf("original %q, err %v", out, err)
			}
		})
	}
}

func TestEditedHookFileKeepsIdenticalUserGroup(t *testing.T) {
	fakeAX(t)
	home := isolateHome(t)
	path := filepath.Join(home, ".claude", "settings.json")
	spec, _, _ := hookSpecFor("claude")
	command, err := hookCommand(spec, hook.EventStop, "claude")
	if err != nil {
		t.Fatal(err)
	}
	userGroup, err := newGroup(spec, command)
	if err != nil {
		t.Fatal(err)
	}
	otherGroup := `{"matcher":"user","hooks":[{"type":"command","command":` + strconv.Quote(command) + `,"timeout":17}]}`
	writeTestFile(t, path, `{"hooks":{"Stop":[`+string(userGroup)+","+otherGroup+`]}}`)
	if _, err := InstallHooks(t.Context(), "claude", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, strings.Replace(string(out), "{", `{"theme":"dark",`, 1))
	if _, err := RemoveHooks(t.Context(), "claude", false); err != nil {
		t.Fatal(err)
	}
	out, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := parseHookDocument(out, path)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := doc.groups("Stop")
	if err != nil || len(groups) != 2 || groupDigest(groups[0]) != groupDigest(userGroup) || groupDigest(groups[1]) != groupDigest([]byte(otherGroup)) {
		t.Fatal(string(out), err)
	}
}

func TestIntegrationMigratesOnlyRecordedExtensionHooks(t *testing.T) {
	for _, name := range []string{"pi", "opencode"} {
		t.Run(name, func(t *testing.T) {
			fakeAX(t)
			isolateHome(t)
			spec, _, _ := hookSpecFor(name)
			path, err := spec.file()
			if err != nil {
				t.Fatal(err)
			}
			user := `{"type":"command","command":"'/other/ax' hook run prompt --host ` + name + `","timeout":5}`
			before := `{"version":1,"hooks":{"` + spec.native[hook.EventPrompt] + `":[` + user + `]}}`
			doc, err := parseHookDocument([]byte(before), path)
			if err != nil {
				t.Fatal(err)
			}
			legacy := spec
			legacy.extension = false
			command := "'/custom/tools/my-ax-release' hook run stop --host " + name
			if err := doc.add(legacy, hook.EventStop, command); err != nil {
				t.Fatal(err)
			}
			current, err := doc.encode()
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, path, string(current))
			r := hookReceipt{Host: name, Files: []hookFileRecord{{Path: resolveLink(path), Existed: true, Original: []byte(before), Mode: 0600, After: digest(current), Events: []string{"stop"}}}}
			if err := writeHookReceipt(r); err != nil {
				t.Fatal(err)
			}
			hookBinary = func() (string, error) {
				t.Error("setup attempted to use its own executable")
				return "", fmt.Errorf("setup binary is not ax")
			}
			locations, err := ManagedLocations(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := locations[0].InstallForSetup("0011223344556677"); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil || strings.Count(string(data), `"axManaged":true`) != 1 || !strings.Contains(string(data), command) {
				t.Fatalf("%s %v", data, err)
			}
			if events, err := HookStatus(name); err != nil || !slices.Equal(events, []hook.Event{hook.EventStop}) {
				t.Fatal(events, err)
			}
			if _, err := RemoveHooks(t.Context(), name, false); err != nil {
				t.Fatal(err)
			}
			data, err = os.ReadFile(path)
			if err != nil || string(data) != before {
				t.Fatalf("%s %v", data, err)
			}
		})
	}
}

func TestHookOffRetainsConflictingExtensionConfigAndReceipt(t *testing.T) {
	for _, name := range []string{"pi", "opencode"} {
		for _, change := range []string{"edited", "duplicate"} {
			t.Run(name+"/"+change, func(t *testing.T) {
				fakeAX(t)
				isolateHome(t)
				spec, _, _ := hookSpecFor(name)
				path, err := spec.file()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := InstallHooks(t.Context(), name, []hook.Event{hook.EventPrompt}, false); err != nil {
					t.Fatal(err)
				}
				read := func(path string) []byte {
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					return data
				}
				original := read(path)
				doc, err := parseHookDocument(original, path)
				if err != nil {
					t.Fatal(err)
				}
				native := spec.native[hook.EventPrompt]
				groups, err := doc.groups(native)
				if err != nil {
					t.Fatal(err)
				}
				if change == "edited" {
					groups[0] = bytes.Replace(groups[0], []byte(`"timeout":5`), []byte(`"timeout":6`), 1)
				} else {
					groups = append(groups, groups[0])
				}
				if err := doc.setGroups(native, groups); err != nil {
					t.Fatal(err)
				}
				conflict, err := doc.encode()
				if err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, path, string(conflict))
				receipt, _ := hookReceiptPath(name)
				prior := read(receipt)
				if _, err := RemoveHooks(t.Context(), name, false); err == nil || !strings.Contains(err.Error(), "marked entry") {
					t.Fatal(err)
				}
				if !bytes.Equal(read(path), conflict) || !bytes.Equal(read(receipt), prior) {
					t.Fatal("conflict changed config or receipt")
				}
				writeTestFile(t, path, string(original))
				if _, err := RemoveHooks(t.Context(), name, false); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("prompt dispatch configuration remains", err)
				}
			})
		}
	}
}

func TestLegacySameEventReplacementRemainsUserOwned(t *testing.T) {
	for _, migrate := range []bool{false, true} {
		t.Run(fmt.Sprintf("migrate=%t", migrate), func(t *testing.T) {
			const before = `{"theme":"dark"}`
			path := hookTestSetup(t, before)
			spec, _, _ := hookSpecFor("claude")
			doc, err := parseHookDocument([]byte(before), path)
			if err != nil {
				t.Fatal(err)
			}
			if err := doc.add(spec, hook.EventStop, "'/opt/ax' hook run stop --host claude"); err != nil {
				t.Fatal(err)
			}
			installed, err := doc.encode()
			if err != nil {
				t.Fatal(err)
			}
			rec := hookReceipt{Host: "claude", Files: []hookFileRecord{{Path: path, Existed: true, Original: []byte(before), Mode: 0600, After: digest(installed), Events: []string{"stop"}}}}
			if err := writeHookReceipt(rec); err != nil {
				t.Fatal(err)
			}
			user := strings.Replace(string(installed), "/opt/ax", "/home/user/bin/ax", 1)
			writeTestFile(t, path, user)
			if events, err := HookStatus("claude"); err != nil || len(events) != 0 {
				t.Fatal(events, err)
			}
			if migrate {
				if _, err := InstallHooks(t.Context(), "claude", []hook.Event{hook.EventPrompt}, false); err != nil {
					t.Fatal(err)
				}
				if events, err := HookStatus("claude"); err != nil || !slices.Equal(events, []hook.Event{hook.EventPrompt}) {
					t.Fatal(events, err)
				}
			}
			if _, err := RemoveHooks(t.Context(), "claude", false); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != user {
				t.Fatalf("%s, %v", data, err)
			}
		})
	}
}

func TestEditedLegacyReceiptPreservesActiveNativeHooksOnConflict(t *testing.T) {
	for _, op := range []string{"remove", "migrate"} {
		t.Run(op, func(t *testing.T) {
			const before = `{"theme":"light"}`
			path := hookTestSetup(t, before)
			spec, _, _ := hookSpecFor("claude")
			// The original installer rewrote the document after each event.
			install := func(input []byte, event hook.Event) []byte {
				t.Helper()
				doc, err := parseHookDocument(input, path)
				if err != nil {
					t.Fatal(err)
				}
				cmd, err := hookCommand(spec, event, "claude")
				if err != nil {
					t.Fatal(err)
				}
				if err := doc.add(spec, event, cmd); err != nil {
					t.Fatal(err)
				}
				out, err := doc.encode()
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			first := install([]byte(before), hook.EventPrompt)
			edited := bytes.Replace(first, []byte("light"), []byte("dark"), 1)
			second := install(edited, hook.EventStop)
			writeTestFile(t, path, string(second))
			rec := hookReceipt{Host: "claude", Files: []hookFileRecord{{Path: path, Existed: true, Edited: true, Mode: 0600, After: digest(second), Events: []string{"prompt", "stop"}}}}
			if err := writeHookReceipt(rec); err != nil {
				t.Fatal(err)
			}
			receipt, err := hookReceiptPath("claude")
			if err != nil {
				t.Fatal(err)
			}
			old, err := os.ReadFile(receipt)
			if err != nil {
				t.Fatal(err)
			}
			if op == "remove" {
				_, err = RemoveHooks(t.Context(), "claude", false)
			} else {
				_, err = InstallHooks(t.Context(), "claude", []hook.Event{hook.EventStop}, false)
			}
			if err == nil || !strings.Contains(err.Error(), "ax hook off claude") || !strings.Contains(err.Error(), path) {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, second) {
				t.Fatal("hook file changed", err)
			}
			got, err = os.ReadFile(receipt)
			if err != nil || !bytes.Equal(got, old) {
				t.Fatal("receipt changed", err)
			}
			writeTestFile(t, path, `{"theme":"dark"}`)
			if _, err := RemoveHooks(t.Context(), "claude", false); err != nil {
				t.Fatal(err)
			}
			got, err = os.ReadFile(path)
			if err != nil || string(got) != `{"theme":"dark"}` {
				t.Fatal("setting lost", err)
			}
			if _, err := os.Stat(receipt); !os.IsNotExist(err) {
				t.Fatal("resolved receipt remains", err)
			}
		})
	}
}
