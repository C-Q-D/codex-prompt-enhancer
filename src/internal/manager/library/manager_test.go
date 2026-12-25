package library_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/assets/prompts"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/library"
)

const workerFlag = "CPE_M01_TEST_WORKER"

func TestPortableInitialization(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, string)
		verify  func(*testing.T, string)
	}{
		{name: "M01-AC01_empty"},
		{
			name: "M01-AC01_existing_other",
			prepare: func(t *testing.T, root string) {
				writeFile(t, filepath.Join(root, "另一份.md"), "原始内容")
			},
			verify: func(t *testing.T, root string) {
				assertFile(t, filepath.Join(root, "另一份.md"), "原始内容")
			},
		},
		{
			name: "M01-AC02_same_name",
			prepare: func(t *testing.T, root string) {
				writeFile(t, filepath.Join(root, prompts.DefaultName), "根目录中的自定义内容")
			},
			verify: func(t *testing.T, root string) {
				assertFile(t, filepath.Join(root, prompts.DefaultName), "根目录中的自定义内容")
			},
		},
		{
			name: "M01-AC03_nested_same_name",
			prepare: func(t *testing.T, root string) {
				nested := filepath.Join(root, "分类")
				makeDir(t, nested)
				writeFile(t, filepath.Join(nested, prompts.DefaultName), "分类已有内容")
			},
			verify: func(t *testing.T, root string) {
				assertFile(t, filepath.Join(root, "分类", prompts.DefaultName), "分类已有内容")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe, root, cwd := fixture(t)
			if tc.prepare != nil {
				tc.prepare(t, root)
			}
			wantDefault := readIfPresent(t, filepath.Join(root, prompts.DefaultName))
			if wantDefault == nil {
				wantDefault = []byte(prompts.DefaultMarkdown)
			}

			runWorker(t, exe, cwd, "initialize", root)
			assertFile(t, filepath.Join(root, prompts.DefaultName), string(wantDefault))
			if tc.verify != nil {
				tc.verify(t, root)
			}
			assertConfig(t, filepath.Dir(exe), root, prompts.DefaultName)
			assertNoConfig(t, cwd)
		})
	}
}

func setTemplateFile(t *testing.T, root, contents string, delta time.Duration) {
	t.Helper()
	path := filepath.Join(root, prompts.DefaultName)
	writeFile(t, path, contents)
	stamp := prompts.DefaultVersionTime().Add(delta)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultTemplateRefresh(t *testing.T) {
	for _, tc := range []struct {
		name, contents string
		delta          time.Duration
		update         bool
	}{
		{"old-short", "自定义", -time.Second, true},
		{"old-long", prompts.DefaultMarkdown + "extra", -time.Second, true},
		{"old-same-byte-count", strings.Repeat("x", len(prompts.DefaultMarkdown)), -time.Second, false},
		{"equal-time", "custom", 0, false},
		{"newer", "custom", time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe, root, cwd := fixture(t)
			setTemplateFile(t, root, tc.contents, tc.delta)
			runWorker(t, exe, cwd, "initialize", root)
			want := tc.contents
			if tc.update {
				want = prompts.DefaultMarkdown
			}
			assertFile(t, filepath.Join(root, prompts.DefaultName), want)
			assertConfig(t, filepath.Dir(exe), root, prompts.DefaultName)
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
				t.Fatalf("unexpected library files: %v (%v)", entries, err)
			}
		})
	}
}

func TestDefaultRefreshOnNewAndReselectOnly(t *testing.T) {
	for _, scenario := range []string{"reselect", "new", "migrate"} {
		t.Run(scenario, func(t *testing.T) {
			exe, root, cwd := migrationFixture(t)
			target := root
			if scenario != "reselect" {
				target = filepath.Join(filepath.Dir(root), "target")
				makeDir(t, target)
			}
			setTemplateFile(t, root, "old", -time.Hour)
			runMigrationWorker(t, exe, cwd, "restore", root, "")
			assertFile(t, filepath.Join(root, prompts.DefaultName), "old")
			if scenario == "migrate" {
				runMigrationWorker(t, exe, cwd, "migrate", root, target)
				assertFile(t, filepath.Join(target, prompts.DefaultName), "old")
			} else {
				if scenario == "new" {
					setTemplateFile(t, target, "old", -time.Hour)
				}
				runMigrationWorker(t, exe, cwd, "new", root, target)
				assertFile(t, filepath.Join(target, prompts.DefaultName), prompts.DefaultMarkdown)
				assertConfig(t, filepath.Dir(exe), target, prompts.DefaultName)
			}
		})
	}
}

