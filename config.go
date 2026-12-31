package main

// 配置持久化（2026-12-31 自 main.go 拆出，逻辑未改）：
// CutterConfigData 的存取、原子写与滑杆值归一。同包拆分，调用方不变。

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

type CutterConfigData struct {
	SliceModeStr        string                       `json:"slice_mode_str,omitempty"`
	TileWidthStr        string                       `json:"tile_width_str,omitempty"`
	TileHeightStr       string                       `json:"tile_height_str,omitempty"`
	OverlapXStr         string                       `json:"overlap_x_str,omitempty"`
	OverlapYStr         string                       `json:"overlap_y_str,omitempty"`
	OverlapUnitStr      string                       `json:"overlap_unit_str,omitempty"`
	ValStepSizeStr      string                       `json:"val_step_size_str,omitempty"`
	GridRowsStr         string                       `json:"grid_rows_str,omitempty"`
	GridColsStr         string                       `json:"grid_cols_str,omitempty"`
	EdgeModeStr         string                       `json:"edge_mode_str,omitempty"`
	FilterBlank         bool                         `json:"filter_blank"`
	BlankThreshold      float64                      `json:"blank_threshold"`
	FilterVariance      bool                         `json:"filter_variance"`
	MinVariance         float64                      `json:"min_variance"`
	FilterLaplacianBlur bool                         `json:"filter_laplacian_blur"`
	MinLaplacianVar     float64                      `json:"min_laplacian_var"`
	FilterForeground    bool                         `json:"filter_foreground"`
	MinForegroundRatio  float64                      `json:"min_foreground_ratio"`
	MultiScale100       bool                         `json:"multi_scale_100"`
	MultiScale50        bool                         `json:"multi_scale_50"`
	MultiScale25        bool                         `json:"multi_scale_25"`
	OutputFormatStr     string                       `json:"output_format_str,omitempty"`
	JpegQuality         float64                      `json:"jpeg_quality"`
	ShowGridOverlay     bool                         `json:"show_grid_overlay"`
	ShowMiniMap         bool                         `json:"show_mini_map"`
	SingleImageOnly     bool                         `json:"single_image_only"`
	InputDir            string                       `json:"input_dir,omitempty"`
	OutputDir           string                       `json:"output_dir,omitempty"`
	SelectionStrokes    map[string][]SelectionStroke `json:"selection_strokes,omitempty"`
	StrokeModeStr       string                       `json:"stroke_mode_str,omitempty"`
	StrokeToolEnabled   bool                         `json:"stroke_tool_enabled"`
}

func getAppConfigPath() string {
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		p := filepath.Join(dir, "config.json")
		return p
	}
	appData := os.Getenv("APPDATA")
	if appData != "" {
		d := filepath.Join(appData, "ImageTileCutter")
		_ = os.MkdirAll(d, 0755)
		return filepath.Join(d, "config.json")
	}
	return "config.json"
}

func (app *CutterApp) saveConfig() {
	data := CutterConfigData{
		SliceModeStr:        app.sliceModeStr,
		TileWidthStr:        app.tileWidthStr,
		TileHeightStr:       app.tileHeightStr,
		OverlapXStr:         app.overlapXStr,
		OverlapYStr:         app.overlapYStr,
		OverlapUnitStr:      app.overlapUnitStr,
		ValStepSizeStr:      app.valStepSizeStr,
		GridRowsStr:         app.gridRowsStr,
		GridColsStr:         app.gridColsStr,
		EdgeModeStr:         app.edgeModeStr,
		FilterBlank:         app.filterBlank,
		BlankThreshold:      app.blankThreshold,
		FilterVariance:      app.filterVariance,
		MinVariance:         app.minVariance,
		FilterLaplacianBlur: app.filterLaplacianBlur,
		MinLaplacianVar:     app.minLaplacianVar,
		FilterForeground:    app.filterForeground,
		MinForegroundRatio:  app.minForegroundRatio,
		MultiScale100:       app.multiScale100,
		MultiScale50:        app.multiScale50,
		MultiScale25:        app.multiScale25,
		OutputFormatStr:     app.outputFormatStr,
		JpegQuality:         app.jpegQuality,
		ShowGridOverlay:     app.showGridOverlay,
		ShowMiniMap:         app.showMiniMap,
		SingleImageOnly:     app.singleImageOnly,
		InputDir:            app.inputDir,
		OutputDir:           app.outputDir,
		SelectionStrokes:    app.selectionStrokes,
		StrokeModeStr:       app.strokeMode,
		StrokeToolEnabled:   app.strokeToolEnabled,
	}
	bytes, err := json.MarshalIndent(data, "", "  ")
	if err == nil {
		_ = writeFileAtomic(getAppConfigPath(), bytes)
	}
}

