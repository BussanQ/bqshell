# 终端与连接

## 原程序证据

分析对象是 `/Applications/FinalShell.app`。基础身份来自 REA 6.4.0 的两份静态证据。

| 证据 | 已观察内容 |
| --- | --- |
| `ev_be47e383f16bdba9bd2b47a195fcbc77fff86522c3572323e123cf9d89252fa9` | `Info.plist` 中的程序和版本为 FinalShell 4.6.5 |
| `ev_b6cd4d6ad8e942ef50fcec766598ac86e1c00a00ecc1a5302b1d6b6478ec8471` | 包清单 `agm_b17b03fe8dbe8d9b8b1f33cf63be292e448d95c4b5f81f01ecfe210ac3c51f2b`，覆盖包内文件身份 |

以下为普通命令行工具对该包 Java 字节码的补充观察。`Contents/app/FinalShell.cfg` 与 JAR 清单均指向入口 `st`。`finalshell.jar` 的 SHA-256 为 `0454247139b3355d603b5039f19aca5b2300aa8841108e1e2696272d04cbe3b1`。可在应用的 `Contents/app` 目录复核。

```sh
javap -classpath finalshell.jar -c -p st mO dX GU Lg xC Y8 QW ZJ lD
```

| 路径 | 观察和推断 |
| --- | --- |
| `st.main` | 字节码偏移 7 和 13 分别获取反射方法并调用。许多名字和常量经过混淆，无法据此恢复所有功能分支。 |
| `mO`、`dX` | `mO` 构造器 119–124 创建 ServerSocket。`F(Socket)` 在 79 构造 `dX`。`dX.P(Socket)` 的 603 与 675 两条分支分别构造带凭据和无凭据的 SOCKS5 客户端，718 创建 SocksSocket，907 与 931 取得输入和输出流。1164 与 1204 构造 `GU` 和 `Lg`，两者的 `run` 都在 43 读取和 119 写入。这些操作支持“按代理配置中继字节流”的判断。 |
| `dX.P` 与 `xC.s` | 另一分支在 895 调用 `xC.s`，其中 6 建立 Socket，337 写入拼接的字节串，随后从响应中查找字符串。仅凭这些操作无法确定所有请求头和认证细节。 |
| `Y8.T`、`QW`、`ZJ`、`lD` | `Y8.T` 的 190 构造 `QW`。`QW.u(int,int,int,int)` 修改 jtermios 结构并调用其方法。`ZJ.write` 的 259 和 `lD.read` 的 519 分别调用 jtermios 的字节写入和读取路径，支持串行设备处理的判断。 |

本次隔离环境中的 Swing 窗口观察另行补充了界面证据。表中给出截图名和 SHA-256 前 12 位以供区分。窗口内容只验证了选项存在和当时显示的取值。

| 窗口 | 观察 |
| --- | --- |
| `swing-ssh2.png` · `d72b42b8502a` | 主机、端口 22、备注、用户名、密码、私钥、智能加速、启用 Exec Channel。 |
| `swing-terminal.png` · `98d9c4420e24` | 窗口显示 UTF-8，Backspace 与 Delete 有独立按键序列选择。 |
| `swing-proxy.png` · `a8c88490cb16` | 提供不使用代理、添加、编辑、删除。提示启用代理后智能加速失效。 |
| `swing-tunnel.png` · `ea64238dd7d4` | 隧道列表包含名称、类型、监听端口、目标地址和目标端口。 |

上述证据没有证明各个协议与原程序逐字节等价，也未验证厂商加速服务、真实企业跳板机、物理串口设备或原程序在所有选项组合下的行为。

## Go 实现选择

`internal/transport` 只负责连接、字节流和端口转发。界面、凭据持久化、主机指纹信任决策、键位映射、监控和文件操作由调用方管理。