func TestDefaultRefreshConfigRace(t *testing.T) {
	exe, root, cwd := fixture(t)
	const original = "original\x00\xff\r\n"
	setTemplateFile(t, root, original, -time.Hour)
	path := filepath.Join(root, prompts.DefaultName)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	runWorker(t, exe, cwd, "config-race", root)
	assertFile(t, path, original)
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("rollback changed modification time from %v to %v", before.ModTime(), after.ModTime())
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 2 {
		t.Fatalf("unexpected library files: %v (%v)", entries, err)
	}
}

func TestRestartRestoresWithoutSeeding(t *testing.T) {
	exe, root, cwd := fixture(t)
	runWorker(t, exe, cwd, "initialize", root)
	otherCWD := filepath.Join(filepath.Dir(cwd), "another-cwd")
	makeDir(t, otherCWD)
	runWorker(t, exe, otherCWD, "restore", root)
	if err := os.Remove(filepath.Join(root, prompts.DefaultName)); err != nil {
		t.Fatal(err)
	}
	runWorker(t, exe, otherCWD, "restore-missing", root)
	assertMissing(t, filepath.Join(root, prompts.DefaultName))
	assertMissingConfig(t, filepath.Dir(exe), root, prompts.DefaultName)
	assertNoConfig(t, otherCWD)
}

func TestCancelledAndFailedInitialization(t *testing.T) {
	for _, scenario := range []string{"cancel", "picker-error", "invalid-target", "config-blocked", "config-race"} {
		t.Run(scenario, func(t *testing.T) {
			exe, root, cwd := fixture(t)
			runWorker(t, exe, cwd, scenario, root)
			if scenario != "config-blocked" && scenario != "config-race" {
				assertNoConfig(t, filepath.Dir(exe))
			}
			assertNoConfig(t, cwd)
			if scenario != "config-race" {
				assertMissing(t, filepath.Join(root, prompts.DefaultName))
			}
			pending, err := filepath.Glob(filepath.Join(filepath.Dir(exe), ".config-*.tmp"))
			if err != nil || len(pending) != 0 {
				t.Fatalf("staged config residue: %v (%v)", pending, err)
			}
		})
	}
}

func TestExistingDefaultExtensionCase(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows case-insensitive naming")
	}
	exe, root, cwd := fixture(t)
	name := strings.TrimSuffix(prompts.DefaultName, ".md") + ".MD"
	writeFile(t, filepath.Join(root, name), "实际文件名保留大小写")
	runWorker(t, exe, cwd, "initialize-case", root)
	assertConfig(t, filepath.Dir(exe), root, name)
	assertFile(t, filepath.Join(root, name), "实际文件名保留大小写")
}

func TestExistingConfigCannotBeOverwrittenByInitialization(t *testing.T) {
	exe, root, cwd := fixture(t)
	configPath := filepath.Join(filepath.Dir(exe), "config.json")
	writeFile(t, configPath, "{损坏的 JSON")
	runWorker(t, exe, cwd, "broken-config", root)
	assertFile(t, configPath, "{损坏的 JSON")
	assertMissing(t, filepath.Join(root, prompts.DefaultName))
}

func TestRefuseNonFileDefault(t *testing.T) {
	exe, root, cwd := fixture(t)
	occupied := filepath.Join(root, prompts.DefaultName)
	makeDir(t, occupied)
	writeFile(t, filepath.Join(occupied, "说明.md"), "用户原文")
	runWorker(t, exe, cwd, "invalid-default", root)
	assertNoConfig(t, filepath.Dir(exe))
	assertFile(t, filepath.Join(occupied, "说明.md"), "用户原文")
}

const secondaryPrompt = "备用元提示词.md"
const renamedPrompt = "改名后的元提示词.md"

