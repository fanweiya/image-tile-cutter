package main

import (
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	xdraw "golang.org/x/image/draw"
)

func TestExecuteStitchingRealImage(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "whole-well-bf.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	original, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	const width, height = 513, 387
	origin := original.Bounds().Min.Add(image.Pt((original.Bounds().Dx()-width)/2, (original.Bounds().Dy()-height)/2))
	sample := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(sample, sample.Bounds(), original, origin, draw.Src)
	inputDir := stitchingTempDir(t)
	sourceName := "whole-well-region.png"
	writeStitchingPNG(t, filepath.Join(inputDir, sourceName), sample)

	gridConfig := TileConfig{Mode: ModeGrid, GridRows: 3, GridCols: 4, OutputFormat: "png"}
	slice := func(t *testing.T, cfg TileConfig) (string, SliceManifest) {
		t.Helper()
		tileDir := stitchingTempDir(t)
		var progress ProgressStats
		if err := ExecuteBatchSlicing(t.Context(), inputDir, tileDir, cfg, &progress); err != nil {
			t.Fatal(err)
		}
		manifestPath := filepath.Join(tileDir, "manifest.json")
		data, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		var manifest SliceManifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			t.Fatal(err)
		}
		return manifestPath, manifest
	}
	stitch := func(t *testing.T, manifestPath string) string {
		t.Helper()
		outputDir := stitchingTempDir(t)
		var progress ProgressStats
		if err := ExecuteStitching(t.Context(), manifestPath, outputDir, &progress); err != nil {
			t.Fatal(err)
		}
		return outputDir
	}

	t.Run("multiple_scales", func(t *testing.T) {
		cfg := gridConfig
		cfg.MultiScales = []float64{1, 0.5, 0.25}
		manifestPath, _ := slice(t, cfg)
		outputDir := stitch(t, manifestPath)
		for _, tc := range []struct {
			name string
			w, h int
		}{
			{"stitched_whole-well-region.png", 513, 387},
			{"stitched_whole-well-region_scale0.5x.png", 256, 193},
			{"stitched_whole-well-region_scale0.25x.png", 128, 96},
		} {
			actual := readStitchingPNG(t, filepath.Join(outputDir, tc.name))
			expected := image.NewRGBA(image.Rect(0, 0, tc.w, tc.h))
			if tc.w == width {
				draw.Draw(expected, expected.Bounds(), sample, image.Point{}, draw.Src)
			} else {
				xdraw.ApproxBiLinear.Scale(expected, expected.Bounds(), sample, sample.Bounds(), xdraw.Over, nil)
			}
			assertStitchingPixels(t, actual, expected, expected.Bounds())
		}
		entries, err := os.ReadDir(outputDir)
		if err != nil || len(entries) != 3 {
			t.Fatalf("拼接输出数量不正确：%d，错误：%v", len(entries), err)
		}
	})

	t.Run("half_scale_only", func(t *testing.T) {
		cfg := gridConfig
		cfg.MultiScales = []float64{0.5}
		manifestPath, _ := slice(t, cfg)
		outputDir := stitch(t, manifestPath)
		actual := readStitchingPNG(t, filepath.Join(outputDir, "stitched_whole-well-region_scale0.5x.png"))
		expected := image.NewRGBA(image.Rect(0, 0, 256, 193))
		xdraw.ApproxBiLinear.Scale(expected, expected.Bounds(), sample, sample.Bounds(), xdraw.Over, nil)
		assertStitchingPixels(t, actual, expected, expected.Bounds())
	})

	t.Run("legacy_manifest", func(t *testing.T) {
		manifestPath, manifest := slice(t, gridConfig)
		for i := range manifest.Tiles {
			manifest.Tiles[i].Scale = 0
		}
		writeStitchingManifest(t, manifestPath, manifest)
		outputDir := stitch(t, manifestPath)
		actual := readStitchingPNG(t, filepath.Join(outputDir, "stitched_whole-well-region.png"))
		assertStitchingPixels(t, actual, sample, sample.Bounds())
	})

	for _, mode := range []EdgeMode{EdgePad, EdgeDiscard} {
		t.Run(string(mode), func(t *testing.T) {
			cfg := TileConfig{Mode: ModeSlidingWindow, TileWidth: 200, TileHeight: 140, EdgeMode: mode, OutputFormat: "png"}
			manifestPath, _ := slice(t, cfg)
			outputDir := stitch(t, manifestPath)
			actual := readStitchingPNG(t, filepath.Join(outputDir, "stitched_whole-well-region.png"))
			valid := sample.Bounds()
			if mode == EdgeDiscard {
				valid = image.Rect(0, 0, 400, 280)
			}
			assertStitchingPixels(t, actual, sample, valid)
		})
	}

	t.Run("partial_roi", func(t *testing.T) {
		valid := image.Rect(60, 40, 350, 270)
		cfg := TileConfig{Mode: ModeManualROI, ROI: valid, OutputFormat: "png"}
		manifestPath, _ := slice(t, cfg)
		outputDir := stitch(t, manifestPath)
		actual := readStitchingPNG(t, filepath.Join(outputDir, "stitched_whole-well-region.png"))
		assertStitchingPixels(t, actual, sample, valid)
	})

	for _, failure := range []string{"missing", "truncated", "undersized", "invalid_coordinates", "inconsistent_dimensions"} {
		t.Run(failure, func(t *testing.T) {
			manifestPath, manifest := slice(t, gridConfig)
			record := &manifest.Tiles[0]
			if failure == "inconsistent_dimensions" {
				record = &manifest.Tiles[len(manifest.Tiles)-1]
			}
			tilePath := filepath.Join(filepath.Dir(manifestPath), record.TileFile)
			switch failure {
			case "missing":
				if err := os.Rename(tilePath, tilePath+".unavailable"); err != nil {
					t.Fatal(err)
				}
			case "truncated":
				data, err := os.ReadFile(tilePath)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(tilePath, data[:len(data)/2], 0644); err != nil {
					t.Fatal(err)
				}
			case "undersized":
				actual := readStitchingPNG(t, tilePath)
				cropped := actual.(interface {
					SubImage(image.Rectangle) image.Image
				}).SubImage(image.Rect(0, 0, record.Width-1, record.Height))
				writeStitchingPNG(t, tilePath, cropped)
			case "invalid_coordinates":
				record.X = -1
				writeStitchingManifest(t, manifestPath, manifest)
			case "inconsistent_dimensions":
				record.OrigWidth++
				writeStitchingManifest(t, manifestPath, manifest)
			}
			outputDir := stitchingTempDir(t)
			var progress ProgressStats
			err := ExecuteStitching(t.Context(), manifestPath, outputDir, &progress)
			if err == nil || progress.Snapshot().ErrorMessage == "" {
				t.Fatal("非法或无法读取的切片必须报告错误")
			}
			if !strings.Contains(err.Error(), record.TileFile) {
				t.Fatalf("错误缺少切片文件路径：%v", err)
			}
			entries, readErr := os.ReadDir(outputDir)
			if readErr != nil || len(entries) != 0 {
				t.Fatalf("失败的拼接不应生成输出：%d，错误：%v", len(entries), readErr)
			}
		})
	}
}

