# MC GUI

[![Windows CI](https://github.com/zhanggc2019/mc-gui/actions/workflows/windows.yml/badge.svg?branch=main)](https://github.com/zhanggc2019/mc-gui/actions/workflows/windows.yml)

MC GUI 是一个用 Go 和 [MyGo](https://mygo.run/) 构建的 Windows x64 原生 MinIO 客户端，可以管理 Bucket、浏览对象、统计用量和监控服务端。客户端无需 WebView2。

## 快速开始

1. 从 [GitHub Releases](https://github.com/zhanggc2019/mc-gui/releases) 下载 `mc-gui-vX.Y.Z-windows-amd64.zip`。开发构建可从对应 [Actions 运行](https://github.com/zhanggc2019/mc-gui/actions/workflows/windows.yml) 的 Artifacts 下载。
2. 解压 ZIP 后运行 `MC-GUI.exe`。需要逐桶扫描用量时，将 `mc.exe` 放到同一目录。
3. 输入 MinIO 的 S3 API 地址、Access Key 和 Secret Key，例如使用 `https://minio.example.com:9000` 作为连接地址。凭据仅能访问单个桶时，填写「指定 Bucket」。

可保存多个命名连接。启用「记住登录并自动连接」后，连接信息通过 Windows DPAPI 加密保存在 `%LOCALAPPDATA%\MC GUI\connection.dat`，下次启动时恢复上次使用的已保存连接。关闭窗口时可以选择最小化到系统托盘或完全退出。

## 功能

| 功能 | 使用方法 |
| --- | --- |
| 存储总览 | 自动读取可见 Bucket 的大小和对象数。点击名称、大小、对象数或创建时间的列标题排序。双击一行进入对象浏览。 |
| 对象浏览 | 顶部 Bucket 选择框支持按名称片段搜索。目录行显示包含子目录的大小和对象数。文件行显示类型图标、大小和修改时间。 |
| 文件操作 | 上传、下载、删除、原生图片和文本预览、复制完整对象 URL，以及创建有时限的下载链接。上传遇到同名对象时会停止。 |
| Bucket 管理 | 新建 Bucket 时可选私有、匿名只读、匿名只写、公开读写或自定义 Policy JSON。通过 Bucket 行的「管理」可查看并复制服务器上的策略。 |
| 复制或移动 Bucket 内容 | 同一连接内保留对象键和目录结构。跳过目标中同名的对象。移动需要再次确认，校验目标副本后才删除源对象。移动期间请暂停向两个桶写入。 |
| 自动清理 | 在「生命周期规则」中套用临时文件 30 天或日志 90 天，也可以自定义前缀和保留天数。选择「整个 Bucket」可匹配所有路径。MinIO 在服务端执行规则，版本控制 Bucket 的历史版本保留。 |
| 服务端监控 | 查看用量、节点、磁盘、版本和 S3 流量。监控页默认每 12 秒采样一次，显示累计流量及采样间隔内的平均速率。 |

原生预览会限制读取体积。长文本显示前 32 KiB，超过 12 MiB 的图片可通过下载查看。复制的对象 URL 使用当前连接的 S3 API 地址，私有对象可以用有时限的下载链接分享。

服务器上已有的用量会优先展示，数据可能有延迟。服务端缺少用量记录时，可以用 `mc.exe` 扫描当前对象版本，最多同时扫描 3 个 Bucket。服务端节点信息需要 `admin:ServerInfo`。S3 流量需要 `admin:Prometheus`，或者由服务器开放指标端点。

## 可选组件 `mc.exe`

如果已有可信来源的 Windows x64 `mc.exe`，直接将其放到 `MC-GUI.exe` 同目录。也可以在已安装 Go 的机器上构建 [MinIO Client 源码的固定版本](https://github.com/minio/mc/tree/ee72571936f15b0e65dc8b4a231a4dd445e5ccb6)。从解压后的客户端目录运行以下命令。

```powershell
$previousGobin = $env:GOBIN
try {
    $env:GOBIN = (Get-Location).Path
    go install github.com/minio/mc@ee72571936f15b0e65dc8b4a231a4dd445e5ccb6
    if ($LASTEXITCODE -ne 0) { throw 'MinIO Client build failed.' }
    .\mc.exe --version
} finally {
    $env:GOBIN = $previousGobin
}
```

`mc.exe` 作为独立子进程运行，可作为单独文件随 ZIP 分发。其许可证为 AGPLv3。分发前应核实二进制来源、保留版权和许可证，并按许可证提供该二进制对应的源码及构建资料。默认发布包由桌面端、README 和运行时依赖许可文件组成。 [MinIO Client 许可证](https://github.com/minio/mc/blob/ee72571936f15b0e65dc8b4a231a4dd445e5ccb6/LICENSE) · [AGPLv3 第 6 节](https://www.gnu.org/licenses/agpl-3.0.html#section6)

## 本地构建与测试

在 Windows x64 上安装 [`go.mod`](go.mod) 指定的 Go 工具链，并使用 PowerShell 7 从仓库根目录运行。

```powershell
go test -tags mygo_nowebview ./...
go vet -tags mygo_nowebview ./...
./scripts/package-windows.ps1
```

便携 ZIP 和 SHA-256 校验文件位于 `dist/packages/`。打包脚本使用 `go.mod` 中的 MyGo 版本，保留原生构建标签，并将 `resources/icon.png` 嵌入 Windows EXE。默认版本取自 `mygo.json`，也可以传入 `-Version vX.Y.Z`。

集成测试使用隔离的 MinIO 实例。在 Windows 环境设置 `MC_GUI_TEST_ENDPOINT`、`MC_GUI_TEST_ACCESS` 和 `MC_GUI_TEST_SECRET`，并在仓库根目录放置 `mc.exe` 后运行 `go test -tags mygo_nowebview -count=1 -v ./...`。测试会创建临时 Bucket、读写对象和修改测试策略。测试配置应使用专用实例。

## GitHub CI 与发布

- 推送到 `main`、提交到 `main` 的 PR 或手动运行工作流时，Windows runner 会执行测试、`go vet` 和便携打包，并上传 ZIP 及校验文件为 Actions artifacts。
- 推送 `vX.Y.Z` 或 `vX.Y.Z-rc.1` 标签时，工作流将标签写入构建版本。检查通过后发布 ZIP 和 SHA-256 到对应的 GitHub Release。带预发布后缀的标签会标记为预发布。

例如，从已验证的提交发布 `v1.0.0`。

```powershell
git tag -a v1.0.0 -m "MC GUI v1.0.0"
git push origin v1.0.0
```
