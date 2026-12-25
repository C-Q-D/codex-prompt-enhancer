package launcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	user32                  = windows.NewLazySystemDLL("user32.dll")
	getProcessPackageFamily = kernel32.NewProc("GetPackageFamilyName")
	messageBox              = user32.NewProc("MessageBoxW")
)

func Run(ctx context.Context, opts Options) error {
	return run(ctx, opts, platform{
		claim:    claimInstance,
		lookup:   findInstall,
		running:  codexRunning,
		start:    startDesktop,
		endpoint: findEndpoint,
		activate: activateWindow,
		notify:   showNotice,
	})
}

const discoverInstall = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
Import-Module (Join-Path $PSHOME 'Modules/Appx/Appx.psd1')
$package = Get-AppxPackage -Name 'OpenAI.Codex' -PackageTypeFilter Main |
    Where-Object PackageFamilyName -eq '` + officialPackageFamily + `' | Sort-Object Version -Descending | Select-Object -First 1
if ($null -eq $package) { exit 3 }
$manifest = Get-AppxPackageManifest -Package $package.PackageFullName
$entry = $manifest.Package.Applications.Application | Where-Object Id -eq 'App' | Select-Object -First 1
[pscustomobject]@{
    PackageRoot = $package.InstallLocation
    PackageFamilyName = $package.PackageFamilyName
    Entry = $entry.Executable
} | ConvertTo-Json -Compress
`

func findInstall(ctx context.Context) (Install, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return Install{}, err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", discoverInstall)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := cmd.Output()
	if ctx.Err() != nil {
		return Install{}, ctx.Err()
	}
	var status *exec.ExitError
	if errors.As(err, &status) && status.ExitCode() == 3 {
		return Install{}, ErrNotInstalled
	}
	if err != nil {
		return Install{}, fmt.Errorf("无法查询当前用户的 Codex 安装包: %w", err)
	}
	return decodeInstall(output)
}

func codexRunning(install Install) (bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(snapshot)

	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		return false, err
	}
	target := filepath.Base(install.DesktopEXE)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snapshot, &entry); ; err = windows.Process32Next(snapshot, &entry) {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), target) {
			continue
		}
		var candidateSession uint32
		if windows.ProcessIdToSessionId(entry.ProcessID, &candidateSession) != nil || candidateSession != session {
			continue
		}
		match, err := isCodexProcess(entry.ProcessID, install)
		if err != nil || match {
			return match, err
		}
	}
}

func isCodexProcess(pid uint32, install Install) (bool, error) {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return false, nil // The snapshot's process exited.
	}
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(proc)

	var family [256]uint16
	familyLen := uint32(len(family))
	code, _, _ := getProcessPackageFamily.Call(uintptr(proc), uintptr(unsafe.Pointer(&familyLen)), uintptr(unsafe.Pointer(&family[0])))
	switch windows.Errno(code) {
	case 0:
		if strings.EqualFold(windows.UTF16ToString(family[:]), install.PackageFamilyName) {
			return true, nil
		}
	case windows.APPMODEL_ERROR_NO_PACKAGE:
	default:
		return false, windows.Errno(code)
	}

	var fullPath [32768]uint16
	pathLen := uint32(len(fullPath))
	if err := windows.QueryFullProcessImageName(proc, 0, &fullPath[0], &pathLen); err != nil {
		return false, err
	}
	return matchesDesktopImage(windows.UTF16ToString(fullPath[:pathLen]), install), nil
}

type observedProcess struct {
	process *os.Process
	stop    windows.Handle
	done    chan struct{}
}

func startDesktop(install Install, url string) (desktopProcess, error) {
	return observeCommand(install.DesktopEXE, filepath.Dir(install.DesktopEXE),
		withEnvironment(os.Environ(), "CODEX_APP_SERVER_WS_URL", url),
		"--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1")
}

func observeCommand(executable, dir string, env []string, args ...string) (*observedProcess, error) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		windows.CloseHandle(stop)
		return nil, err
	}
	defer null.Close()
	process, err := os.StartProcess(executable, append([]string{executable}, args...), &os.ProcAttr{
		Dir: dir, Env: env, Files: []*os.File{null, null, null},
		Sys: &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW},
	})
	if err != nil {
		windows.CloseHandle(stop)
		return nil, err
	}
	observed := &observedProcess{process: process, stop: stop, done: make(chan struct{})}
	go func() {
		defer close(observed.done)
		_ = process.WithHandle(func(handle uintptr) {
			_, _ = windows.WaitForMultipleObjects([]windows.Handle{stop, windows.Handle(handle)}, false, windows.INFINITE)
		})
	}()
	return observed, nil
}

func (p *observedProcess) PID() uint32           { return uint32(p.process.Pid) }
func (p *observedProcess) Done() <-chan struct{} { return p.done }
func (p *observedProcess) Close() error {
	if err := windows.SetEvent(p.stop); err != nil {
		return err
	}
	<-p.done
	return errors.Join(windows.CloseHandle(p.stop), p.process.Release())
}

func showNotice(body string) {
	title, _ := windows.UTF16PtrFromString("Codex Prompt Enhancer")
	message, err := windows.UTF16PtrFromString(body)
	if err != nil {
		return
	}
	const mbIconInformation = 0x40
	messageBox.Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), mbIconInformation)
	runtime.KeepAlive(message)
	runtime.KeepAlive(title)
}
