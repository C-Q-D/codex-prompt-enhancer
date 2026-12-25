# 专项回归测试

在 Windows 项目根目录使用 PowerShell 7.4+。以下命令互相独立。运行前端测试需要 Node 24 和已安装的 src/frontend 依赖。

## 回收确认与跨进程迁移

```powershell
node --test tests/M06/recycle-state.test.mjs
go -C src test -count=1 -run '^TestMigrationPreservesObservedActiveLoss$' ./internal/manager/library
```

前者调用实际 Vue 状态逻辑，模拟回收接口，不操作系统回收站。后者在隔离目录启动多个测试进程，验证同路径替代文件保持失效，手动重新启用后再迁移、重启能读到替代正文。

## 本机 App Server

```powershell
$cli = Join-Path (Get-AppxPackage OpenAI.Codex).InstallLocation 'app/resources/codex.exe'
./tests/integration/appserver/verify.ps1 -CodexExe $cli
```

脚本通过 Go overlay 在本次测试中把 offline_test.go 加入 sample 包，普通 Go 回归无需安装 Codex。使用独立临时主目录和本机模拟 Responses 服务，检查草稿传递、工具列表、样本文件内容隔离、取消、轮次 ID 丢失及临时会话释放。此测试不验证云端模型行为。映射文件留在 test-results/appserver/。

## Windows 资源采样

```powershell
Get-Process CodexPromptEnhancer | Select-Object Id, Path
# 将 12345 替换为目标增强程序的进程 ID
./tests/performance/measure-resources.ps1 -ProcessId 12345 -Samples 10 -IntervalMs 1000
```

每次输出主进程和沿 WebView2 父子关系找到的进程，每个进程一行。控制台显示合计私有内存。CSV 默认写入 test-results/resource/，也可用 -OutputPath 指定新文件。按 Id 和 StartUtc 区分进程，按 TimeUtc 分组。PrivateBytes 和 WorkingSetBytes 单位为字节，Handles 为句柄数，CpuSeconds 为进程累计 CPU 秒数。比较相邻样本时使用实际时间差。主进程退出后停止采样，不统计已脱离进程树的进程。
