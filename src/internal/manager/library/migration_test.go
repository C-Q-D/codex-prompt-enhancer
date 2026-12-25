package library_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/assets/prompts"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/editor"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/library"
)

const (
	migrationWorkerFlag = "ENHANCER_MIGRATION_TEST_WORKER"
	migrationActive     = "开发/代码/检查.MD"
	migrationText       = "# 检查\r\n\r\n保留原始 Markdown。\r\n"
)

func TestMigrateLibrary(t *testing.T) {
	exe, root, cwd := migrationFixture(t)
	target := filepath.Join(filepath.Dir(root), "迁移目标")
	makeDir(t, target)
	runMigrationWorker(t, exe, cwd, "migrate", root, target)
	assertConfig(t, filepath.Dir(exe), target, migrationActive)
	runMigrationWorker(t, exe, cwd, "restore", target, "")
	for _, dir := range []string{root, target} {
		assertFile(t, filepath.Join(dir, filepath.FromSlash(migrationActive)), migrationText)
		assertFile(t, filepath.Join(dir, "另一份.md"), "第二份原文\n")
		assertFile(t, filepath.Join(dir, prompts.DefaultName), prompts.DefaultMarkdown)
		empty := filepath.Join(dir, "开发", "空分类")
		if entries, err := os.ReadDir(empty); err != nil || len(entries) != 0 {
			t.Fatalf("expected empty classification %q: %v, %v", empty, entries, err)
		}
	}
	assertFile(t, filepath.Join(root, "未纳入库.txt"), "无关文件")
	assertMissing(t, filepath.Join(target, "未纳入库.txt"))
}

func TestMigrationPreservesObservedActiveLoss(t *testing.T) {
	exe, root, cwd := migrationFixture(t)
	target := filepath.Join(filepath.Dir(root), "迁移失效状态")
	makeDir(t, target)
	sourceFile := filepath.Join(root, filepath.FromSlash(migrationActive))
	if err := os.Remove(sourceFile); err != nil {
		t.Fatal(err)
	}
	runMigrationWorker(t, exe, cwd, "restore-missing", root, "")
	assertMissingConfig(t, filepath.Dir(exe), root, migrationActive)

	writeFile(t, sourceFile, "同路径上的替代正文")
	runMigrationWorker(t, exe, cwd, "migrate-missing", root, target)
	assertFile(t, filepath.Join(target, filepath.FromSlash(migrationActive)), "同路径上的替代正文")
	assertMissingConfig(t, filepath.Dir(exe), target, migrationActive)
	runMigrationWorker(t, exe, cwd, "restore-missing", target, "")

	final := filepath.Join(filepath.Dir(root), "重新启用后迁移")
	makeDir(t, final)
	runMigrationWorker(t, exe, cwd, "reselect-migrate", target, final)
	assertConfig(t, filepath.Dir(exe), final, migrationActive)
	runMigrationWorker(t, exe, cwd, "restore-reselected", final, "")
}

func TestInvalidMigrationTargetsLeaveOriginalLibrary(t *testing.T) {
	for _, scenario := range []string{"same", "child", "nonempty", "cancel", "stale"} {
		t.Run(scenario, func(t *testing.T) {
			exe, root, cwd := migrationFixture(t)
			var target string
			switch scenario {
			case "same":
				target = root
				if runtime.GOOS == "windows" {
					target = strings.ToUpper(target)
				}
			case "child":
				target = filepath.Join(root, "开发", "空分类")
			case "nonempty", "stale":
				target = filepath.Join(filepath.Dir(root), "另一个目录")
				makeDir(t, target)
			}
			if scenario == "nonempty" {
				writeFile(t, filepath.Join(target, "已有文件.txt"), "保留")
			}
			runMigrationWorker(t, exe, cwd, scenario, root, target)
			assertConfig(t, filepath.Dir(exe), root, migrationActive)
			assertFile(t, filepath.Join(root, filepath.FromSlash(migrationActive)), migrationText)
			if scenario == "nonempty" {
				assertFile(t, filepath.Join(target, "已有文件.txt"), "保留")
			}
			if scenario == "child" || scenario == "stale" || scenario == "nonempty" {
				assertMissing(t, filepath.Join(target, "开发"))
			}
		})
	}
}

