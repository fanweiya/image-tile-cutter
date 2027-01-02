# AGENTS.md — image-tile-cutter 决策原则

本文件是本仓的取舍总纲。细节正主：使用指南在 README.md / README.zh-CN.md，
版本变化在 CHANGELOG.md。与细节文档冲突时以细节文档为准并回来改这里；
原则之间冲突时按编号小的优先。

## 原则（带优先级）

1. **manifest.json 是切图与拼接的唯一契约**：每条记录含源文件、切片文件、行列、倍率、矩形坐标和原图尺寸，坐标以记录倍率下的图像为准；拼接只认清单，不从文件名猜位置。旧清单未记录倍率时按 100% 兼容。
2. **拼接 fail-closed**：切片缺失、损坏、尺寸不足或坐标错位时立即停该图拼接并指出具体文件，不猜、不补、不跳过。裁剪、过滤和边缘策略留下的透明区域保留，不填色。
3. **入口校验、错误报源文件**：批处理入口先校验模式、尺寸、倍率、阈值与输出名称；读写错误立即终止任务并报告源文件，不吞错续跑。
4. **更新只用签名完整包**。从 GitHub Releases 下载完整包并校验 Ed25519 签名，验签失败停止安装。程序显示版本与发布版本一致。
5. **纯逻辑与界面分开**：cutter.go 管切图、过滤与拼接，main.go 管 MyGo 界面；新逻辑先落 cutter.go 并带测试，不往界面文件里堆。
6. **真实样图验收**：大图读取、缩放与多倍率拼接用仓库保存的真实整孔明场图像（testdata/）验收，不用合成小图冒充。

## 构建与验证

- Windows x64，Go 版本以 go.mod 为准。本地检查：

  ```powershell
  gofmt -l (git ls-files '*.go')
  go mod verify
  go vet ./...
  go test -count=1 ./...
  go build -trimpath -ldflags "-s -w -H windowsgui" -o .verification/ImageTileCutter.exe .
  ```

- CI 检查格式、依赖、静态分析、全部测试和 Windows 编译。

## 发布和跨机协作

- 从 `origin/master` 同步最新提交，保留本地改动。动手前确认其他维护者的工作范围。源码归档和便携 EXE 不代表当前分支，Git 会忽略部分构建产物。
- 常规 CI 和正式构建优先使用 GitHub 托管 Windows。只有 `windows-result.yml` 确认同一次任务明确耗尽额度、尚未分配 Runner 且未执行步骤时，才允许 `ci240-winpub-tile` 测试和构建。拉取请求、付款失败/卡异常、超时、取消或测试失败均不得切换（spending limit/budget 耗尽属额度耗尽、切 240；付款失败/卡异常不切；判定失败/超时默认 route=hosted，不挂发布链）。240 不接收私钥和发布写权限。
- 手动运行 `release.yml` 只测试打包。正式发布前核对 CI、应用版本、`mygo.json`、更新日志和已有 Release。在 `master` 当前提交推送未使用的 `vX.Y.Z` 标签。工作流通过 `./build.ps1 -ForRelease` 构建，独立的 GitHub 托管任务在 `update-signing` 环境用本项目密钥签名、验签，随后发布。说明或维护工具变更无需创建应用版本。
- 仅使用 GitHub Releases，保留历史版本，不向 R2 上传。旧客户端若仍请求停用的更新地址，应从本仓库最新正式 Release 手动升级一次。打包其他产品前核对便携 EXE 的版本与 GitHub 附件 SHA-256，排除旧版和备份。
- 发布后在 PowerShell 设置 `$env:MYGO_VERIFY_ROUTES='1'`，运行 `go test -count=1 -v -run '^(TestPublishedUpdateIntegrity|TestPublishedReleaseRoutes)$' .`，核验 GitHub 直连、`gh-proxy.com` 和 `gh-proxy.org` 的清单、完整包及签名。

## 成功标准（基线/护栏）

- 护栏：CI 全绿才算过，格式、vet、测试、Windows 编译任一失败即红。
- 已有数字：滑动窗口示例 512px、重叠 64px、步进 448px；倍率 100%/50%/25% 分目录输出。这些是规格不是质量基线。
- 拼接还原像素一致护栏已建：stitching_test.go 逐像素比对切完拼回与原图（513×387 等三倍率），CI 跑全部测试。
- 待测：质量指标阈值基线（背景占比、灰度方差、拉普拉斯方差、Otsu 前景占比给了方法没给阈值）、处理速度与大图内存上限。
