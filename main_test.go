package main

import (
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
