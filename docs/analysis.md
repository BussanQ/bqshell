# FinalShell 4.6.5 解析与实现对照

分析日期为 2026-12-17。目标是本机 `/Applications/FinalShell.app`。BQShell 根据可观察行为和本地数据格式重新实现。原版程序、字体、图片、商标图标和用户工作区均不随包分发。

## 目标、证据和可信范围

原生入口是 arm64 Mach-O 启动器，包内同时包含 Java 运行时和经混淆的 Java 应用。`Contents/app/FinalShell.cfg` 指向 `st`，类路径包括 `finalshell.jar` 和 `lib-run/bcprov.jar`。`javap -c -p st` 可见 `main` 通过 `com/b.d` 获得反射方法再调用。仅分析 Mach-O 的入口无法覆盖 SSH、文件、监控等 Java 逻辑。以下证据分别标记了发行物、运行时和独立实现。

| 静态证据 | 标识和用途 |
| --- | --- |
| [A1 · 应用包检测](evidence/inspect-artifact.json) | REA 6.4.0 `inspect_artifact`，`ev_b6cd4d6ad8e942ef50fcec766598ac86e1c00a00ecc1a5302b1d6b6478ec8471`。嵌套清单 `ev_4858d7673a7af49acb966069d819aec5da610f50ac246a943ce5212f9d3d2501`，`agm_b17b03fe8dbe8d9b8b1f33cf63be292e448d95c4b5f81f01ecfe210ac3c51f2b`。129 个节点、194 个路径出现项、149 条边。 |
| [A2 · 版本与可执行文件](evidence/inspect-plist.json) | `inspect_plist`，`ev_be47e383f16bdba9bd2b47a195fcbc77fff86522c3572323e123cf9d89252fa9`。`CFBundleIdentifier=st`，`CFBundleExecutable=FinalShell`，版本 4.6.5。 |
| [A3 · Apple 应用结构](evidence/apple.json) | `project_apple_application_graph`，`ev_acf839e06a09a92fc787b78d81f34e5a63a498edb399a8827aff85e65e13505e`，投影 `aap_4de0ca57ce1e40081aed8de80a0b656ff28da6be768bb0c7e08c9d09db434611`。角色由目录约定推断，符号链接记录路径，不能据此断言运行中加载了哪些组件。 |
| J1 · 配置和字节码 | 以普通命令行工具补充核对类路径、反射入口、资源和调用位置。JAR 中有 20,338 个条目。键位和传输策略还需运行时核对。 |

| 文件或范围 | SHA-256 |
| --- | --- |
| REA 目录根摘要 | `d8f6403c58d3fad54b428a7d7b5457119bb7ccdb3beda4c47797bc838b48b698` |
| `Contents/MacOS/FinalShell` | `c8894786ca19f26d383628974d26b67abb10d0a3e6e261eb1e5ac59c417ecf4c` |
| `Contents/app/finalshell.jar` | `0454247139b3355d603b5039f19aca5b2300aa8841108e1e2696272d04cbe3b1` |

可在原机只读复查目标身份。若版本或哈希不同，需要重新核对字段和交互。

```sh
cd /Applications/FinalShell.app/Contents
plutil -p Info.plist
cat app/FinalShell.cfg
file MacOS/FinalShell
shasum -a 256 MacOS/FinalShell app/finalshell.jar
unzip -Z1 app/finalshell.jar | wc -l
javap -classpath app/finalshell.jar -p -c st
```

## 动态观察

REA 的 `observe-native-ui` 未能建立该次采样的进程身份。此处的界面行为来自另行进行的单窗截图、Swing 控件读取与临时配置对照，未将其标为 REA 成功观测。

以独立 HOME、Java 用户目录和临时目录启动原版入口，使用系统沙箱阻止读取真实用户目录，并把写入限定到临时环境。离线运行时禁止对外联网。第二组只开放测试所需的本机回环 SSH 服务，使用虚构账户和内存 SFTP 文件。第三组使用隔离的导入导出目录。针对原版的控件驱动、临时密钥和实验环境均不进入成品。

以下是临时观察记录。哈希使用当次文件 SHA-256 的前 12 位，便于区别观察批次。发行物静态证据可直接在本目录查看。原版运行时窗口图像与临时工作区不随项目分发。

