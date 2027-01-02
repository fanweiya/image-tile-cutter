<div align="center">

<img src="resources/icon.png" width="96" height="96" alt="ImageTileCutter">

# ImageTileCutter

**Turn large images into tiles and stitch them back together.**<br>
Choose a region, preview which tiles will be kept and export at multiple scales.

[![Release](https://img.shields.io/github/v/release/fanweiya/image-tile-cutter?color=2563eb)](https://github.com/fanweiya/image-tile-cutter/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/fanweiya/image-tile-cutter/total)](https://github.com/fanweiya/image-tile-cutter/releases)
[![Stars](https://img.shields.io/github/stars/fanweiya/image-tile-cutter?style=flat)](https://github.com/fanweiya/image-tile-cutter/stargazers)
[![CI](https://img.shields.io/github/actions/workflow/status/fanweiya/image-tile-cutter/ci.yml?branch=master&label=CI)](https://github.com/fanweiya/image-tile-cutter/actions/workflows/ci.yml)
<br>
[![Windows x64](https://img.shields.io/badge/Windows-x64-0078D4)](https://github.com/fanweiya/image-tile-cutter/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/fanweiya/image-tile-cutter?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/license-MIT-15803d)](LICENSE)

**English** · [简体中文](README.zh-CN.md) &nbsp; | &nbsp; [Download for Windows](https://github.com/fanweiya/image-tile-cutter/releases/latest/download/ImageTileCutter.exe) · [Sample image](testdata/whole-well-bf.jpg) · [Changelog](CHANGELOG.md)

</div>

## Make your first set of tiles

1. Run **ImageTileCutter.exe** on Windows x64. Save the [brightfield sample](testdata/whole-well-bf.jpg) in an empty folder and drag that folder into the window. Choose a separate output folder.
2. Open the batch tiling tool and choose a sliding window. Set the tile width and height to **512 px** and the overlap on each axis to **64 px**. The window advances 448 pixels per step.
3. Preview the grid. Keep the scale at **100%**, select **PNG** and run the job. Review the results in the tile gallery.
4. Keep `manifest.json` with the tiles. Open the stitching tool and select the `manifest.json` file inside the output folder to reconstruct the field.

The app reads PNG, JPEG, TIFF, BMP and WebP files. It writes PNG or JPEG tiles. Use PNG to preserve transparency in irregular crops.

## Choose the crop

| Task | Setting |
| --- | --- |
| Create fixed-size training images | Choose a sliding window. Set horizontal and vertical overlap independently, in pixels or percentages. |
| Divide a field evenly | Choose a uniform grid and enter the number of rows and columns. |
| Isolate a region of interest | Open the interactive crop tool. Drag a rectangle or mark at least three polygon vertices. Pixels outside the polygon become transparent in PNG output. |
| Compare magnifications | Select any combination of 100%, 50% and 25%. Multiple scales use separate folders such as `scale_1.00x` and `scale_0.50x`. |

When the last window extends beyond the image, choose how to handle the remainder.

| Edge policy | Result |
| --- | --- |
| Shift inward | Move the last window back inside the image. Its overlap may increase. |
| Pad | Fill the uncovered area to keep the requested dimensions. |
| Drop | Skip incomplete edge tiles. |
| Keep actual size | Export the remaining pixels as a smaller tile. |

## Check the selection before export

Use the overview map to navigate a zoomed image. Hover over a tile to see its row, column, pixel bounds, brightness, quality scores and exclusion reason. A red cross marks a rejected tile. You can exclude or restore tiles manually.

- **Background fraction** detects nearly uniform tiles. **Grayscale variance** measures texture.
- **Laplacian variance** helps locate blurred regions. **Otsu foreground fraction** estimates how much of each tile contains foreground.
- Switch the heatmap between variance, focus and foreground fraction to check a threshold across the whole field. Inspect a few edges and faint regions before applying the settings to a batch.

The preview uses a reduced image for navigation. Batch processing decodes one source image at a time and writes its tiles concurrently.

## Reconstruct from the manifest

Each entry in `manifest.json` records `source_file`, `tile_file`, `row`, `col`, `scale`, the rectangle (`x`, `y`, `width`, `height`) and the original dimensions. Coordinates refer to the image at the recorded scale. Entries without a scale use 100%.

For `slide.tif`, the 100% and 50% outputs are `stitched_slide.png` and `stitched_slide_scale0.5x.png`. Areas left out by the crop, filters or edge policy remain transparent. A missing, unreadable, undersized or misplaced tile stops reconstruction of that image and identifies the offending file.

## Build and update

Use Windows x64 and the Go version in [go.mod](go.mod). Keep the [test image](testdata/) in place.

```powershell
go test -count=1 ./...
go build -trimpath -ldflags "-s -w -H windowsgui" -o ImageTileCutter.exe .
```

[main.go](main.go) handles the MyGo interface. [cutter.go](cutter.go) implements tiling, filtering and reconstruction. Local builds need no signing key. Push a matching version tag to run the [release workflow](.github/workflows/release.yml). Only the signing step reads the project's Ed25519 key from the `update-signing` environment. The workflow signs the manifest and full package and publishes them to GitHub Releases.

The updater tries GitHub Releases directly, then gh-proxy.com and gh-proxy.org for the same public assets if a download or verification fails. It verifies the signed manifest and the package before installation. Older installations use their original address to find the transition release. Restart after updating.

Check for updates from the tray menu. The app verifies the Ed25519 signature of the full update package. Manual downloads are available on [Releases](https://github.com/fanweiya/image-tile-cutter/releases).

CI quota routing: spending limit/budget 耗尽属额度耗尽、切 240；付款失败/卡异常不切；判定失败/超时默认 route=hosted，不挂发布链。

## License

[MIT](LICENSE)
