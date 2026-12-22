# 终端与连接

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

新建连接的界面默认超时为 90 秒，向底层显式传值。留空密码或加密密钥口令时，登录阶段向用户询问。服务端交互式挑战与客户端发起的登录询问分开处理。勾选保存的登录输入仅在目标相符且认证成功后加密保存到本机。连接、私钥口令和代理密码共用 macOS 钥匙串中的应用主密钥。服务端挑战的应答不持久化。当前连接可选代理或跳板机，跳板机自身可以再使用代理。

远程字符环境默认不修改。选择 `C.UTF-8`、`en_US.UTF-8` 或 `zh_CN.UTF-8` 时在 PTY 前请求 `LC_CTYPE`，服务器可拒绝。退格键选择 ASCII Backspace 或 ASCII Delete 时，PTY 同时请求对应的 `VERASE`。终端字符编码是独立的流式转换设置。

### 独立端口映射

`internal/transport/mappings.go` 在主窗口存续期间管理本地 TCP 映射。每条映射只监听 `127.0.0.1`，端口 0 请求自动分配。使用显式指定的固定目标，可通过自有 SOCKS5 或 HTTP CONNECT 代理连接。规则保存在本机设置，重新打开应用需手动启动。停止时取消挂起的拨号并关闭活动连接。传输保留 TCP 半关闭语义，允许客户端结束写入后继续读取响应。

## 针对性验证

已在 macOS arm64 上运行下列模块检查。

```sh
go test -mod=readonly -race -timeout 60s ./internal/transport
go vet -mod=readonly ./internal/transport
gofmt -l internal/transport
```

`TestLocalMapping` 另外覆盖直连和两类代理的收发、半关闭、状态、重复启动、停止和退出后拒绝启动。桌面实测通过映射登录隔离 OpenSSH，停止后会话断开且原端口可重新绑定。

测试使用临时生成的 SSH 主机密钥、用户密钥、内存 agent、回环监听器和伪终端。覆盖主机指纹拒绝、取消弹窗等待、密码与交互认证、密钥口令、agent 转发、PTY 和窗口大小、保活、二进制及大块粘贴、SSH 跳板、三种隧道的收发和关闭、CONNECT 响应后的首包保留、Telnet 分片协商、GBK 跨块转换、串口短写和伪终端读写。此验证不需要外部主机、真实账户或实际串口硬件。
