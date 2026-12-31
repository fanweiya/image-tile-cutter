package main

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	nui "github.com/josexy/nuxt-ui-go/ui"
)

func TestShortcutHelpF1Toggles(t *testing.T) {
	app := &CutterApp{
		activeTab:          TabGallery,
		nuConfig:           nui.DefaultApp(),
		navTab:             "gallery",
		selectStates:       make(map[string]*nui.SelectState[string]),
		selectedGalleryIdx: -1,
	}
	tester := ui.NewTester(app.view, 960, 720)

	tester.Key(0, ui.KeyF1)
	if !app.showHelp {
		t.Fatal("F1 未打开快捷键面板")
	}

	tester.Key(0, ui.KeyF1)
	if app.showHelp {
		t.Fatal("F1 未关闭快捷键面板")
	}
}

func TestNormalizeSliderValuesClampsLoadedValues(t *testing.T) {
	app := &CutterApp{
		blankThreshold:     0.1,
		minVariance:        100,
		minLaplacianVar:    1,
		minForegroundRatio: 5,
		jpegQuality:        10,
	}

	app.normalizeSliderValues()

	if app.blankThreshold != 0.5 {
		t.Fatalf("blankThreshold = %v, want 0.5", app.blankThreshold)
	}
	if app.minVariance != 50 {
		t.Fatalf("minVariance = %v, want 50", app.minVariance)
	}
	if app.minLaplacianVar != 5 {
		t.Fatalf("minLaplacianVar = %v, want 5", app.minLaplacianVar)
	}
	if app.minForegroundRatio != 0.9 {
		t.Fatalf("minForegroundRatio = %v, want 0.9", app.minForegroundRatio)
	}
	if app.jpegQuality != 50 {
		t.Fatalf("jpegQuality = %v, want 50", app.jpegQuality)
	}
}

func TestResolveSelectionUsesVisibleShapeOnly(t *testing.T) {
	app := &CutterApp{roiShapeMode: "任意多边形/套索", roiActive: true,
		roiMinX: 10, roiMinY: 10, roiMaxX: 100, roiMaxY: 100,
		polygonPoints: Polygon{{X: 1, Y: 1}, {X: 50, Y: 1}}}
	if _, _, err := app.resolveSelection(); err == nil {
		t.Fatal("套索未满 3 点不应回退到已隐藏的旧矩形")
	}
	app.polygonPoints = append(app.polygonPoints, image.Point{X: 50, Y: 50})
	roi, poly, err := app.resolveSelection()
	if err != nil || len(poly) != 3 || roi.Empty() {
		t.Fatalf("完整套索应提交多边形: roi=%v poly=%v err=%v", roi, poly, err)
	}
	app.roiShapeMode = "矩形框选"
	roi, poly, err = app.resolveSelection()
	if err != nil || poly != nil || roi != image.Rect(10, 10, 100, 100) {
		t.Fatalf("切回矩形应恢复矩形草稿: roi=%v poly=%v err=%v", roi, poly, err)
	}
}

func TestParseConfigRejectsOverlapNotSmallerThanTile(t *testing.T) {
	app := &CutterApp{tileWidthStr: "512", tileHeightStr: "512",
		overlapXStr: "512", overlapYStr: "64", overlapUnitStr: "像素 (px)"}
	if _, err := app.parseConfig(); err == nil {
		t.Fatal("重叠等于切片宽时预览与开始应一致拒绝")
	}
	app.overlapXStr = "64"
	cfg, err := app.parseConfig()
	if err != nil || cfg.OverlapX != 64 {
		t.Fatalf("合法重叠应通过: cfg=%+v err=%v", cfg, err)
	}
}

func TestWriteFileAtomicKeepsValidConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := writeFileAtomic(path, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(path, []byte(`{broken`)); err == nil {
		t.Fatal("无效 JSON 不应写入")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != `{"a":1}` {
		t.Fatalf("正式件应保持上一有效版本: %s %v", data, err)
	}
}

func TestTrayQuitGoesThroughOnBeforeQuit(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "App.Exit(") {
		t.Fatal("托盘退出不得绕过 OnBeforeQuit 的配置保存")
	}
	if !strings.Contains(string(src), "mygo.App.Quit()") || !strings.Contains(string(src), "OnBeforeQuit") {
		t.Fatal("托盘退出应走 App.Quit 并由 OnBeforeQuit 保存配置")
	}
}