func TestCommitActivePrompt(t *testing.T) {
	exe, root, cwd := fixture(t)
	runWorker(t, exe, cwd, "initialize", root)
	writeFile(t, filepath.Join(root, secondaryPrompt), "备用文字")
	// Accept the slash-delimited absolute root shown in the configuration docs.
	data, err := json.Marshal(map[string]string{
		"libraryRoot": filepath.ToSlash(root), "activePrompt": prompts.DefaultName,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(filepath.Dir(exe), "config.json"), string(data))

	runWorker(t, exe, cwd, "commit-active", root)
	assertConfigWithRoot(t, filepath.Dir(exe), filepath.ToSlash(root), secondaryPrompt)
	runWorker(t, exe, cwd, "move-active", root)
	assertConfigWithRoot(t, filepath.Dir(exe), filepath.ToSlash(root), renamedPrompt)
	assertFile(t, filepath.Join(root, renamedPrompt), "备用文字")
	runWorker(t, exe, cwd, "restore-renamed", root)
}

func TestFailedActiveCommitPreservesSelection(t *testing.T) {
	for _, change := range []string{"external", "removed", "blocked"} {
		t.Run(change, func(t *testing.T) {
			exe, root, cwd := fixture(t)
			runWorker(t, exe, cwd, "initialize", root)
			writeFile(t, filepath.Join(root, secondaryPrompt), "备用文字")
			runWorker(t, exe, cwd, "reject-config-"+change, root)
			switch change {
			case "external":
				assertConfigWithRoot(t, filepath.Dir(exe), root, "")
			case "removed":
				assertNoConfig(t, filepath.Dir(exe))
			case "blocked":
				if info, err := os.Stat(filepath.Join(filepath.Dir(exe), "config.json")); err != nil || !info.IsDir() {
					t.Fatalf("config directory changed: %v", err)
				}
			}
			pending, err := filepath.Glob(filepath.Join(filepath.Dir(exe), ".config-*.tmp"))
			if err != nil || len(pending) != 0 {
				t.Fatalf("staged config residue: %v (%v)", pending, err)
			}
		})
	}
}

// The worker calls the production entry points from a copy of the test EXE,
// so no test can create or overwrite configuration beside a program in use.
func TestPortableWorker(t *testing.T) {
	if os.Getenv(workerFlag) != "isolated" {
		return
	}
	index := slices.Index(os.Args, "--")
	if index < 0 || len(os.Args) != index+3 {
		t.Fatal("portable test helper called without scenario and sample directory")
	}
	scenario, root := os.Args[index+1], os.Args[index+2]
	activeName := prompts.DefaultName
	if scenario == "initialize-case" {
		activeName = strings.TrimSuffix(activeName, ".md") + ".MD"
	}
	picks := 0
	m := library.Open(func(title string) (string, error) {
		picks++
		if title != "选择存储目录" {
			t.Fatalf("unexpected picker title: %q", title)
		}
		switch scenario {
		case "cancel":
			return "", nil
		case "picker-error":
			return "", errors.New("sample picker error")
		case "invalid-target":
			return filepath.Join(root, "不存在"), nil
		case "config-blocked":
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			makeDir(t, filepath.Join(filepath.Dir(exe), "config.json"))
			return root, nil
		case "config-race":
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			previousRoot := filepath.Join(root, "另一个库")
			makeDir(t, previousRoot)
			data, err := json.Marshal(map[string]string{
				"libraryRoot": previousRoot, "activePrompt": "",
			})
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(filepath.Dir(exe), "config.json"), string(data))
		}
		return root, nil
	})

	status := m.LibraryStatus()
	request := manager.LibraryChangeRequest{Mode: manager.LibraryInitialize}
	switch {
	case scenario == "commit-active", scenario == "move-active", strings.HasPrefix(scenario, "reject-config-"):
		if status.Error != nil || status.Value == nil {
			t.Fatalf("configured library missing: %+v", status)
		}
		testActiveCommitWorker(t, m, status.Value, scenario, root)
		return
	case scenario == "unreadable-active":
		assertFailure(t, status.Error, manager.ErrorIO)
		if status.Value != nil {
			t.Fatal("an unreadable active file must not be reported as deleted")
		}
		return
	case scenario == "restore-renamed":
		assertState(t, status.Value, root, renamedPrompt, manager.ActiveReady)
		return
	}
	switch scenario {
	case "broken-config":
		assertFailure(t, status.Error, manager.ErrorIO)
		assertFailure(t, m.ChooseLibrary(request).Error, manager.ErrorIO)
		if picks != 0 {
			t.Fatalf("opened picker with broken config")
		}
		return
	case "restore":
		assertState(t, status.Value, root, activeName, manager.ActiveReady)
	case "restore-missing":
		assertState(t, status.Value, root, activeName, manager.ActiveMissing)
	}
	if scenario == "restore" || scenario == "restore-missing" {
		assertFailure(t, m.ChooseLibrary(request).Error, manager.ErrorStaleLibrary)
		if picks != 0 {
			t.Fatalf("opened picker for a configured library")
		}
		return
	}
	if status.Error != nil || status.Value != nil {
		t.Fatalf("expected uninitialized, got %+v", status)
	}

	result := m.ChooseLibrary(request)
	switch scenario {
	case "cancel":
		if result.Error != nil || result.Value == nil || !result.Value.Cancelled || result.Value.State != nil {
			t.Fatalf("not cancelled: %+v", result)
		}
		if retry := m.ChooseLibrary(request); retry.Error != nil || retry.Value == nil || !retry.Value.Cancelled || picks != 2 {
			t.Fatalf("picker was not available after cancellation: %+v", retry)
		}
	case "picker-error":
		assertFailure(t, result.Error, manager.ErrorIO)
	case "invalid-target", "invalid-default":
		assertFailure(t, result.Error, manager.ErrorInvalidPath)
	case "config-blocked":
		assertFailure(t, result.Error, manager.ErrorConfigWrite)
	case "config-race":
		assertFailure(t, result.Error, manager.ErrorStaleLibrary)
		previousRoot := filepath.Join(root, "另一个库")
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		assertConfig(t, filepath.Dir(exe), previousRoot, "")
		assertState(t, m.LibraryStatus().Value, previousRoot, "", manager.ActiveNone)
		return
	default:
		if result.Error != nil || result.Value == nil || result.Value.Cancelled {
			t.Fatalf("initialization failed: %+v, failure %+v", result, result.Error)
		}
		assertState(t, result.Value.State, root, activeName, manager.ActiveReady)
		if after := m.LibraryStatus(); after.Error != nil || after.Value == nil || after.Value.LibraryID != result.Value.State.LibraryID {
			t.Fatalf("library ID changed before restart: %+v", after)
		}
		return
	}
	if after := m.LibraryStatus(); after.Error != nil || after.Value != nil {
		t.Fatalf("expected state to remain uninitialized: %+v", after)
	}
}