| 编号 | 来源 | 已观察事实 |
| --- | --- | --- |
| R1 | `window.png` `620242d924a6`，`help.png` `776e17c2a1b3` | 侧栏含系统、进程、网络、延迟及磁盘。快速连接、标签、终端帮助可见。帮助标注 Ctrl 切换命令框，Alt 查看历史，Tab 补全。 |
| R2 | `swing-manager.png` `692bc81c14c1`，`swing-ssh2.png` `d72b42b8502a`，`swing-terminal.png` `98d9c4420e24` | 管理器可按字段搜索，可显示已删除连接、切换连接后关闭窗口。当前 macOS 版的新建菜单实测有 SSH 连接。编辑页分连接、终端、代理和隧道。 |
| R3 | `swing-proxy.png` `a8c88490cb16`，`swing-httpproxy.png` `8100b4947290`，`swing-tunnel.png` `ea64238dd7d4` | SOCKS5 和 HTTP 可选。新增规则含名称、类型、监听地址与端口、目标地址与端口。样本 1 配置摘要 `561da6c107a6`，样本 3 配置摘要 `295e5c77e283`。 |
| R4 | `swing-active.png` `99501b34a96d`，`swing-filetab.png` `2bd924ae9305` | 原版成功连接回环 SSH，显示欢迎语和测试提示符。文件页成功列出内存 SFTP 的 `示例.yaml`。菜单有编辑方式、路径、打包传输、属性、重命名和删除。 |
| R5 | `swing-template.png` `f20e66f80b78`，`swing-command.png` `42c4b9581ac7`，第二组配置摘要 `1bfcaa811862` | 命令分类、追加回车、插入参数 1–5 和参数提示窗口。示例 `echo [p#1 主机名] [p#2 备注]`。确认 `Xr` 对应快捷命令编辑器。 |
| R6 | `swing-options.png` `4ea03f99720c`，`swing-o2.png` `c0bf6491c2ae`，`swing-o4.png` `ffb95b83bf75`，`swing-o5.png` `5a5469d72777` | 自动选择标签、托盘、关闭确认、按键组合、鼠标动作、配色、背景和中英文字体。JAR 中可读取 124 份配色、22 个字体、5 个背景。 |
| R7 | `swing-tools.png` `f4ab2e05fdc0`，`swing-custom.png` `7eea63d944d2`，`swing-menu2.png` `1871a234a4c6` | 路由、进程、网络、速度测试和自定义加速。新增映射包含名称、本地端口、目标地址和端口。主菜单提供密钥、云同步、激活/升级、软件更新。仅确认界面和字段。 |
| R8 | 原版导出 `96b93fefc44b`，Go 导出 `dfec3bda40d4`，回读窗口 `bff79c7ab94a` | 原版导出为独立配置文件。BQShell 读取该文件。反向导入后原版显示“测试主机”、`sample.test`、端口 2201 和用户 `demo`。比对保存后的 10 个字段全部一致。 |

## 连接与命令格式

- `~/Library/FinalShell/conn` 下的子目录含 `folder.json`，连接文件以 `_connect_config.json` 结尾。导出目录也能出现以连接名称开头的同类文件。`conection_type` 沿用原版少写一个 n 的拼法，测试中的 SSH 值为 100。
- `authentication_type` 的密码、公钥、Keyboard Interactive 分别为 1、2、3。`exec_channel_enable` 控制 Exec 功能。原版样本退格 ASCII Backspace 为 2，Delete 的 VT220 选项为 0。中间值 1 按下拉列表顺序对应 ASCII Delete，尚未单独回写确认。
- `config.json` 的 `proxy_list` 存放代理元数据，`proxy_id` 关联配置。SOCKS5 和 HTTP 观测值分别为 100、200。`port_forwarding_list` 的本地、远程、动态转发分别为 100、200、300。迁移时为对象生成新 ID，缺失关联代理时跳过相关连接，避免静默改成直连。
- `quick_commands[].commands[]` 含 `command`、`name`、`append_cr` 等。`delete_time` 非零的项目跳过。命令文本仅在用户选择后导入。不会读取参数历史供自动填写，不解密原版账号、密码或私钥。
- R8 的对比字段为 `name`、`host`、`user_name`、`description`、`port`、`authentication_type`、`exec_channel_enable`、`terminal_encoding`、`backspace_key_sequence` 和 `delete_key_sequence`。此结果只覆盖直连 SSH 样本。

## 结论与未决问题

| 问题 | 结论 | 实现和证据范围 |
| --- | --- | --- |
| 如何启动与组织功能 | 已确认 | A1–A3、J1。Go 入口在 `main.go`。AppKit 通过进程内消息调用 Go，WebKit 使用内嵌资源，不监听本地 HTTP 控制端口。 |
| 连接和配置能否双向迁移 | 部分确认 | R2、R3、R5、R8。`internal/workspace` 支持上述导入和直连 SSH 基础字段回写。私钥需重新选择，凭据需重新输入。 |
| 终端与文件能否同时工作 | 已确认主要流程 | R4、R5 与 [定向验证](verification.md)。同一 SSH 客户端供 PTY、SFTP、监控和转发复用。未证明原版内部复用策略。 |
| 原版所有协议、键位和异常能否精确等价 | 尚未确认 | [终端与连接](transport.md)、[文件管理](files.md)、[系统监控](monitor.md) 记录已核对的路径。Telnet、FTP(S)、串口和本机 PTY 是独立实现。原版部分菜单受系统、连接状态或版本影响。 |
| 能否使用原厂云端与加速网络 | 未实现 | R7 只证明菜单存在。没有依赖厂商后端、授权或更新签名的实现。BQShell 使用用户自管 SFTP 备份及直连或代理映射。 |
| 界面和快捷键是否逐项一致 | 存在差异 | 使用独立界面、图标和内置配色。原版帮助与命令条分别有 Ctrl 和双击 Ctrl 提示，这里采用单按。⌘W 关闭标签，⌘Q 保留 macOS 退出应用行为。原版“快速删除 rm”归入有确认的文件系统删除。 |

后续若要核对其余差异，可使用授权的服务测试账号、厂商公开接口、不同来源的脱敏配置与物理串口设备分别验证。当前证据不足以声称与原版逐项等价。
