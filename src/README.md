# 开发指南

本目录是 Wails 工程根。无参数运行启动增强模式。仅开发入口（--open-manager 或 --hidden-manager）驻留在 Windows 通知区域，按需打开元提示词管理窗口。关闭窗口后，后台服务和通知区域图标继续运行。开发入口接入真实选库、目录浏览与元提示词编辑。两个隐藏自检入口使用内存示例库。

## 构建与验证

在 Windows x64 使用 Go 1.26+、Node 22.12 或更高版本、npm 和系统 WebView2 Evergreen Runtime。已用 Go 1.27.5、Node 24.22.3、npm 11.19.1 验证。Go 和 npm 的依赖分别由 `go.mod`、`go.sum` 和 `frontend/package-lock.json` 固定。

在仓库根执行以下命令。

```powershell
pwsh -File .\src\build\m00a.ps1 -VerifyExample
```

脚本安装锁定前端依赖，重生 TypeScript 绑定，执行类型检查、两套前端构建和 Go 测试，再编译 `src/bin/m00a/CodexPromptEnhancer.exe`。带 `-VerifyExample` 时，脚本从该 EXE 启动隐藏的真实 WebView2，核对 Go 返回的库、列表、正文、当前文件和缺文件错误。页面核对渲染的正文后向 Go 回报，进程随后退出。工作树各自拥有依赖、构建产物和 WebView2 数据。

在仓库根将相同工程编译到联合验证的本地目录，然后用开发入口打开。再次打开时，点击通知区域的图标，或右键选择「打开元提示词管理」。在通知区域菜单中选择「退出」会退出后台。

```powershell
go -C src build -o bin/joint/CodexPromptEnhancer.exe .
.\src\bin\joint\CodexPromptEnhancer.exe --open-manager
```

用 `--hidden-manager` 启动后台而不打开管理窗口。WebView2 默认将数据保存在 EXE 同目录的 `webview2/`。可用 `--webview-data-dir <隔离目录>` 为另一次运行指定独立的 WebView2 数据目录。

用下面的命令从隐藏的真实 WebView2 检查示例绑定、错误重试、关闭取消和连续重开。测试使用内存示例和独立的 WebView2 数据。

```powershell
.\src\bin\joint\CodexPromptEnhancer.exe --verify-manager --webview-data-dir .\src\bin\joint\verification-profile
```

人工检查绑定错误提示时，使用 `--open-manager --manager-status-error-once`。中文使用本机 Noto Sans SC，缺失时回退到 Microsoft YaHei。英文和数字使用内嵌的 Inter，其许可见 [Inter OFL](frontend/public/inter-OFL.txt)。

正式开发入口从 EXE 同级读取 `config.json`。测试选库、重启和保存时，先把 EXE 复制到独立用例目录，再用该目录里的样本库和 WebView2 数据。

后台测试可以启动同一个真实界面，观察隔离 WebView2 上的状态。

```powershell
.\CodexPromptEnhancer.exe --hidden-manager --webview-debug-port 5310 --webview-data-dir .\test-profile
```

`--webview-debug-port` 只在显式指定 `--hidden-manager` 和独立 WebView2 数据目录时生效，监听本机回环地址。

只更新绑定时，从仓库根执行以下命令。生成器读取与 Go 模块相同版本的 Wails CLI，通过 `bindings` 构建标签在前端产物尚未生成时分析 Go 源码。生成目录由 CLI 重建，合并后按最终 Go 契约重生并跟随来源提交。

```powershell
pwsh -File .\src\build\generate-bindings.ps1
```

## 依赖与入口