func testActiveCommitWorker(t *testing.T, m *library.Manager, state *manager.LibraryState, scenario, root string) {
	t.Helper()
	id := state.LibraryID
	switch scenario {
	case "commit-active":
		assertState(t, state, root, prompts.DefaultName, manager.ActiveReady)
		stale := m.CommitActivePrompt(manager.EntryRef{LibraryID: "stale", Path: secondaryPrompt})
		assertFailure(t, stale.Error, manager.ErrorStaleLibrary)
		invalid := m.CommitActivePrompt(manager.EntryRef{LibraryID: id, Path: "../outside.md"})
		assertFailure(t, invalid.Error, manager.ErrorInvalidPath)
		missing := m.CommitActivePrompt(manager.EntryRef{LibraryID: id, Path: "missing.md"})
		assertFailure(t, missing.Error, manager.ErrorNotFound)
	case "move-active":
		assertState(t, state, root, secondaryPrompt, manager.ActiveReady)
		if err := os.Rename(filepath.Join(root, secondaryPrompt), filepath.Join(root, renamedPrompt)); err != nil {
			t.Fatal(err)
		}
		missing := m.LibraryStatus()
		assertState(t, missing.Value, root, secondaryPrompt, manager.ActiveMissing)
		result := m.CommitActivePrompt(manager.EntryRef{LibraryID: id, Path: renamedPrompt})
		assertState(t, result.Value, root, renamedPrompt, manager.ActiveReady)
		if result.Value.LibraryID != id {
			t.Fatal("move changed the library ID")
		}
		return
	default:
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(filepath.Dir(exe), "config.json")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		switch scenario {
		case "reject-config-external":
			data, err := json.Marshal(map[string]string{
				"libraryRoot": root, "activePrompt": "",
			})
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, string(data))
		case "reject-config-blocked":
			makeDir(t, path)
		}
	}
	result := m.CommitActivePrompt(manager.EntryRef{LibraryID: id, Path: secondaryPrompt})
	if strings.HasPrefix(scenario, "reject-config-") {
		assertFailure(t, result.Error, manager.ErrorConfigWrite)
		if result.Value != nil {
			t.Fatalf("returned a new library after config failure: %+v", result)
		}
		assertState(t, m.LibraryStatus().Value, root, prompts.DefaultName, manager.ActiveReady)
		return
	}
	assertState(t, result.Value, root, secondaryPrompt, manager.ActiveReady)
	if result.Value.LibraryID != id {
		t.Fatal("enabling a prompt changed the library ID")
	}
}

