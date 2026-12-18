# 配置与配色格式

## 导入连接

“导入连接”支持单个 `*_connect_config.json` 文件、包含这类文件的目录或带有 `conn` 子目录的配置目录。选择 `conn` 或它的父目录时，BQShell 还会读取与 `conn` 同级的 `config.json`，查找代理和快捷命令。分组子目录需要包含 `folder.json`。

导入时会分配新 ID，跳过已删除的记录、符号链接和无法识别的连接。下表列出兼容格式的主要字段。

| 字段 | 读取规则 |
| --- | --- |
| `conection_type` | 文件格式使用这个拼写，100 表示 SSH。 |
| `authentication_type` | 1 为密码，2 为公钥，3 为键盘交互。导入后需要重新输入密码或选择私钥。 |
| `exec_channel_enable` | 仅在值为 `true` 时启用 Exec 通道。 |
| `backspace_key_sequence`、`delete_key_sequence` | 0 为 VT，1 为 ASCII Delete，2 为 ASCII Backspace。 |
| `proxy_list`、`proxy_id` | SOCKS5 和 HTTP 的类型分别为 100、200。找不到所需代理时跳过该连接。 |
| `port_forwarding_list` | 本地、远程和动态转发分别为 100、200、300。导入后默认停用。 |
| `quick_commands` | 可选择导入命令分组、名称、命令文本和回车选项。参数历史不参与导入。 |

## 导出 SSH 配置

“连接管理器 → 导出”会创建独立的 `BQShell-SSH-*` 子目录，每条直连 SSH 配置写入一个明文 JSON 文件。文件保留主机、端口、用户名、备注、认证类型和基础终端设置。请在分享前检查备注。

分组、密钥路径、凭据、启动命令和隧道不随单条连接导出。需要保存分组、代理和快捷命令时，请使用 BQShell 备份。备份内容和限制见[数据与边界](../README.md#数据与边界)。

## 读取配色与资源

可选择独立的配色 JSON 或资源 JAR。选择 macOS 应用包时，BQShell 按文件名顺序检查 `Contents/app` 目录内的 JAR，使用首个包含配色 JSON 条目的资源包。需要指定资源包时可直接选择对应的 JAR。

- 配色文件位于 `resources/theme/`，每个文件最多 64 KiB。文件名用作配色名。`ansi_color` 应包含 16 个颜色值，还需提供 `background_color`、`foreground_color`、`cursor_color` 和 `selected_color`。颜色格式为 `#RRGGBB` 或 `#RRGGBBAA`。
- 字体位于 `resources/font/`，扩展名为 `.ttf`。背景图片为 `resources/images/bg1.jpg` 至 `bg5.jpg`。单个字体或背景不得超过 8 MiB。
- 配色保存在工作区。字体和背景按需读取，移动资源库后需重新关联。读取时不会执行 JAR 中的代码。