func stitchingTempDir(t *testing.T) string {
	t.Helper()
	root := filepath.Join(".test_output", "stitching")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(root, "case-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

func writeStitchingPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func readStitchingPNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func writeStitchingManifest(t *testing.T, path string, manifest SliceManifest) {
	t.Helper()
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func assertStitchingPixels(t *testing.T, actual, expected image.Image, valid image.Rectangle) {
	t.Helper()
	if actual.Bounds() != expected.Bounds() {
		t.Fatalf("输出尺寸不正确：%v，预期：%v", actual.Bounds(), expected.Bounds())
	}
	for y := expected.Bounds().Min.Y; y < expected.Bounds().Max.Y; y++ {
		for x := expected.Bounds().Min.X; x < expected.Bounds().Max.X; x++ {
			ar, ag, ab, aa := actual.At(x, y).RGBA()
			if !image.Pt(x, y).In(valid) {
				if aa != 0 {
					t.Fatalf("未导出的区域应保留透明：%d,%d", x, y)
				}
				continue
			}
			er, eg, eb, ea := expected.At(x, y).RGBA()
			if ar != er || ag != eg || ab != eb || aa != ea {
				t.Fatalf("像素不一致：%d,%d，实际=%d,%d,%d,%d，预期=%d,%d,%d,%d", x, y, ar, ag, ab, aa, er, eg, eb, ea)
			}
		}
	}
}