func TestNewLibraryUsesSelectedDefaultOnly(t *testing.T) {
	for _, existing := range []bool{false, true} {
		scenario := "new"
		if existing {
			scenario = "new-existing"
		}
		t.Run(scenario, func(t *testing.T) {
			exe, root, cwd := migrationFixture(t)
			target := filepath.Join(filepath.Dir(root), "另一套提示词")
			makeDir(t, target)
			writeFile(t, filepath.Join(target, "已有元提示词.md"), "保留")
			defaultText := prompts.DefaultMarkdown
			if existing {
				defaultText = "用户的默认提示词"
				writeFile(t, filepath.Join(target, prompts.DefaultName), defaultText)
			}
			runMigrationWorker(t, exe, cwd, scenario, root, target)
			assertConfig(t, filepath.Dir(exe), target, prompts.DefaultName)
			assertFile(t, filepath.Join(target, prompts.DefaultName), defaultText)
			assertFile(t, filepath.Join(target, "已有元提示词.md"), "保留")
			assertMissing(t, filepath.Join(target, "开发"))
			assertFile(t, filepath.Join(root, filepath.FromSlash(migrationActive)), migrationText)
		})
	}
}

func TestMigrationConfigCommitFailurePreservesOldSelection(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("open configuration blocks replacement on Windows")
	}
	exe, root, cwd := migrationFixture(t)
	target := filepath.Join(filepath.Dir(root), "无法切换时保留副本")
	makeDir(t, target)
	runMigrationWorker(t, exe, cwd, "config-locked", root, target)
	assertConfig(t, filepath.Dir(exe), root, migrationActive)
	assertFile(t, filepath.Join(root, filepath.FromSlash(migrationActive)), migrationText)
	assertFile(t, filepath.Join(target, filepath.FromSlash(migrationActive)), migrationText)
	runMigrationWorker(t, exe, cwd, "restore", root, "")
}

func migrationFixture(t *testing.T) (exe, root, cwd string) {
	t.Helper()
	exe, root, cwd = fixture(t)
	runWorker(t, exe, cwd, "initialize", root)
	makeDir(t, filepath.Join(root, "开发"))
	makeDir(t, filepath.Join(root, "开发", "代码"))
	makeDir(t, filepath.Join(root, "开发", "空分类"))
	writeFile(t, filepath.Join(root, filepath.FromSlash(migrationActive)), migrationText)
	writeFile(t, filepath.Join(root, "另一份.md"), "第二份原文\n")
	writeFile(t, filepath.Join(root, "未纳入库.txt"), "无关文件")
	runMigrationWorker(t, exe, cwd, "activate", root, "")
	return exe, root, cwd
}

func runMigrationWorker(t *testing.T, exe, cwd, scenario, root, target string) {
	t.Helper()
	cmd := exec.Command(exe, "-test.run=^TestMigrationWorker$", "--", scenario, root, target)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), migrationWorkerFlag+"=isolated")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", scenario, err, out)
	}
}

