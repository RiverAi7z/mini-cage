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

浏览器是 Google 官方的 Chrome（arm64），装在系统镜像里，从 Google 的 apt 源更新：默认每次启动时检查，可按环境关掉。系统镜像不含 Claude Desktop：桌面版环境首次启动时从 Anthropic 的 apt 源安装最新版，之后每次启动前检查更新。

早先用 Debian Chromium 建的环境，下次启动时自动换到新系统（`internal/engine/upgrade.go`）：旧系统把用户目录打包，新系统解包，Chromium 的数据交给 Chrome。旧系统盘保留到再下一次启动。

**备份**：停止的环境可以从 ⋯ 菜单导出成一个 `.cage` 文件（gzip 压缩的 tar：设置、用户目录、私有共享文件夹），侧边栏可导入。系统不在里面，缓存和 Chrome、Claude 会自己重新下载的东西也不带，所以一般只有几 MB；共享文件夹里的文件原样带上。导出时在磁盘的克隆上后台开一次机来打包（`internal/engine/pack.go`）；导入的环境首次启动时用本机的系统镜像，再解开用户目录。0.3.3 及以前导出的整盘备份仍可导入。文件里有登录状态和代理密码。导入的环境不带工作目录，需要重新选择。

语言和时区默认跟随代理出口，语言可按环境单独指定。改了 `guest/user-data` 要同时提高 `engine.go` 里的 `baseVersion`。

设置页可改语言、外观、虚拟机核数与内存、断网暂停超时，以及下载来源（下载一律跟随系统代理）：

- **mihomo**：列出 GitHub 上的版本，下载后核对 SHA-256；也可选本地二进制或 `.gz`。存到数据目录的 `bin/mihomo`，环境下次启动时生效。
- **系统镜像源**：Debian 官方、南京大学、瑞典 ACC，或自定义（镜像目录需含 `debian-13-generic-arm64.tar.xz` 和 `SHA512SUMS`）。校验清单来自同一个源，自定义源要选可信的。

## 发布和自动更新

```sh
./release.sh   # DMG、签名的更新包和清单，都在 build/darwin-arm64
```

版本号在 `mygo.json`。发布时打标签 `v<版本号>`，把 `.dmg`、`.tar.gz` 和 `update-darwin-arm64.json` 一起传到 GitHub Release，并设为 latest：已安装的应用读这个清单，在菜单栏 Cage → Check for Updates… 或设置页点“更新”即可换成新版（环境要先停止）。更新包用本机 `~/Library/Application Support/mygo/update-keys/cage/mygo-update.key` 签名，公钥在 `mygo.json` 里。私钥丢了，已安装的应用就收不到更新，请另行备份。

`vm-browser/`、`webkit-test/` 是早期样机。
