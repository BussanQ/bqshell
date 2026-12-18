# 定向验证记录

2026-12-18 的双 SSH 内存对照、分阶段测量和回归结果见[内存优化实测](memory.md)。

验证日期为 2026-12-17，开发机为 macOS 26.5.2 arm64，Go 1.26.1，Node.js 24.14.0。仅针对本项目改动涉及的模块和主流程检查。验证使用独立工作区，没有使用业务服务器或用户已有的 SSH 凭据。

## 桌面应用实测

测试在临时 HOME 和独立工作区中完成。开发版临时链接的测试驱动向当前窗口发送输入，截图来自实际 AppKit 窗口。文件选择器的部分流程在独立测试构建中提供临时测试路径，生产包使用原生 NSOpenPanel 和 NSSavePanel。测试驱动、合成工作区及测试密钥不进入应用或源码包。

| 流程 | 结果 |
| --- | --- |
| 本地终端 | 打开本地 PTY，可输入、回显和读取文件。2,000 个文件的目录滚动到末尾后仍可定位最后一项。 |
| SSH 和 SFTP | 先在回环 SSH 与内存 SFTP 上核对认证、文件操作和连接关闭。再对隔离 Debian 12 OpenSSH 核对 Ed25519 主机指纹、私钥登录、终端窗口调整、SFTP 文件列表和编辑。纯 SFTP 标签断开后重连仍保持文件模式。 |
| 中文与键位 | 远端允许 `LC_CTYPE=C.UTF-8` 时中文输入和输出正常。Backspace 选择 ASCII BS 时，远端 `stty` 显示 `erase = ^H`。路径补全保留光标后文本，`cat dep/config` 得到 `cat deploy-demo/config`。文件菜单能把带引号的完整路径插入命令栏。 |
| 分屏与群发 | 854×592 内容区中两个会话各宽 309 像素。两边均能看到命令栏、底栏、目录和终端回显。同名会话显示标签编号、用户和地址。两次正常分发的两边分别返回 42 与 77。确认过程中断开一个会话时，取消整次发送并保留原文。超过 3,200 个字符的确认文本可滚动到末尾，取消未发送。 |
| 端口映射 | 从设置页创建分配临时端口的 TCP 映射，经该端口登录测试 OpenSSH，核对指纹、SFTP 和监控。停止后连接断开，原端口可立即重新绑定。“仅连接”改端口后断开再回车重连，提示的目标仍为临时端口。 |
| 文件与备份 | 编辑远程 YAML，回读修改。验证本地加密备份和通过 SSH/SFTP 创建、比较、读取与合并加密快照。重复导入保留现存数据。外部编辑工作副本在临时文件上验证了创建、读取和清理。 |
| 监控与工具 | 观察 Linux 采样、CPU 分核、网卡及会话延迟。通过 SSH 传输双向各 4 MiB 进行测速，确认终止专门创建的 `sleep` 进程，核对回环路由第一跳。 |
| 资源 | 从本机资源包读取 124 套配色、22 款字体和 5 张背景，桌面端可切换字体、加载背景、解除关联和切换界面主题。发布包未包含这些外部资源。 |
| 配置互通 | 使用两组虚构连接，含分组、代理、三类隧道，以及 2 个快捷命令分类和 1 个参数模板。验证了单文件导入，对导出后回读的 SSH 样本比较了 10 个字段。 |

### 打包传输往返

使用本机回环转接到一次性容器中的 `sshd -i`。测试期间容器已断开外网，没有挂载真实工作目录。通过桌面应用把 `deploy-demo` 目录打包上传至 `/home/lab`，然后打包下载到独立的 Downloads 目录。三份数据的文件清单及内容一致，`diff -rq` 无差异。本机使用 `shasum -a 256`，容器内使用 `sha256sum`。

| 相对路径 | 本机源文件、OpenSSH 目标和下载副本共同的 SHA-256 |
| --- | --- |
| `config.yaml` | `94dae5f8e1395321bf33a99a27d05c758174ff23858b01fe6d3686eccee59020` |
| `notes.md` | `baf5ac0cd09751153f82238cb21d6cc087239db3429022d3b783677e0de2fb10` |
| `checks/数据记录.txt` | `1a9ffb429dfe7c5601f70cfc7b4f6c0e45f93f74593a1d7fdf41d090568de94c` |

