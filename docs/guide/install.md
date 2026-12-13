# 安装

### 一键安装（Linux / macOS）

```sh
curl -fsSL https://eomecon.com/mink/install.sh | sh
```

脚本按 `uname` 选平台，下载同目录的 `checksums.txt` 校验 SHA-256，装到 `/usr/local/bin`
（不可写时退回 `~/.local/bin`）。交互式运行时会提示选择下载源（GitHub 或 Gitee）；管道
输入时默认 GitHub。

指定下载源或版本：

```sh
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitee
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitcode
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo github v0.4.0
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- v0.4.0
```

环境变量：

```sh
MINK_INSTALL_DIR=$HOME/bin sh <(curl -fsSL https://eomecon.com/mink/install.sh)
```

`MINK_BASE_URL` 可以指向镜像（需同时给 `MINK_VERSION`），脚本只认
`mink_<version>_<os>_<arch>.tar.gz` 和 `checksums.txt` 两个文件名。

### 发布制品

| 平台 | 文件 |
| --- | --- |
| Linux x86-64 | `mink_0.4.0_linux_amd64.tar.gz` |
| Linux arm64 | `mink_0.4.0_linux_arm64.tar.gz` |
| macOS Apple silicon | `mink_0.4.0_darwin_arm64.tar.gz` |
| macOS Intel | `mink_0.4.0_darwin_amd64.tar.gz` |

压缩包里是 `mink`、`LICENSE`、`README.md`；`checksums.txt` 是四个包的 SHA-256。纯 Go
编译，不需要 cgo，也没有运行时依赖。

国内镜像在 [Gitee](https://gitee.com/eomecon/mink/releases) 与
[GitCode](https://gitcode.com/eomecon/mink/releases) 上有同一批制品。装镜像版用
`--repo gitee` 或 `--repo gitcode`：

```sh
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitee
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitcode
```

### 升级

装好之后不必再跑脚本：`mink update` 会下载 release、核对 `checksums.txt`、把当前
二进制换成新版，旧的留成 `<名字>.bak-<旧版本>`。

```sh
mink update --check      # 只看当前版本与最新版本，不下载不写盘
mink update              # 升到最新
mink update --repo gitee # 指定源：github / gitee / gitcode
mink update --version 0.4.0
mink update --version 0.0.9 --allow-downgrade  # 降级要显式同意
mink update --no-backup  # 不保留旧版
```

`--repo` 选源，和 `scripts/install.sh` 认同一套：`github`、`gitee`、`gitcode`。
不给 `--repo` 也不给 `--base-url` 时，`mink update` 会请求一次
`https://ipinfo.io/country`（3 秒超时），`CN` → Gitee，其余 → GitHub；识别失败
（超时、非 200、空 body、被墙）静默回落 GitHub，不会让升级失败。识别只做一次，
`--check` 也一样。结果里 `source` 字段给出实际使用的 release 根，方便确认这次升级
走的是哪个源。

`--base-url`（或 `MINK_BASE_URL`）指向任意镜像，优先级高于 `--repo`；同时给
`--base-url` 和 `--repo` 会报 `invalid_argument`，不会静默取其一。镜像没有
"latest" 跳转也没有 Gitee v5 API，必须同时给版本（`--version` 或 `MINK_VERSION`）。

版本按 `X.Y.Z` 比较，带 `-rc1` 这类预发布后缀时低于同号正式版（`1.0.0-rc1 <
1.0.0`），数字段按数值比较（`0.10.0 > 0.9.0`）。不带 `--version` 时，latest 不比
当前版本新就报 `up_to_date: true` 并直接返回，不下载；`--version` 低于当前版本
默认拒绝（`refusing to downgrade ...; pass --allow-downgrade`），加
`--allow-downgrade` 才会装，结果里 `downgrade: true`。

校验是硬门槛：`checksums.txt` 里没有该资产的行、或哈希对不上，都会中止，
原文件一个字节都不动，临时文件也一并清掉。替换是「写同目录临时文件 → fsync →
rename」，所以不会出现半截二进制。压缩包下载上限 64 MiB，解压出的单个文件上限
128 MiB，超限同样中止并报出限值与实际字节数。

替换前会先运行一次下载来的二进制，`version` 报出的版本与目标不一致就中止：坏包
不会落地，也不会留下 `.bak`。目标若是符号链接（Homebrew、`~/.local/bin` 的 shim），
替换发生在链接指向的真实文件上，链接本身保留；结果里 `installed` 是真实路径，另
有 `path` 给出传入的那个链接路径（两者相同时省略）。

`--base-url` / `MINK_BASE_URL` 用 `http://` 且不是本机时，stderr 会打一行警告：
`checksums.txt` 与资产同源，明文下两者可以被一起替换。checksum 只防下载损坏与
截断，不防发布源本身被攻破。旧的 `<名字>.bak-<版本>` 会一直累积，需要手工清理。

### 从源码

需要 Go 1.27 或更高（`go.mod` 的 `go` 指令是下限，`modernc.org/sqlite` 自身要求 1.26）。

```sh
go build -o bin/mink ./cmd/mink   # 本地构建
go install github.com/eomecon/mink/cmd/mink@latest
```
