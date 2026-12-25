package launcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const officialPackageFamily = "OpenAI.Codex_2p2nqsd0c76g0"

func decodeInstall(output []byte) (Install, error) {
	var record struct {
		PackageRoot       string
		PackageFamilyName string
		Entry             string
	}
	if err := json.Unmarshal(output, &record); err != nil {
		return Install{}, fmt.Errorf("无法读取 Codex 安装清单: %w", err)
	}
	pkg := filepath.Base(record.PackageRoot)
	if !filepath.IsAbs(record.PackageRoot) ||
		!strings.EqualFold(record.PackageFamilyName, officialPackageFamily) ||
		!strings.HasPrefix(strings.ToLower(pkg), "openai.codex_") ||
		!filepath.IsLocal(record.Entry) || !strings.EqualFold(filepath.Ext(record.Entry), ".exe") {
		return Install{}, errors.New("Codex 安装清单缺少可用的桌面入口")
	}
	desktop := filepath.Join(record.PackageRoot, record.Entry)
	return Install{
		PackageRoot:       record.PackageRoot,
		PackageFamilyName: record.PackageFamilyName,
		DesktopEXE:        desktop,
		CLIExecutable:     filepath.Join(filepath.Dir(desktop), "resources", "codex.exe"),
	}, nil
}

func matchesDesktopImage(image string, install Install) bool {
	if strings.EqualFold(image, install.DesktopEXE) {
		return true
	}
	// An existing process may still use the previous version's MSIX directory.
	entry, err := filepath.Rel(install.PackageRoot, install.DesktopEXE)
	if err != nil {
		return false
	}
	family := strings.SplitN(strings.ToLower(install.PackageFamilyName), "_", 2)
	if len(family) != 2 || family[1] == "" {
		return false
	}
	for folder := filepath.Dir(image); folder != filepath.Dir(folder); folder = filepath.Dir(folder) {
		if !strings.EqualFold(filepath.Dir(folder), filepath.Dir(install.PackageRoot)) {
			continue
		}
		name := strings.ToLower(filepath.Base(folder))
		return strings.HasPrefix(name, family[0]+"_") && strings.HasSuffix(name, "_"+family[1]) &&
			strings.EqualFold(image, filepath.Join(folder, entry))
	}
	return false
}

func withEnvironment(env []string, name, value string) []string {
	child := make([]string, 0, len(env)+1)
	for _, item := range env {
		key, _, _ := strings.Cut(item, "=")
		if !strings.EqualFold(key, name) {
			child = append(child, item)
		}
	}
	return append(child, name+"="+value)
}
