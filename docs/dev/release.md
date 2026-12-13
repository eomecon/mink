# 发布

版本号只有一个来源：`mink.go` 的 `mink.Version`，tag 是 `v` + 版本号。

1. 改 `mink.go` 的 `mink.Version`。
2. 在 [CHANGELOG.md](CHANGELOG.md) 顶部加一节 `## <版本号> - <日期>`，写清这一版改了什么。
3. `git tag vX.Y.Z && git push origin main --tags`。

[`.github/workflows/release.yml`](.github/workflows/release.yml) 校验 tag 与
`mink.Version` 一致，跑 `go vet` / `go test`，交叉编译 linux/darwin × amd64/arm64，
生成 `checksums.txt`，再由 `scripts/release-notes.sh` 取出 CHANGELOG 里的同名段落作为
release 正文，末尾自动追加「制品」一节（安装命令、制品文件名、`checksums.txt` 里的
SHA-256），最后 `gh release create --notes-file`。

**没有 CHANGELOG 段落会失败**：workflow 报 `tag vX.Y.Z 在 CHANGELOG.md 里没有对应段落，
先补 CHANGELOG` 并退出 1。这里没有 PR 流程，`--generate-notes` 只会产出空说明，所以不发
没有正文的 release。tag 和版本号对不上时同样直接失败，不会产出名字与内容不一致的制品。

本地预览正文（不需要 dist 也能跑，只列安装命令并提示制品由 CI 生成）：

```sh
scripts/release-notes.sh 0.4.0            # 用 dist/
scripts/release-notes.sh 0.4.0 some/dir   # 指定制品目录
```

### 本地构建与多平台上传

不想等 CI 时，本机交叉编译同一批制品并同时发到 GitHub 与 Gitee：

```sh
scripts/build-release.sh 0.4.0   # 写 dist/：四个 tar.gz + checksums.txt
scripts/upload-release.sh 0.4.0  # GitHub → Gitee → GitCode
```

`upload-release.sh` 从 `~/.config/gitee/credentials.yml` 取 `gitee auth` 存的令牌，用
`Authorization: token` 头发给 Gitee 的 `attach_files`（同一令牌放在 `?access_token=`
查询参数里会被拒成 401）；GitCode 走 `gc release upload`，所以要先 `gc auth login`
（没装或没登录时这一步跳过，不影响前两级）。三级都幂等，已存在的 release 和附件跳过，
可以重复跑。GitHub 用 `gh`，所以要先 `gh auth login`。
