# 系统监控、进程与网络

## 核对范围

目标是 `/Applications/FinalShell.app` 4.6.5。REA 6.4.0 读取了应用包清单与版本，Java 字节码由 `javap` 单独检查。隔离环境中的界面截图仅用于确认入口和字段。

| 依据 | 能确认的事实 |
| --- | --- |
| REA `ev_be47e383f16bdba9bd2b47a195fcbc77fff86522c3572323e123cf9d89252fa9` | Info.plist 标明版本 4.6.5。 |
| REA `ev_b6cd4d6ad8e942ef50fcec766598ac86e1c00a00ecc1a5302b1d6b6478ec8471` | 应用清单 `agm_b17b03fe8dbe8d9b8b1f33cf63be292e448d95c4b5f81f01ecfe210ac3c51f2b` 确立了包内文件范围。 |
| `window.png`，SHA-256 前 12 位 `620242d924a6` | 主界面含系统信息、运行时长、负载、CPU、内存、交换、按进程显示内存与 CPU 的表格、上下行曲线、延迟和磁盘容量。 |
| `swing-tools.png`，`f4ab2e05fdc0` | 工具区含路由追踪、进程管理、网络监控及速度测试。 |
| `swing-ssh2.png`，`d72b42b8502a` | SSH 设置中勾选了 Exec Channel，旁边说明关闭后无法监控服务器信息。 |
| `oshi.hardware.platform.linux.LinuxCentralProcessor` | `getSystemCpuLoadTicks` 偏移 7 和 `getProcessorCpuLoadTicks` 偏移 15 读取路径常量 `/proc/stat`。 |
| `oshi.hardware.platform.linux.LinuxGlobalMemory.updateMeminfo` | 偏移 17、162、194、275 引用了 `/proc/meminfo`、`MemTotal`、`MemAvailable`、`SwapFree`。 |
| `com.SL.E` | 偏移 3、6 访问 JVM 堆，15、23、31 获取已用、已提交和上限。这些值描述 Java 进程，不能用来证明服务器内存的计算方式。 |

可在应用的 `Contents/app` 目录复核字节码，目标 JAR 的 SHA-256 为 `0454247139b3355d603b5039f19aca5b2300aa8841108e1e2696272d04cbe3b1`。

```sh
javap -classpath finalshell.jar -c -p com.SL \
  oshi.hardware.platform.linux.LinuxCentralProcessor \
  oshi.hardware.platform.linux.LinuxGlobalMemory
```

主程序含混淆和反射。上述证据未建立界面与 OSHI 之间的直接调用链。原程序的远端采集命令、刷新间隔、各指标公式、速度测试端点及限额仍未确认。以下说明描述本项目的实现。

## 使用约定

每个活动会话保留一个 `monitor.New(client)` 实例。SSH 使用已有的连接和当前用户权限，禁用 Exec Channel 时应跳过监控。本机用 `monitor.New(nil)`。采样由调用方触发，模块不常驻轮询，不在服务器安装文件。

- `Sample(ctx)` 返回主机名、操作系统、内核、架构、运行秒数、CPU 型号与各核用量、1/5/15 分钟负载、内存与交换、文件系统、磁盘读写、网卡收发及进程表。时间戳采用本机 Unix 毫秒。容量和速率的单位分别为字节、字节每秒。首帧网络及磁盘速率为零，CPU 首帧为累计平均，后续使用相邻采样的差值。计数器回退时重置相应基线。
- Linux 使用单条 `sh -s` 通道读取 procfs，配合 `awk`、`df` 和 `ps`。没有 `ps` 时取进程状态文件中的数字 UID。可用内存优先使用 `MemAvailable`。同一块存储可能同时出现在物理设备和逻辑卷中，查看单设备读写速率更准确。
- macOS 使用 Mach 处理器、内存计数器及系统命令。默认显示可写的 APFS 数据卷在前，共享同一容器的卷不可直接相加。禁用 cgo 的构建通过 `top` 和 `vm_stat` 读取汇总值，缺少分核数据且开销较大。
- 进程表按 CPU、常驻内存降序排列，最多显示 4096 项。多线程进程可超过 100%。只收集进程名，不收集命令行参数或环境变量。`Signal(ctx, pid, signal, startId)` 支持 `TERM`、`KILL`、`STOP`、`CONT`。界面应展示目标并确认，传回所选行的 `startId`。后端检查最近两分钟内的采样、PID 和启动标识，发送前重新核对。复核与发送之间存在很短的时间差，两步并非原子操作。
- `Connections(ctx)` 按需查看当前系统已存在的 TCP、UDP 套接字，使用数字地址，不向列出的端点发起连接。macOS 使用 `lsof`，Linux 优先使用 `ss`，其次为 `netstat` 和 `/proc/net`。进程信息可能因权限或数据源限制而缺失，此时 PID 为零。
- `SpeedTest(ctx)` 由用户触发，经当前 SSH 会话依次上传和下载内容全为零的数据，每个方向 4 MiB。使用 `wc -c` 校验接收量，`dd` 读取 `/dev/zero`，不保存文件。结果为有效载荷速率，计时包含远端命令启动与结束确认。共享带宽、其他会话流量和终端往返延迟都会影响结果。单个会话同时只允许一次测速，最长 90 秒。

采样、连接列表、进程动作各限 8 秒，常规命令输出上限为 2 MiB。取消时关闭独立通道，保留终端连接。部分指标缺失时查看 `warnings`。远程采样针对 Linux，尚未验证远端 macOS、BSD、Windows 或厂商加速网络。

进程表使用 PID 和父 PID 关系排除此次采集脚本及其子进程，避免短命 `ps` 和 `awk` 自己占据 CPU 排行。此过滤按进程关系进行，保留其他用户正常启动的同名命令。系统工具中的路由追踪从 Mac 对当前 SSH 连接可见的数字地址执行。走代理或跳板时，可见的对端可能是中间节点，并不保证显示完整链路。

## 定向验证

- macOS arm64 采样两次，验证主机、CPU、内存、磁盘、网卡、进程与 JSON 序列化。另行验证关闭 cgo 后的汇总采样。
- 临时回环 SSH 服务验证采样请求、进程启动标识检查、取消后连接可复用、测速双向各 4 MiB 和不完整传输报错。测速使用固定的 `wc` 和 `dd` 命令。
- 使用禁用外部网络并设为只读根文件系统的 BusyBox 1、Alpine 3.20、Debian bookworm-slim、Golang 1.22.5-bullseye 容器运行 Linux 用例。验证采样、查找测试进程自己的回环监听套接字、向测试新建的 `sleep` 子进程发送 TERM。未在业务主机上执行验证。
- 定向测试覆盖 CPU/IO 差值、计数器回退、PID 复用、数据不完整、输出限额、IPv4 与 IPv6 地址解码。macOS 使用竞态检查，另运行 `go vet -mod=readonly ./internal/monitor` 与 `gofmt -l internal/monitor`。
- 后续采集器过滤用例在 Debian、Alpine 和 Ubuntu 上单独复核。桌面应用通过隔离的 Debian OpenSSH 会话查看指标、进行双向测速，并对实验创建的 `sleep` 进程发送 TERM 后核对其退出。路由追踪只验证了本机回环地址。

```sh
go test -mod=readonly -race -timeout 45s ./internal/monitor
```