func fixture(t *testing.T) (exe, root, cwd string) {
	t.Helper()
	sample := t.TempDir()
	program := filepath.Join(sample, "程序")
	root = filepath.Join(sample, "测试库")
	cwd = filepath.Join(sample, "启动目录")
	for _, directory := range []string{program, root, cwd} {
		makeDir(t, directory)
	}
	current, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	testBinary, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(program, filepath.Base(current))
	if err := os.WriteFile(exe, testBinary, 0755); err != nil {
		t.Fatal(err)
	}
	return exe, root, cwd
}

func runWorker(t *testing.T, exe, cwd, scenario, root string) {
	t.Helper()
	command := exec.Command(exe, "-test.run=^TestPortableWorker$", "--", scenario, root)
	command.Dir = cwd
	command.Env = append(os.Environ(), workerFlag+"=isolated")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", scenario, err, output)
	}
}

func makeDir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func readIfPresent(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return data
}

func assertFile(t *testing.T, path, content string) {
	t.Helper()
	if data := readIfPresent(t, path); !bytes.Equal(data, []byte(content)) || data == nil {
		t.Fatalf("unexpected contents of %q: %q", path, data)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected missing %q, got %v", path, err)
	}
}

func assertNoConfig(t *testing.T, dir string) {
	t.Helper()
	assertMissing(t, filepath.Join(dir, "config.json"))
}

func assertConfig(t *testing.T, dir, root, active string) {
	t.Helper()
	actualRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	assertConfigWithRoot(t, dir, actualRoot, active)
}

func assertMissingConfig(t *testing.T, dir, root, active string) {
	t.Helper()
	actualRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	data := readIfPresent(t, filepath.Join(dir, "config.json"))
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 3 || fields["libraryRoot"] != actualRoot ||
		fields["activePrompt"] != active || fields["activePromptMissing"] != true {
		t.Fatalf("unexpected missing selection: %q", data)
	}
}

func assertConfigWithRoot(t *testing.T, dir, actualRoot, active string) {
	t.Helper()
	data := readIfPresent(t, filepath.Join(dir, "config.json"))
	var fields map[string]string
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["activePrompt"]; !present || len(fields) != 2 ||
		fields["activePrompt"] != active || fields["libraryRoot"] != actualRoot {
		t.Fatalf("unexpected portable configuration: %q", data)
	}
}

func assertFailure(t *testing.T, failure *manager.Failure, code manager.ErrorCode) {
	t.Helper()
	if failure == nil || failure.Code != code || failure.Message == "" {
		t.Fatalf("want %s, got %+v", code, failure)
	}
}

func assertState(t *testing.T, state *manager.LibraryState, root, active string, status manager.ActiveStatus) {
	t.Helper()
	actualRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if state == nil || state.LibraryID == "" || state.Root != actualRoot || state.Active.Path != active || state.Active.Status != status {
		t.Fatalf("unexpected library state: %+v", state)
	}
}
