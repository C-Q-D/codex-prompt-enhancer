package main

import (
	"strings"
	"sync/atomic"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

// The temporary management-window fixture is independent of user files.
type workspaceExample struct {
	manager.ExampleBackend
	failScan atomic.Bool
}

func newWorkspaceExample(failOnce bool) *workspaceExample {
	fixture := &workspaceExample{}
	fixture.failScan.Store(failOnce)
	return fixture
}

const demoLibraryID = "manager-example"
const demoActive = "开发/前端设计/界面优化.md"

func (*workspaceExample) LibraryStatus() manager.Result[manager.LibraryState] {
	state := manager.LibraryState{
		LibraryID: demoLibraryID,
		Root:      `D:\提示词库\我的提示词`,
		Active:    manager.ActiveSelection{Status: manager.ActiveReady, Path: demoActive},
	}
	return manager.Result[manager.LibraryState]{Value: &state}
}

var demoDirectories = []manager.Directory{
	{Path: "开发", Name: "开发"},
	{Path: "开发/前端设计", Name: "前端设计"},
	{Path: "开发/后端开发", Name: "后端开发"},
	{Path: "开发/代码审查", Name: "代码审查"},
	{Path: "文档写作", Name: "文档写作"},
	{Path: "需求分析", Name: "需求分析"},
}

var demoPrompts = []manager.PromptCard{
	{Path: "开发/前端设计/交互动效.md", Name: "交互动效", Preview: "梳理用户操作后的状态变化，补充必要的反馈和过渡，让用户清楚下一步可以做什么。"},
	{Path: demoActive, Name: "界面优化", Preview: "保留现有功能和操作流程，从布局层级、视觉一致性和交互反馈三个方面改进界面。"},
	{Path: "开发/前端设计/可用性检查.md", Name: "可用性检查", Preview: "从用户完成任务的过程出发，检查容易误解的操作和提示。"},
	{Path: "开发/前端设计/响应式布局.md", Name: "响应式布局", Preview: "说明不同窗口宽度下，导航、内容区和工具栏如何变化。"},
	{Path: "开发/前端设计/页面还原.md", Name: "页面还原", Preview: "结合参考图补充页面结构、组件间距与字体层级要求。"},
	{Path: "开发/前端设计/组件设计.md", Name: "组件设计", Preview: "明确组件的用途、可交互区域以及各种状态下的表现。"},
	{Path: "通用优化.md", Name: "通用优化", Preview: "梳理目标和约束条件，保留原始意图。"},
	{Path: "开发/后端开发/接口设计.md", Name: "接口设计", Preview: "明确接口参数和错误处理。"},
	{Path: "开发/代码审查/审查变更.md", Name: "审查变更", Preview: "重点检查行为变化和回归风险。"},
	{Path: "文档写作/技术文档.md", Name: "技术文档", Preview: "按读者的使用顺序组织内容。"},
	{Path: "需求分析/需求澄清.md", Name: "需求澄清", Preview: "整理需求和待确认的关键问题。"},
}

func (fixture *workspaceExample) ScanLibrary(libraryID manager.LibraryID) manager.Result[manager.LibrarySnapshot] {
	if libraryID != demoLibraryID {
		return demoFailure[manager.LibrarySnapshot](manager.ErrorStaleLibrary, "提示词库已切换，请重试。")
	}
	if fixture.failScan.Swap(false) {
		return demoFailure[manager.LibrarySnapshot](manager.ErrorIO, "暂时无法读取示例提示词库。")
	}
	snapshot := manager.LibrarySnapshot{
		Library:     *fixture.LibraryStatus().Value,
		Directories: demoDirectories,
		Prompts:     demoPrompts,
	}
	return manager.Result[manager.LibrarySnapshot]{Value: &snapshot}
}

func (*workspaceExample) ReadPrompt(file manager.EntryRef) manager.Result[manager.PromptDocument] {
	if file.LibraryID != demoLibraryID {
		return demoFailure[manager.PromptDocument](manager.ErrorStaleLibrary, "提示词库已切换，请重试。")
	}
	for _, prompt := range demoPrompts {
		if prompt.Path != file.Path {
			continue
		}
		markdown := "# " + prompt.Name + "\n\n" + prompt.Preview + "\n"
		if prompt.Path == demoActive {
			markdown += "\n## 优化要求\n\n1. 明确用户最常执行的操作，让主要入口容易找到。\n2. 沿用项目现有的组件、字体和间距规范。\n3. 补充加载、空白和操作失败时的界面反馈。\n\n## 输出方式\n\n直接给出优化后的完整提示词，保留用户已经明确的限制条件。\n"
		}
		document := manager.PromptDocument{File: file, Markdown: strings.TrimSpace(markdown), Version: "example-1"}
		return manager.Result[manager.PromptDocument]{Value: &document}
	}
	return demoFailure[manager.PromptDocument](manager.ErrorNotFound, "找不到该示例文件。")
}

func (fixture *workspaceExample) ReadActivePrompt() manager.Result[manager.PromptDocument] {
	return fixture.ReadPrompt(manager.EntryRef{LibraryID: demoLibraryID, Path: demoActive})
}

func demoFailure[T any](code manager.ErrorCode, message string) manager.Result[T] {
	return manager.Result[T]{Error: &manager.Failure{Code: code, Message: message}}
}
