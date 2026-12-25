package library_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/library"
	"golang.org/x/sys/windows"
)

const organizeWorker = "CPE_M05_TEST_WORKER"

func TestOrganizeLibrary(t *testing.T) {
	executable, root, cwd := fixture(t)
	command := exec.Command(executable, "-test.run=^TestOrganizeWorker$", "--", root)
	command.Dir = cwd
	command.Env = append(os.Environ(), organizeWorker+"=isolated")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func TestOrganizeWorker(t *testing.T) {
	if os.Getenv(organizeWorker) != "isolated" {
		t.Skip("runs beside an isolated config file")
	}
	root := os.Args[len(os.Args)-1]
	lib := library.Open(func(string) (string, error) { return root, nil })
	initialized := lib.ChooseLibrary(manager.LibraryChangeRequest{Mode: manager.LibraryInitialize})
	if initialized.Error != nil || initialized.Value == nil || initialized.Value.State == nil {
		t.Fatalf("initialize: %+v", initialized.Error)
	}
	id := initialized.Value.State.LibraryID
	entry := func(path string) manager.EntryRef { return manager.EntryRef{LibraryID: id, Path: path} }
	create := func(parent, name string) manager.Result[manager.EntryRef] {
		return lib.CreateDirectory(entry(parent), name)
	}
	move := func(before, after string) manager.Result[manager.EntryRef] {
		return lib.MoveEntry(manager.MoveEntryRequest{Entry: entry(before), NewPath: after})
	}
	requireEntry := func(result manager.Result[manager.EntryRef], path string) {
		t.Helper()
		if result.Error != nil {
			t.Fatalf("%s: %s: %s", path, result.Error.Code, result.Error.Message)
		}
		if result.Value == nil || *result.Value != entry(path) {
			t.Fatalf("%s: got %+v", path, result.Value)
		}
	}

	t.Run("M05-AC01_create_and_move_subtree", func(t *testing.T) {
		requireEntry(create("", "工作"), "工作")
		requireEntry(create("工作", "子类"), "工作/子类")
		requireEntry(create("", "归档"), "归档")
		writeFile(t, filepath.Join(root, "工作", "子类", "甲.md"), "原始内容")
		writeFile(t, filepath.Join(root, "工作", "备份.txt"), "未显示的文件也一起移动")
		requireEntry(move("工作", "归档/工作"), "归档/工作")
		assertMissing(t, filepath.Join(root, "工作"))
		assertFile(t, filepath.Join(root, "归档", "工作", "子类", "甲.md"), "原始内容")
		assertFile(t, filepath.Join(root, "归档", "工作", "备份.txt"), "未显示的文件也一起移动")
	})

	t.Run("M05-AC02_reject_conflicts", func(t *testing.T) {
		writeFile(t, filepath.Join(root, "乙.md"), "原来的乙")
		requireEntry(create("", "空目录"), "空目录")
		assertFailure(t, create("", "乙.md").Error, manager.ErrorAlreadyExists)
		assertFailure(t, move("归档/工作/子类/甲.md", "乙.md").Error, manager.ErrorAlreadyExists)
		assertFailure(t, move("归档", "空目录").Error, manager.ErrorAlreadyExists)
		assertFile(t, filepath.Join(root, "归档", "工作", "子类", "甲.md"), "原始内容")
		assertFile(t, filepath.Join(root, "乙.md"), "原来的乙")
	})

	t.Run("M05-AC03_remap_active_through_rename_move_and_restart", func(t *testing.T) {
		enabled := lib.CommitActivePrompt(entry("归档/工作/子类/甲.md"))
		if enabled.Error != nil {
			t.Fatal(enabled.Error)
		}
		requireEntry(move("归档/工作/子类/甲.md", "归档/工作/子类/Note.md"), "归档/工作/子类/Note.md")
		requireEntry(move("归档/工作/子类/Note.md", "归档/工作/子类/NOTE.md"), "归档/工作/子类/NOTE.md")
		requireEntry(move("归档/工作/子类/NOTE.md", "归档/工作/NOTE.md"), "归档/工作/NOTE.md")
		requireEntry(move("归档", "归档库"), "归档库")
		requireEntry(move("归档库/工作", "空目录/工作"), "空目录/工作")
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		assertConfig(t, filepath.Dir(executable), root, "空目录/工作/NOTE.md")
		reopened := library.Open(nil).LibraryStatus()
		existingRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		assertState(t, reopened.Value, existingRoot, "空目录/工作/NOTE.md", manager.ActiveReady)
		assertFile(t, filepath.Join(root, "空目录", "工作", "NOTE.md"), "原始内容")
	})

	t.Run("M05-AC05_paths_and_component_boundary", func(t *testing.T) {
		requireEntry(create("", "空目录备份"), "空目录备份")
		assertFailure(t, move("空目录", "空目录/自己").Error, manager.ErrorInvalidPath)
		assertFailure(t, move("空目录", "空目录/工作/后代").Error, manager.ErrorInvalidPath)
		assertFailure(t, move("空目录", "../库外").Error, manager.ErrorInvalidPath)
		assertFailure(t, move("空目录", "C:/库外").Error, manager.ErrorInvalidPath)
		assertFailure(t, move("空目录", `F:\库外`).Error, manager.ErrorInvalidPath)
		assertFailure(t, move("", "无效").Error, manager.ErrorInvalidPath)
		assertFailure(t, create("", "CON").Error, manager.ErrorInvalidName)
		requireEntry(move("空目录备份", "空目录/备份"), "空目录/备份")
		assertFile(t, filepath.Join(root, "空目录", "工作", "NOTE.md"), "原始内容")
	})

	t.Run("M05_D02_refuse_to_reoccupy_missing_active_path", func(t *testing.T) {
		original := "空目录/工作/NOTE.md"
		requireEntry(create("", "新位置"), "新位置")
		requireEntry(create("", "旧分类"), "旧分类")
		requireEntry(create("新位置", "旧分类"), "新位置/旧分类")
		for _, scenario := range []struct {
			active string
			source string
			before string
			after  string
		}{
			{active: "已删除.md", source: "待整理.md", before: "待整理.md", after: "已删除.md"},
			{
				active: "旧分类/深层/当前.md", source: "新位置/旧分类/深层/当前.md",
				before: "新位置/旧分类", after: "旧分类",
			},
		} {
			activePath := filepath.Join(root, filepath.FromSlash(scenario.active))
			sourcePath := filepath.Join(root, filepath.FromSlash(scenario.source))
			for _, name := range []string{activePath, sourcePath} {
				if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, activePath, "原来的生效内容")
			writeFile(t, sourcePath, "另一份正文")
			enabled := lib.CommitActivePrompt(entry(scenario.active))
			if enabled.Error != nil {
				t.Fatal(enabled.Error)
			}
			if err := os.Remove(activePath); err != nil {
				t.Fatal(err)
			}
			if scenario.before != scenario.source {
				if err := os.Remove(filepath.Dir(activePath)); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(root, scenario.after)); err != nil {
					t.Fatal(err)
				}
			}

			blocked := move(scenario.before, scenario.after)
			assertFailure(t, blocked.Error, manager.ErrorProtected)
			assertMissing(t, activePath)
			assertFile(t, sourcePath, "另一份正文")
			state := library.Open(nil).LibraryStatus()
			assertState(t, state.Value, root, scenario.active, manager.ActiveMissing)

			enabled = lib.CommitActivePrompt(entry(original))
			if enabled.Error != nil {
				t.Fatal(enabled.Error)
			}
			requireEntry(move(scenario.before, scenario.after), scenario.after)
			assertFile(t, activePath, "另一份正文")
			state = library.Open(nil).LibraryStatus()
			assertState(t, state.Value, root, original, manager.ActiveReady)
		}
	})

	t.Run("M05-AC06_busy_file_and_config_commit_rollback", func(t *testing.T) {
		original := filepath.Join(root, "空目录", "工作", "NOTE.md")
		handlePath, err := windows.UTF16PtrFromString(original)
		if err != nil {
			t.Fatal(err)
		}
		handle, err := windows.CreateFile(handlePath, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		blocked := move("空目录/工作/NOTE.md", "空目录/工作/占用.md")
		windows.CloseHandle(handle)
		assertFailure(t, blocked.Error, manager.ErrorPermissionDenied)
		assertFile(t, original, "原始内容")
		assertMissing(t, filepath.Join(root, "空目录", "工作", "占用.md"))

		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		configPath := filepath.Join(filepath.Dir(executable), "config.json")
		configContents := string(readIfPresent(t, configPath))
		// Simulate an independent configuration edit after the manager loaded it.
		writeFile(t, configPath, configContents+"bad JSON")
		rolledBack := move("空目录/工作", "空目录/恢复")
		assertFailure(t, rolledBack.Error, manager.ErrorConfigWrite)
		if rolledBack.Value != nil {
			t.Fatalf("rolled back result has a successful path: %+v", rolledBack.Value)
		}
		assertFile(t, original, "原始内容")
		assertMissing(t, filepath.Join(root, "空目录", "恢复"))
		assertFile(t, configPath, configContents+"bad JSON")
	})
}