- `Dial(ctx, cfg, callbacks)` 返回一个会话。取消 `ctx` 会中止建立连接或关闭已建立的会话。默认建连超时为 30 秒，包含认证等待。主机指纹回调是 SSH 必填项，后续重协商固定已接受的公钥。`Config` 的密码、私钥口令、代理密码不参与 JSON 序列化。
- `ssh` 支持密码、密钥及其口令、SSH agent 和交互式认证。交互问题交给调用方回答。显式启用 agent 转发会让所连接的主机在会话内访问本机 agent 的签名能力，适用于可信主机。默认关闭。
- `ssh` 申请 PTY。`sftp` 只建立认证后的 SSH 连接，`Read` 等待断开。`SSH()` 返回同一连接给文件与监控模块共享。`Ping(ctx)` 测量 SSH 请求应答往返时间，`KeepAlive` 为正数时启用周期保活。
- `local` 使用本地登录 shell 和 PTY。`telnet` 支持终端类型、窗口尺寸、回显、二进制和 IAC 转义协商。`serial` 支持指定设备、波特率、数据位、停止位与奇偶校验。Telnet 自身不加密。
- UTF-8 和 `raw` 保留原始字节。其他编码使用流式转换，支持 GBK、GB18030 和 Big5 等。`Resize(cols, rows)` 更新本地 PTY、SSH 窗口或已协商 NAWS 的 Telnet 会话。
- `DialProxy` 供 FTP 控制与被动数据通道复用，支持直连、HTTP CONNECT 和 SOCKS5。此函数的上下文只约束拨号，与整个会话的 `Dial` 不同。代理与 SSH 跳板同时配置时，先经代理连接最外层跳板。不会因代理失败而自动改走直连。
- `StartForward`、`StopForward` 与 `Forwards` 管理本地、远程和动态转发。只填监听端口时使用 `127.0.0.1`。端口 `0` 自动分配。动态转发提供仅回环地址的 SOCKS5 CONNECT。关闭会话会关闭规则和活跃连接。

### 桌面端的连接约定

新建连接的界面默认超时为 90 秒，向底层显式传值。留空密码或加密密钥口令时，登录阶段向用户询问。服务端交互式挑战与客户端发起的登录询问分开处理。勾选保存的登录输入仅在目标相符且认证成功后交给钥匙串，服务端挑战的应答不持久化。当前连接可选代理或跳板机，跳板机自身可以再使用代理。

远程字符环境默认不修改。选择 `C.UTF-8`、`en_US.UTF-8` 或 `zh_CN.UTF-8` 时在 PTY 前请求 `LC_CTYPE`，服务器可拒绝。退格键选择 ASCII Backspace 或 ASCII Delete 时，PTY 同时请求对应的 `VERASE`。终端字符编码是独立的流式转换设置。

### 独立端口映射

`internal/transport/mappings.go` 在主窗口存续期间管理本地 TCP 映射。每条映射只监听 `127.0.0.1`，端口 0 请求自动分配。使用显式指定的固定目标，可通过自有 SOCKS5 或 HTTP CONNECT 代理连接。规则保存在本机设置，重新打开应用需手动启动。停止时取消挂起的拨号并关闭活动连接。传输保留 TCP 半关闭语义，允许客户端结束写入后继续读取响应。它不代表原厂节点的加速能力。

## 针对性验证

已在 macOS arm64 上运行下列模块检查。

```sh
go test -mod=readonly -race -timeout 60s ./internal/transport
go vet -mod=readonly ./internal/transport
gofmt -l internal/transport
```

`TestLocalMapping` 另外覆盖直连和两类代理的收发、半关闭、状态、重复启动、停止和退出后拒绝启动。桌面实测通过映射登录隔离 OpenSSH，停止后会话断开且原端口可重新绑定。

测试使用临时生成的 SSH 主机密钥、用户密钥、内存 agent、回环监听器和伪终端。覆盖主机指纹拒绝、取消弹窗等待、密码与交互认证、密钥口令、agent 转发、PTY 和窗口大小、保活、二进制及大块粘贴、SSH 跳板、三种隧道的收发和关闭、CONNECT 响应后的首包保留、Telnet 分片协商、GBK 跨块转换、串口短写和伪终端读写。此验证不需要外部主机、真实账户或实际串口硬件。