func TestMigrationWorker(t *testing.T) {
	if os.Getenv(migrationWorkerFlag) != "isolated" {
		return
	}
	index := slices.Index(os.Args, "--")
	if index < 0 || len(os.Args) != index+4 {
		t.Fatal("migration worker requires an isolated scenario, root and target")
	}
	scenario, root, target := os.Args[index+1], os.Args[index+2], os.Args[index+3]
	mode, title := manager.LibraryMigrate, "迁移现有提示词库"
	if strings.HasPrefix(scenario, "new") {
		mode, title = manager.LibraryNew, "新建提示词库"
	}
	pickerCalls := 0
	lib := library.Open(func(actualTitle string) (string, error) {
		pickerCalls++
		if actualTitle != title {
			t.Fatalf("unexpected native picker title: %q", actualTitle)
		}
		return target, nil
	})

	status := lib.LibraryStatus()
	if status.Error != nil || status.Value == nil {
		t.Fatalf("unable to read original library: %+v", status)
	}
	previous := *status.Value
	if scenario == "activate" {
		active := lib.CommitActivePrompt(manager.EntryRef{LibraryID: previous.LibraryID, Path: migrationActive})
		assertState(t, active.Value, root, migrationActive, manager.ActiveReady)
		return
	}
	expectedStatus := manager.ActiveReady
	if scenario == "reselect-migrate" || scenario == "migrate-missing" || scenario == "restore-missing" {
		expectedStatus = manager.ActiveMissing
	}
	assertState(t, &previous, root, migrationActive, expectedStatus)
	if scenario == "restore-reselected" || scenario == "reselect-migrate" {
		read := editor.New(lib.LibraryStatus).ReadPrompt
		if scenario == "reselect-migrate" {
			assertFailure(t, lib.ReadActivePrompt(read).Error, manager.ErrorNotFound)
			selected := lib.SetActivePrompt(manager.EntryRef{LibraryID: previous.LibraryID, Path: migrationActive})
			assertState(t, selected.Value, root, migrationActive, manager.ActiveReady)
			expectedStatus = manager.ActiveReady
		}
		doc := lib.ReadActivePrompt(read)
		if doc.Error != nil || doc.Value == nil || doc.Value.Markdown != "同路径上的替代正文" {
			t.Fatalf("expected replacement after reselection: %+v", doc)
		}
		if scenario == "restore-reselected" {
			return
		}
	}
	if scenario == "restore" || scenario == "restore-missing" {
		return
	}
	if scenario == "config-locked" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(filepath.Join(filepath.Dir(exe), "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
	}
	request := manager.LibraryChangeRequest{LibraryID: previous.LibraryID, Mode: mode}
	if scenario == "stale" {
		request.LibraryID = "superseded-library"
	}
	result := lib.ChooseLibrary(request)
	switch scenario {
	case "reselect-migrate", "migrate", "migrate-missing", "new", "new-existing":
		active := migrationActive
		if mode == manager.LibraryNew {
			active = prompts.DefaultName
		}
		if result.Error != nil || result.Value == nil || result.Value.Cancelled || pickerCalls != 1 {
			t.Fatalf("change library failed: value %+v, error %+v, picker calls %d", result.Value, result.Error, pickerCalls)
		}
		assertState(t, result.Value.State, target, active, expectedStatus)
		if result.Value.State.LibraryID == previous.LibraryID {
			t.Fatal("successful change reused the old library ID")
		}
		return
	case "same", "child":
		assertFailure(t, result.Error, manager.ErrorInvalidPath)
	case "nonempty":
		assertFailure(t, result.Error, manager.ErrorTargetNotEmpty)
	case "cancel":
		if result.Error != nil || result.Value == nil || !result.Value.Cancelled || result.Value.State != nil {
			t.Fatalf("unexpected cancelled selection: %+v", result)
		}
	case "stale":
		assertFailure(t, result.Error, manager.ErrorStaleLibrary)
		if pickerCalls != 0 {
			t.Fatal("stale selection opened the native picker")
		}
	case "config-locked":
		assertFailure(t, result.Error, manager.ErrorConfigWrite)
		if !strings.Contains(result.Error.Message, "保留已核对的副本") {
			t.Fatalf("config failure did not disclose the copy: %q", result.Error.Message)
		}
	default:
		t.Fatalf("unknown test scenario %q", scenario)
	}
	after := lib.LibraryStatus()
	if after.Error != nil || after.Value == nil || *after.Value != previous {
		t.Fatalf("failed or cancelled change altered the selected library: %+v, %+v", after.Value, after.Error)
	}
}
