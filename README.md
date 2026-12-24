# Cage

Apple Silicon 上的 Claude 隔离环境。每个环境是一台 Linux 虚拟机，里面跑浏览器或 Claude Desktop，代理、时区、语言、登录数据各自独立。

```sh
./build.sh
open build/darwin-arm64/Cage.app
```

## 结构

| 路径 | 内容 |
|---|---|
| `main.go`、`ui.go`、`env.go`、`pool.go`、`settings.go` | mygo 主界面：左侧环境列表，右侧环境、代理池、设置 |
| `internal/proxy` | 代理格式解析；解析桥（经代理做 DoH，只把 IP 交给上游） |
| `internal/engine` | 单个环境的后台进程：系统安装、mihomo、虚拟机 |
| `vm/main.swift` | 虚拟机窗口；桌面版环境在标题栏切换 Claude 和浏览器 |
| `guest/` | 虚拟机内的安装脚本和会话脚本 |

链路：虚拟机（无网卡）→ vsock → 闸门 → mihomo → 解析桥 → 你的代理。代理留空时为 mihomo → macOS 系统代理。

断网即暂停（`internal/engine/guard.go`）：连不上代理、每秒一次的探测失败、或出口国家改变时，闸门切断所有连接，虚拟机暂停；手动点“恢复”并检查通过后才放行。旧系统镜像里没有校时服务（`cage-clock`），这类环境只切网络、锁屏，不暂停虚拟机。

数据在 `~/Library/Application Support/Cage/`。代理密码保存在 `envs.json` 和 `proxies.json`（权限 0600，明文）。首次启动环境时下载并安装系统镜像，之后新环境直接克隆。

系统镜像不含 Claude Desktop：桌面版环境首次启动时从 Anthropic 的 apt 源安装最新版，之后每次启动前检查更新。Chromium 在系统镜像里，不会自动更新。

语言和时区默认跟随代理出口，语言可按环境单独指定。改了 `guest/user-data` 要同时提高 `engine.go` 里的 `baseVersion`。

设置页可改语言、外观、虚拟机核数与内存、断网暂停超时，以及下载来源（下载一律跟随系统代理）：

- **mihomo**：列出 GitHub 上的版本，下载后核对 SHA-256；也可选本地二进制或 `.gz`。存到数据目录的 `bin/mihomo`，环境下次启动时生效。
- **系统镜像源**：Debian 官方、南京大学、瑞典 ACC，或自定义（镜像目录需含 `debian-13-generic-arm64.tar.xz` 和 `SHA512SUMS`）。校验清单来自同一个源，自定义源要选可信的。

`vm-browser/`、`webkit-test/` 是早期样机。