- Wails Go、CLI 和 `@wailsio/runtime` 固定为 3.1.0。绑定来源是 [Go 服务接口](internal/manager/service.go)、[数据模型](internal/manager/contract.go)和 [Wails 注册入口](main.go)。绑定从 `frontend/bindings/` 导入。已核对 [Wails 绑定命令](https://wails.io/guides/cli/)、[Go 服务绑定文档](https://wails.io/features/bindings/methods/)及安装的 v3.1.0 源码。
- Vue 3.5.48、Vite 8.4.5、`@vitejs/plugin-vue` 6.1.2、TypeScript 6.0.3、`vue-tsc` 3.4.4。管理页使用 Vue 单文件组件和 Composition API，入口为 `frontend/src/main.ts`。参考 [Vue TypeScript 指南](https://vuejs.org/guide/typescript/overview.html)和 [Vite 构建文档](https://vite.dev/config/build-options.html)。
- `@milkdown/crepe`、`@milkdown/vue` 和 `@milkdown/kit` 共同锁定为 7.26.1。编辑器按 Milkdown 的 Vue 集成初始化编辑器，用实际编辑测试判断 Markdown 保真度。参考 [Milkdown Vue 集成](https://milkdown.dev/docs/recipes/vue)和 [Crepe 指南](https://milkdown.dev/docs/guide/using-crepe)。
- npm 依赖清单将 `micromark-extension-math` 的 KaTeX 限定为 Crepe 已使用的 0.19.1。该解析依赖仍声明旧版范围。锁定后的依赖已验证能渲染行内和独立公式。上游更新到修复版本后可移除该限定。[KaTeX 安全公告](https://github.com/advisories/GHSA-238p-pmpm-9mq7)
- `frontend/injection/index.ts` 是 Codex 输入框增强脚本入口。它与管理页共用构建工具，独立编译为 `frontend/injection/dist/codex.js`，供 Go 嵌入。

## 共用绑定约定

### 库、目录和当前提示词

- `LibraryStatus()` 在首次选库前返回成功且 `value: null`。配置文件存在但无法读取时返回错误。对已配置的库，`LibraryState.root` 是用于显示的规范化绝对路径，`libraryId` 是本次在进程中启用这座库的标识。切换成功才签发新标识，包含切走再切回同一路径。重启重新签发，标识只在进程内传递。
- 库内路径保留文件名、扩展名和磁盘大小写，用 `/` 分隔。根目录用空串，其余项使用相对于库根的非空路径。Go 按 Windows 文件系统规则核对当前库、目录边界、同名项和受保护项，并拒绝向库外写入。调用方需要比较相对路径时，优先沿用当前扫描返回的规范值。改变现有项目的调用使用 `EntryRef {libraryId, path}`，切库后的旧请求返回 `stale_library`。
- `LibraryState.active` 的 `none` 表示无当前文件，`ready` 表示可读取，`missing` 保留配置中的原相对路径并引导重选。通过 `SetActivePrompt` 和 `ReadActivePrompt` 设置并读取当前文件。每次读取当前文件都检查实际磁盘，删除失效返回 `not_found`，由 UI 提示重选。持久化只保存 `libraryRoot` 和 `activePrompt`。
- `ScanLibrary(libraryId)` 返回同一库状态、目录和文件节点的平面列表，目录路径的父段表示层级。扫描结果中的展示名隐藏文件的 `.md` 后缀，实际路径保留后缀。空列表返回 `[]`，Wails 的生成类型也允许 `null`，界面可用 `?? []` 读取。导航、搜索词、选中项和滚动位置由当前管理窗口保存。

### 选择、写入与错误

- `ChooseLibrary({libraryId, mode})` 是原生目录选择与提交库配置的入口。首次选库用 `initialize`，传空标识。已有库可选 `new` 或 `migrate`。取消返回 `{cancelled: true, state: null}`。成功返回 `{cancelled: false, state}`。选择目录期间如果起始库已切换，拒绝继续提交并返回 `stale_library`。
- `ReadPrompt` 返回 `{file, markdown, version}`。前端在 `SavePrompt` 中带上打开或上次成功保存时的 `expectedVersion`。Go 提交前复核实际磁盘，外部改写或移除使原版本失效时返回 `revision_conflict`，前端保留草稿。替换成功后返回新的已保存版本。新建走 `CreatePrompt`，参数为目录、文件名和初始 Markdown，同名返回 `already_exists`。
- `CreateDirectory` 返回新目录引用。`MoveEntry` 收原引用和库内目标完整相对路径，返回目标引用。`RecycleEntry` 返回已移入回收站的原引用。Go 复核当前库和保护范围，并串行提交应用自身的写入以及配置更新。遇到文件已改名或移动而配置保存失败时，先尝试恢复旧路径。恢复也失败时，返回说明磁盘实际状态的错误并重扫。迁移完成复制和核对后才提交新根，失败继续使用原库。
- `Result<T>` 含 `value` 和 `error`。业务失败时返回 `{value: null, error: {code, message}}`，客户端按稳定的 `code` 分支并展示可理解的 `message`。业务成功时 `error` 为 `null`。绑定调用被拒绝、通信故障等进入 Promise 的错误分支。正常取消目录选择走上述成功结果。

### 刷新、导航和离开检查

- `manager:refresh` 是 Go 向管理窗口发出的失效通知，载荷为 `{libraryId, reason}`。窗口打开或重新获焦时通知前端，变更提交成功后发出 `mutation`，切库提交后发出 `library_change` 并带新标识。未配置库时标识为空。前端从 `frontend/bindings/events` 引用 `ManagerRefresh`，窗口销毁时注销监听。
- 前端重新读取状态及列表，先比对库标识，再应用异步结果。同一库有多次刷新时只接受最新批次。切库时立即废弃旧库的刷新，外部内容变化不得覆盖编辑草稿。刷新时尽量保持有效目录、搜索词和滚动位置。
- [离开检查类型](frontend/src/manager/leave.ts)由编辑器实现。管理窗口在原生关窗时先阻止关闭，等待 `checkCanLeave("close-window")`。获得 `true` 才销毁。导航、定位、会改变编辑文件的操作和切库也在执行动作前等待同一检查，面向同一次离开只询问一次。没有待保存编辑、用户明确放弃或成功保存返回 `true`。取消、保存失败或检查异常保留窗口、原位置和草稿。文件树只在编辑器成功切换后更新高亮。
