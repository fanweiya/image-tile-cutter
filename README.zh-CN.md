<div align="center">

<img src="resources/icon.png" width="96" height="96" alt="ImageTileCutter">

# ImageTileCutter

**把大图切成小图，再按原位置拼接**<br>
手动圈选区域，预览每张切片的保留结果，按多个倍率导出。

[![最新版本](https://img.shields.io/github/v/release/fanweiya/image-tile-cutter?color=2563eb)](https://github.com/fanweiya/image-tile-cutter/releases/latest)
[![下载量](https://img.shields.io/github/downloads/fanweiya/image-tile-cutter/total)](https://github.com/fanweiya/image-tile-cutter/releases)
[![收藏数](https://img.shields.io/github/stars/fanweiya/image-tile-cutter?style=flat)](https://github.com/fanweiya/image-tile-cutter/stargazers)
[![CI](https://img.shields.io/github/actions/workflow/status/fanweiya/image-tile-cutter/ci.yml?branch=master&label=CI)](https://github.com/fanweiya/image-tile-cutter/actions/workflows/ci.yml)
<br>
[![Windows x64](https://img.shields.io/badge/Windows-x64-0078D4)](https://github.com/fanweiya/image-tile-cutter/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/fanweiya/image-tile-cutter?logo=go&logoColor=white)](go.mod)
[![许可证](https://img.shields.io/badge/license-MIT-15803d)](LICENSE)

[English](README.md) · **简体中文** &nbsp; | &nbsp; [下载 Windows 版](https://github.com/fanweiya/image-tile-cutter/releases/latest/download/ImageTileCutter.exe) · [示例图片](testdata/whole-well-bf.jpg) · [更新日志](CHANGELOG.md)

</div>

## 用明场图像完成一次切图

1. 在 Windows x64 上直接运行 **ImageTileCutter.exe**。把[明场样本](testdata/whole-well-bf.jpg)保存到空文件夹，将文件夹拖入窗口，另外选择一个输出目录。
2. 打开「批量智能切图」，选择「滑动窗口切分」。将宽度和高度都设为 **512 像素**，横向和纵向重叠都设为 **64 像素**。这样窗口每次移动 448 像素。
3. 预览切片网格，保留 **100%** 倍率，选择 **PNG** 输出并执行切图。在「切片画廊抽检」中放大查看结果。
4. 将 `manifest.json` 和切片保存在一起。打开「反向还原拼接」，选择输出目录里的 `manifest.json` 清单文件，重建完整视野。

支持读取 PNG、JPEG、TIFF、BMP 和 WebP 图像，输出 PNG 或 JPEG 切片。需要保留不规则选区外的透明区域时请选择 PNG。

## 选择切图方式

| 目标 | 设置 |
| --- | --- |
| 制作固定尺寸的训练图片 | 选择滑动窗口，分别设置横向与纵向重叠，支持像素与百分比 |
| 将视野均分为多个区域 | 选择「等分网格切分」，填写行数与列数 |
| 只保留感兴趣的区域 | 打开「交互框选裁剪」，拖动矩形或标记至少三个多边形顶点。PNG 中多边形外部的像素透明 |
| 比较不同倍率 | 可同时选择 100%、50% 和 25%。多倍率输出分别保存在 `scale_1.00x`、`scale_0.50x` 等目录中 |

当最后一个窗口超出图像边缘时，可选择以下处理方式。

| 边缘处理 | 结果 |
| --- | --- |
| 回溯 | 将最后一个窗口移回图像内部，边缘处的重叠可能增加 |
| 填充补全 | 填充剩余区域，保持指定宽高 |
| 丢弃边缘 | 跳过尺寸不足的边缘切片 |
| 保留实际 | 按剩余像素输出较小的切片 |

## 导出前检查切片

放大图像后，可以通过小地图确认当前视野。将鼠标悬停在网格上，查看行列号、像素范围、亮度、质量指标和排除原因。红色叉号表示该切片已被排除，也可以手动排除或恢复切片。

- **背景占比**用于识别接近单色的切片，**灰度方差**反映纹理变化。
- **拉普拉斯方差**有助于定位模糊区域，**大津法前景占比**用于估算前景覆盖范围。
- 热力图可以切换方差、清晰度与前景占比。批量使用阈值前，可在图像边缘和信号较弱的区域检查筛选结果。

预览时使用缩小后的图像进行浏览。批量切图时逐张解码原图，同一张原图的切片可以并发写入。

## 通过清单拼接

`manifest.json` 为每张切片记录来源文件 `source_file`、切片路径 `tile_file`、行列号 `row` 和 `col`、倍率 `scale`、矩形范围（`x`、`y`、`width`、`height`）与原图尺寸。坐标以对应倍率的图像为准。没有记录倍率时按 100% 处理。

原图为 `slide.tif` 时，100% 和 50% 的拼接结果分别为 `stitched_slide.png` 和 `stitched_slide_scale0.5x.png`。选区、过滤规则和边缘设置排除的区域保持透明。如果清单中的切片缺失、无法解码、尺寸不足或坐标越界，程序会停止当前图像的拼接并指出对应文件。

## 构建与更新

在 Windows x64 上安装 [go.mod](go.mod) 指定的 Go 版本，并保留仓库中的[测试图像](testdata/README.zh-CN.md)。

```powershell
go test -count=1 ./...
go build -trimpath -ldflags "-s -w -H windowsgui" -o ImageTileCutter.exe .
```

[main.go](main.go) 管理 MyGo 界面，[cutter.go](cutter.go) 负责切图、过滤和拼接。本地构建无需私钥。推送与版本号匹配的标签后，[发布流程](.github/workflows/release.yml) 仅在签名步骤读取 `update-signing` 环境中的项目专用 Ed25519 私钥，签署更新清单和完整包，自动发布到 GitHub Releases。

检查更新和下载完整包时优先直连 GitHub Releases。下载或验证失败时，依次通过 gh-proxy.com 和 gh-proxy.org 读取同一份公开文件。程序会验证清单签名，并在安装前校验完整包。旧版通过原地址获取过渡更新，安装后重启即可。

通过托盘菜单的「检查更新」下载完整更新包，程序会校验 Ed25519 签名。也可以从 [Releases](https://github.com/fanweiya/image-tile-cutter/releases) 手动下载。

## 许可证

[MIT](LICENSE)
