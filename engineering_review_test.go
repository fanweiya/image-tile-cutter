package main

import (
	"encoding/json"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEngineeringSubimageMetrics(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "whole-well-bf.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	original, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	rgba := image.NewRGBA(original.Bounds())
	draw.Draw(rgba, rgba.Bounds(), original, original.Bounds().Min, draw.Src)
	region := image.Rect(317, 241, 829, 625)
	subimage := rgba.SubImage(region)
	copyImage := image.NewRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
	draw.Draw(copyImage, copyImage.Bounds(), subimage, region.Min, draw.Src)
	want := computeTileMetrics(copyImage, copyImage.Bounds(), TileConfig{})
	got := computeTileMetrics(subimage, subimage.Bounds(), TileConfig{})
	t.Logf("subimage mean=%g standard_deviation=%g; normalized mean=%g standard_deviation=%g", got.MeanLum, got.Variance, want.MeanLum, want.Variance)
	if math.Abs(got.MeanLum-want.MeanLum) > 1e-10 || math.Abs(got.Variance-want.Variance) > 1e-10 || got.LaplacianVar != want.LaplacianVar || got.ForegroundRatio != want.ForegroundRatio {
		t.Fatal("同一真实图像区域的质量指标随图像原点变化")
	}
}

func TestEngineeringDuplicateSourceNames(t *testing.T) {
	input, output := stitchingTempDir(t), stitchingTempDir(t)
	data, err := os.ReadFile(filepath.Join("testdata", "whole-well-bf.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sample.jpg", "sample.jpeg"} {
		if err := os.WriteFile(filepath.Join(input, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	config := TileConfig{Mode: ModeGrid, GridRows: 1, GridCols: 1, MultiScales: []float64{0.01}, OutputFormat: "png"}
	var progress ProgressStats
	err = ExecuteBatchSlicing(t.Context(), input, output, config, &progress)
	if err != nil {
		if !strings.Contains(err.Error(), "sample.jpg") || !strings.Contains(err.Error(), "sample.jpeg") {
			t.Fatalf("未报告两个冲突的源文件：%v", err)
		}
		return
	}
	manifestData, err := os.ReadFile(filepath.Join(output, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest SliceManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatal(err)
	}
	paths := make(map[string]bool)
	for _, tile := range manifest.Tiles {
		paths[tile.TileFile] = true
	}
	t.Fatalf("同名真实输入未被拒绝：manifest_records=%d unique_files=%d", len(manifest.Tiles), len(paths))
}

func TestEngineeringInvalidBatchConfiguration(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*TileConfig)
	}{
		{"mode", func(c *TileConfig) { c.Mode = "invalid" }},
		{"grid", func(c *TileConfig) { c.GridRows = 0 }},
		{"format", func(c *TileConfig) { c.OutputFormat = "webp" }},
		{"nan_scale", func(c *TileConfig) { c.MultiScales = []float64{math.NaN()} }},
		{"scale_collision", func(c *TileConfig) { c.MultiScales = []float64{0.501, 0.504} }},
		{"nan_threshold", func(c *TileConfig) { c.FilterVariance, c.MinVariance = true, math.NaN() }},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := TileConfig{Mode: ModeGrid, GridRows: 1, GridCols: 1, OutputFormat: "png"}
			test.change(&config)
			output := filepath.Join(stitchingTempDir(t), "not-created")
			var progress ProgressStats
			if err := ExecuteBatchSlicing(t.Context(), "testdata", output, config, &progress); err == nil {
				t.Fatal("参数错误未在批处理入口拒绝")
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("参数错误时创建了输出目录：%v", err)
			}
		})
	}
}

var engineeringFiltered bool

func TestEngineeringConcurrentProgressSnapshots(t *testing.T) {
	output := stitchingTempDir(t)
	config := TileConfig{Mode: ModeGrid, GridRows: 3, GridCols: 4, MultiScales: []float64{0.1}, OutputFormat: "png"}
	var progress ProgressStats
	done := make(chan error, 1)
	go func() { done <- ExecuteBatchSlicing(t.Context(), "testdata", output, config, &progress) }()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			state := progress.Snapshot()
			if state.IsRunning || state.ProcessedFiles != 1 || state.TotalTiles != 12 {
				t.Fatalf("任务结束的进度状态无效：%+v", state)
			}
			return
		case <-ticker.C:
			state := progress.Snapshot()
			if state.TotalTiles < 0 || state.ProcessedFiles < 0 {
				t.Fatalf("进度计数无效：%+v", state)
			}
		}
	}
}

func BenchmarkEngineeringDisabledQualityGate(b *testing.B) {
	f, err := os.Open(filepath.Join("testdata", "whole-well-bf.jpg"))
	if err != nil {
		b.Fatal(err)
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		b.Fatal(err)
	}
	region := image.Rect(317, 241, 829, 625)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		engineeringFiltered = isBlankOrUniform(img, region, TileConfig{})
	}
}