![实际连接和文件面板](terminal.png)

## 按模块复现

每个命令针对一个功能面，可按改动选择。下列通用用例使用本机回环、临时文件或伪终端。额外的导入导出验证依赖独立合成样本，不要把环境变量指向实际用户工作区。

```sh
make check-ui
go test -mod=readonly -race -run '^Test(SSHShell|SSHAuthAndFileOnly|SSHForwarding|LocalMapping|ConnectProxy|ConnectCancellation)$' ./internal/transport
go test -mod=readonly -race -run '^Test(SecretBindingAndTrust|ImportFolders|ExportSSHSelection|ResourceLibrary|ImportExecDefault|ImportCommandGroups|ProtectedBackup)$' ./internal/workspace
go test -mod=readonly -race -run '^Test(WindowSSHFilesAndMonitor|ClosePendingPrompt|EncryptedSessionSync|EditorWorkingCopy)$' ./internal/app
go test -mod=readonly -race -run '^Test(PackedDirectory|PackedUntrustedInput|SFTPTransferAndEditing|CancelAndResume)$' ./internal/files
go test -mod=readonly -race -run '^Test(SSHFlow|SSHSpeed|SSHCancelKeepsClient|LinuxSamplingRates)$' ./internal/monitor
```

`TestResourceLibrary` 使用临时生成的配色 JSON、JAR 和应用包。`TestImportSample` 在指定 `BQ_TEST_SAMPLE` 后读取合成的连接目录。`TestImportCommandGroups` 可通过 `BQ_COMMAND_SAMPLE` 指定第二组样本。`TestExportSSHSelection` 默认只使用临时目录，指定 `BQ_TEST_EXPORT` 后可额外向独立实验目录写入回读用样本，并检查其中的 `key-layout_connect_config.json`。

复核 macOS 安装包可使用以下命令。

```sh
cd dist
shasum -a 256 -c BQShell-macOS-arm64.zip.sha256
shasum -a 256 -c BQShell-source.zip.sha256
codesign --verify --deep --strict --verbose=2 BQShell.app
plutil -lint BQShell.app/Contents/Info.plist
```

安装包在独立目录解压，经 `codesign --verify --deep --strict` 校验后使用空工作区启动。另将源码包解压到新目录，使用锁定的依赖运行 `make app`，在同一台 Mac 上用 `cmp` 核对重建的 Go 可执行文件与发布版逐字节相同。首次获取依赖需要访问 npm 与 Go 模块源，已填充的缓存可用于本机离线重建。

### 自签名构建的钥匙串访问

使用同一张本地自签名证书和同一套工具链构建两次，期间修改主程序或前端。每次构建后分别运行以下命令，确认主程序的 CDHash 变化、服务的 CDHash 保持一致。

```sh
app=dist/BQShell.app
codesign -dvvv "$app" 2>&1 | grep '^CDHash='
codesign -dvvv "$app/Contents/XPCServices/BQShellVault.xpc" 2>&1 | grep '^CDHash='
```

集成复测使用 `~/Library/Keychains` 下独立创建的临时钥匙串，确认测试项有 `partition_id` 且绑定服务的 CDHash。禁止交互后，第一版写入的测试口令由第二版读回并删除。使用不同应用标识或改用 ad hoc 签名的客户端均无法读取。放在普通临时目录中的钥匙串可能缺少分区校验，不能覆盖此问题。

## 验证边界

- 伪终端和回环测试覆盖串口读写及 Telnet 协商，未接物理串口或业务网络设备。FTP 和两类 FTPS 使用受控的协议测试服务端。远程监控面向 Linux。
- 凭据绑定及更新用内存凭据库检查。未向登录钥匙串写入测试口令，也未人工核实旧凭据首次切换到服务时的授权弹窗。没有控制用户日常使用的外部编辑器。访达拖放、原生选择面板和所有辅助功能组合没有逐一人工复测。
- 分发构建采用本机 ad hoc 签名。签名完整性检查不能替代 Apple 公证，也不代表所有较早的 macOS 版本均已实机验证。
