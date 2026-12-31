# AGENTS.md — image-tile-cutter 决策原则

本文件是本仓的取舍总纲。细节正主：使用指南在 README.md / README.zh-CN.md，
版本变化在 CHANGELOG.md。与细节文档冲突时以细节文档为准并回来改这里；
原则之间冲突时按编号小的优先。

## 原则（带优先级）

1. **manifest.json 是切图与拼接的唯一契约**：每条记录含源文件、切片文件、行列、倍率、矩形坐标和原图尺寸，坐标以记录倍率下的图像为准；拼接只认清单，不从文件名猜位置。旧清单未记录倍率时按 100% 兼容。
2. **拼接 fail-closed**：切片缺失、损坏、尺寸不足或坐标错位时立即停该图拼接并指出具体文件，不猜、不补、不跳过。裁剪、过滤和边缘策略留下的透明区域保留，不填色。
3. **入口校验、错误报源文件**：批处理入口先校验模式、尺寸、倍率、阈值与输出名称；读写错误立即终止任务并报告源文件，不吞错续跑。
4. **更新只用签名完整包**：自动更新下载单个完整包并验 Ed25519 签名，验不过不装；发布后清理 R2 历史文件只留最新版，程序显示版本与发布版本一致。
5. **纯逻辑与界面分开**：cutter.go 管切图、过滤与拼接，main.go 管 MyGo 界面；新逻辑先落 cutter.go 并带测试，不往界面文件里堆。
6. **真实样图验收**：大图读取、缩放与多倍率拼接用仓库保存的真实整孔明场图像（testdata/）验收，不用合成小图冒充。

## 构建与验证

- Windows x64，Go 版本以 go.mod 为准。本地检查：

  ```powershell
  gofmt -l (git ls-files '*.go')
  go mod verify
  go vet ./...
  go test -count=1 ./...
  go build -trimpath -ldflags "-s -w -H windowsgui" -o ImageTileCutter.exe .
  ```

- CI（.github/workflows/ci.yml）三段式：windows-latest 跑格式、依赖、vet、全部测试与 Windows 编译；verify 作业逐项核对 job 标签、runner_id 与 annotation 原文，确认是计费拒绝且未分配 runner 才回退 240 自托管（ci240-winpub-tile），确认不了就阻断，不无条件降级。
- 正式发布走 build.ps1（MyGo CLI 加签名密钥），-Upload 需要发布环境。

## 成功标准（基线/护栏）

- 护栏：CI 全绿才算过，格式、vet、测试、Windows 编译任一失败即红。
- 已有数字：滑动窗口示例 512px、重叠 64px、步进 448px；倍率 100%/50%/25% 分目录输出。这些是规格不是质量基线。
- 拼接还原像素一致护栏已建：stitching_test.go 逐像素比对切完拼回与原图（513×387 等三倍率），CI 跑全部测试。
- 待测：质量指标阈值基线（背景占比、灰度方差、拉普拉斯方差、Otsu 前景占比给了方法没给阈值）、处理速度与大图内存上限。