// writeFileAtomic 同目录写唯一临时件、同步后改名替换，截断或中断不损坏正式件。
func writeFileAtomic(path string, data []byte) error {
	if !json.Valid(data) {
		return fmt.Errorf("拒绝写入无效 JSON: %s", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// normalizeSliderValues 在配置参与图片载入与预览前，按界面滑块范围统一夹取。
func (app *CutterApp) normalizeSliderValues() {
	app.blankThreshold = math.Max(0.5, math.Min(1.0, app.blankThreshold))
	app.minVariance = math.Max(1.0, math.Min(50.0, app.minVariance))
	app.minLaplacianVar = math.Max(5.0, math.Min(150.0, app.minLaplacianVar))
	app.minForegroundRatio = math.Max(0.05, math.Min(0.90, app.minForegroundRatio))
	app.jpegQuality = math.Max(50.0, math.Min(100.0, app.jpegQuality))
}

func (app *CutterApp) loadConfig() {
	bytes, err := os.ReadFile(getAppConfigPath())
	if err != nil {
		return
	}
	var data CutterConfigData
	if err := json.Unmarshal(bytes, &data); err != nil {
		// 损坏配置保留证据并移开，避免退出时被当前值静默覆盖。
		_ = os.Rename(getAppConfigPath(), getAppConfigPath()+".corrupt")
		return
	}
	if data.SliceModeStr != "" {
		app.sliceModeStr = data.SliceModeStr
	}
	if data.TileWidthStr != "" {
		app.tileWidthStr = data.TileWidthStr
	}
	if data.TileHeightStr != "" {
		app.tileHeightStr = data.TileHeightStr
	}
	if data.OverlapXStr != "" {
		app.overlapXStr = data.OverlapXStr
	}
	if data.OverlapYStr != "" {
		app.overlapYStr = data.OverlapYStr
	}
	if data.OverlapUnitStr != "" {
		app.overlapUnitStr = data.OverlapUnitStr
	}
	if data.ValStepSizeStr != "" {
		app.valStepSizeStr = data.ValStepSizeStr
	}
	if data.GridRowsStr != "" {
		app.gridRowsStr = data.GridRowsStr
	}
	if data.GridColsStr != "" {
		app.gridColsStr = data.GridColsStr
	}
	if data.EdgeModeStr != "" {
		app.edgeModeStr = data.EdgeModeStr
	}
	app.filterBlank = data.FilterBlank
	if data.BlankThreshold > 0 {
		app.blankThreshold = data.BlankThreshold
	}
	app.filterVariance = data.FilterVariance
	if data.MinVariance > 0 {
		app.minVariance = data.MinVariance
	}
	app.filterLaplacianBlur = data.FilterLaplacianBlur
	if data.MinLaplacianVar > 0 {
		app.minLaplacianVar = data.MinLaplacianVar
	}
	app.filterForeground = data.FilterForeground
	if data.MinForegroundRatio > 0 {
		app.minForegroundRatio = data.MinForegroundRatio
	}
	app.multiScale100 = data.MultiScale100
	app.multiScale50 = data.MultiScale50
	app.multiScale25 = data.MultiScale25
	if data.OutputFormatStr != "" {
		app.outputFormatStr = data.OutputFormatStr
	}
	if data.JpegQuality > 0 {
		app.jpegQuality = data.JpegQuality
	}
	app.showGridOverlay = data.ShowGridOverlay
	app.showMiniMap = data.ShowMiniMap
	app.singleImageOnly = data.SingleImageOnly
	if len(data.SelectionStrokes) > 0 {
		app.selectionStrokes = data.SelectionStrokes
	}
	if data.StrokeModeStr != "" {
		app.strokeMode = data.StrokeModeStr
	}
	app.strokeToolEnabled = data.StrokeToolEnabled
	app.normalizeSliderValues()
	if data.InputDir != "" {
		if fi, err := os.Stat(data.InputDir); err == nil && fi.IsDir() {
			app.loadDirectory(data.InputDir)
		}
	}
	if data.OutputDir != "" {
		app.outputDir = data.OutputDir
	}
}
