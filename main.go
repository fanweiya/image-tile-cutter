package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/josexy/nuxt-ui-go/icons/lucide"
	nui "github.com/josexy/nuxt-ui-go/ui"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

//go:embed icon.png
var appIconPNG []byte

const appVersion = "0.2.11"

// Tab identifiers
const (
	TabBatchSlice = 0
	TabManualROI  = 1
	TabStitching  = 2
	TabGallery    = 3
)

// CutterApp represents the GUI state of ImageTileCutter.
type CutterApp struct {
	win      *mygo.Window
	tray     *mygo.Tray
	quitting bool

	// Active navigation tab
	activeTab int

	// Directory paths
	inputDir     string
	outputDir    string
	manifestPath string

	// Image files state
	imageFiles     []string
	currentFileIdx int
	currentImage   image.Image
	previewBitmap  *ui.Bitmap

	// Gigapixel image async loading and preview pyramid proxy
	origWidth      int
	origHeight     int
	basePreview    *image.RGBA
	isLoadingImage bool
	loadSeq        uint64

	// Batch slicing configuration
	sliceModeStr        string
	tileWidthStr        string
	tileHeightStr       string
	overlapXStr         string
	overlapYStr         string
	overlapUnitStr      string
	valStepSizeStr      string
	onlyInROI           bool
	selectionStrokes    map[string][]SelectionStroke // 键为图片文件名，值为按录入顺序叠加的框选笔迹
	strokeMode          string                       // "保留框内" 或 "排除框内"
	strokeToolEnabled   bool                         // 启用框选工具后，左键拖拽画框批量保留/排除；关闭时左键拖拽平移画布
	strokeDragging      bool
	strokeStartX        float32
	strokeStartY        float32
	strokeCurX          float32
	strokeCurY          float32
	gridRowsStr         string
	gridColsStr         string
	edgeModeStr         string
	filterBlank         bool
	blankThreshold      float64
	filterVariance      bool
	minVariance         float64
	filterLaplacianBlur bool
	minLaplacianVar     float64
	filterForeground    bool
	minForegroundRatio  float64
	multiScale100       bool
	multiScale50        bool
	multiScale25        bool
	showHeatmap         bool
	heatmapMetric       string
	hoveredTileInfo     string
	showMiniMap         bool
	singleImageOnly     bool
	outputFormatStr     string
	jpegQuality         float64
	previewWidth        int
	previewHeight       int

	// Manual & Polygon ROI cropping state
	roiShapeMode  string // "矩形框选" 或 "任意多边形/套索"
	polygonPoints Polygon
	roiActive     bool
	roiMinX       int
	roiMinY       int
	roiMaxX       int
	roiMaxY       int
	roiXStr       string
	roiYStr       string
	roiWStr       string
	roiHStr       string
	isDragging    bool
	dragStartX    float32
	dragStartY    float32

	// Viewport & zoom state
	canvasScroll      ui.ScrollState
	sidebarScroll     ui.ScrollState
	zoomScale         float64
	zoomStr           string
	showGridOverlay   bool
	placeholderBitmap *ui.Bitmap
	miniMapBitmap     *ui.Bitmap
	sidebarVisible    bool

	// Tile gallery previewer state
	galleryFiles       []string
	galleryBitmaps     map[string]galleryCacheEntry
	selectedGalleryIdx int
	galleryLoadedDir   string

	// Background worker & progress state
	mu            sync.Mutex
	cancelFunc    context.CancelFunc
	progress      ProgressStats
	statusMessage string
	errorMessage  string

	// Image loading progress (V4): cancellable background load with percent.
	loadProgress int32
	loadCancel   context.CancelFunc

	// Canvas navigation state (V2 anchor zoom, V3 space-drag pan, V6 F1 help).
	spacePan bool
	panning  bool
	panLastX float32
	panLastY float32
	showHelp bool
	dpiScale float64

	// NuxtUI 主题与组件状态，跨窗口重建保留。
	nuConfig     nui.AppConfig
	navTab       string
	selectStates map[string]*nui.SelectState[string]
}

func (app *CutterApp) selectState(id string) *nui.SelectState[string] {
	if state, ok := app.selectStates[id]; ok {
		return state
	}
	state := &nui.SelectState[string]{}
	app.selectStates[id] = state
	return state
}

func (app *CutterApp) initSelectOptions() {
	app.selectState("sliceMode").SetOptions([]nui.Option[string]{
		{Value: "滑动窗口切分", Label: "滑动窗口切分"},
		{Value: "等分网格切分", Label: "等分网格切分"},
	})
	app.selectState("stepSize").SetOptions([]nui.Option[string]{
		{Value: "1", Label: "1"}, {Value: "8", Label: "8"}, {Value: "16", Label: "16"},
		{Value: "32", Label: "32"}, {Value: "64", Label: "64"}, {Value: "128", Label: "128"},
	})
	app.selectState("overlapUnit").SetOptions([]nui.Option[string]{
		{Value: "像素 (px)", Label: "像素 (px)"}, {Value: "百分比 (%)", Label: "百分比 (%)"},
	})
	app.selectState("edgeMode").SetOptions([]nui.Option[string]{
		{Value: "回溯对齐 (保持尺寸)", Label: "回溯对齐 (保持尺寸)"},
		{Value: "填充补全 (固定尺寸)", Label: "填充补全 (固定尺寸)"},
		{Value: "丢弃边缘 (忽略余量)", Label: "丢弃边缘 (忽略余量)"},
		{Value: "保留实际 (不规则尺寸)", Label: "保留实际 (不规则尺寸)"},
	})
	app.selectState("outputFormat").SetOptions([]nui.Option[string]{
		{Value: "PNG", Label: "PNG"}, {Value: "JPG", Label: "JPG"},
	})
	app.selectState("manualOutputFormat").SetOptions([]nui.Option[string]{
		{Value: "PNG", Label: "PNG"}, {Value: "JPG", Label: "JPG"},
	})
	app.selectState("strokeMode").SetOptions([]nui.Option[string]{
		{Value: "保留框内", Label: "保留框内"}, {Value: "排除框内", Label: "排除框内"},
	})
	app.selectState("roiShape").SetOptions([]nui.Option[string]{
		{Value: "矩形框选", Label: "矩形框选"}, {Value: "任意多边形/套索", Label: "任意多边形/套索"},
	})
	app.selectState("manualRoiShape").SetOptions([]nui.Option[string]{
		{Value: "矩形框选", Label: "矩形框选"}, {Value: "任意多边形/套索", Label: "任意多边形/套索"},
	})
}

func (app *CutterApp) setActiveTab(tab int) {
	app.activeTab = tab
	switch tab {
	case TabBatchSlice:
		app.navTab = "batch"
	case TabManualROI:
		app.navTab = "roi"
	case TabStitching:
		app.navTab = "stitch"
	case TabGallery:
		app.navTab = "gallery"
	}
	app.hoveredTileInfo = ""
	if tab == TabGallery {
		app.refreshGallery()
	} else {
		app.refreshPreview()
	}
}

func (app *CutterApp) buildTrayMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label:    "ImageTileCutter v" + appVersion,
			Disabled: true,
		},
		mygo.Separator(),
		{
			Label: "显示主窗口",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				app.win.Show()
				app.win.Focus()
			},
		},
		{
			Label: "隐藏主窗口",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				app.win.Hide()
			},
		},
		mygo.Separator(),
		{
			Label: "选择原图目录...",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				app.win.Show()
				app.win.Focus()
				app.selectInputDir()
			},
		},
		{
			Label: "选择输出目录...",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				app.win.Show()
				app.win.Focus()
				app.selectOutputDir()
			},
		},
		mygo.Separator(),
		{
			Label: "检查更新...",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				updater.CheckForUpdates()
			},
		},
		mygo.Separator(),
		{
			Label: "退出 ImageTileCutter",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				app.quitting = true
				if app.tray != nil {
					app.tray.Destroy()
				}
				mygo.App.Quit()
			},
		},
	})
}

func (app *CutterApp) setupTray() {
	t, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "image-tile-cutter-tray",
		Icon:    appIconPNG,
		ToolTip: "ImageTileCutter v" + appVersion + " · 大图切片与交互裁剪工具",
		Menu:    app.buildTrayMenu(),
	})
	if err != nil {
		panic(err)
	}
	app.tray = t
}

func (app *CutterApp) selectInputDir() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择大图所在文件夹",
		Directory: true,
	})
	if err != nil {
		panic(err)
	}
	if len(paths) == 0 {
		return
	}
	app.loadDirectory(paths[0])
}

func (app *CutterApp) selectOutputDir() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择切片输出保存文件夹",
		Directory: true,
	})
	if err != nil {
		panic(err)
	}
	if len(paths) == 0 {
		return
	}
	app.outputDir = paths[0]
}

func (app *CutterApp) refreshGallery() {
	if app.outputDir == "" {
		return
	}
	var files []string
	validExts := map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true}

	_ = filepath.Walk(app.outputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if validExts[ext] {
			files = append(files, path)
		}
		if len(files) >= 500 {
			return filepath.SkipDir
		}
		return nil
	})

	app.galleryFiles = files
	app.galleryLoadedDir = app.outputDir
	app.galleryBitmaps = make(map[string]galleryCacheEntry)
	if app.selectedGalleryIdx >= len(files) {
		app.selectedGalleryIdx = 0
	}
	if app.win != nil {
		app.win.Invalidate()
	}
}

func middleTruncate(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	half := (maxLen - 3) / 2
	return string(runes[:half]) + "..." + string(runes[len(runes)-half:])
}

func (app *CutterApp) deleteCurrentGalleryTile() {
	if len(app.galleryFiles) == 0 || app.selectedGalleryIdx >= len(app.galleryFiles) {
		return
	}
	targetPath := app.galleryFiles[app.selectedGalleryIdx]
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Title:   "确认删除切片废片",
		Message: fmt.Sprintf("确定要将切片文件 %s 移至系统回收站吗？（可在回收站中还原）", filepath.Base(targetPath)),
		Buttons: []string{"确认删除", "取消"},
		Type:    mygo.MessageWarning,
	})
	if err != nil || res.Button != 0 {
		return
	}
	if err := moveToRecycleBin(targetPath); err != nil {
		app.statusMessage = fmt.Sprintf("移至回收站失败: %s (%v)", filepath.Base(targetPath), err)
		if app.win != nil {
			app.win.Invalidate()
		}
		return
	}
	app.galleryFiles = append(app.galleryFiles[:app.selectedGalleryIdx], app.galleryFiles[app.selectedGalleryIdx+1:]...)
	if app.selectedGalleryIdx >= len(app.galleryFiles) && len(app.galleryFiles) > 0 {
		app.selectedGalleryIdx = len(app.galleryFiles) - 1
	}
	app.statusMessage = fmt.Sprintf("已删除切片废片: %s", filepath.Base(targetPath))
	if app.win != nil {
		app.win.Invalidate()
	}
}

func (app *CutterApp) selectManifestFile() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: "选择 manifest.json 元数据清单文件",
		Filters: []mygo.FileFilter{
			{Name: "Manifest JSON", Extensions: []string{"json"}},
		},
	})
	if err != nil {
		panic(err)
	}
	if len(paths) == 0 {
		return
	}
	app.manifestPath = paths[0]
}

func (app *CutterApp) loadDirectory(dirPath string) {
	app.inputDir = dirPath
	if app.outputDir == "" {
		app.outputDir = filepath.Join(dirPath, "tiles_output")
	}

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		app.statusMessage = fmt.Sprintf("读取目录失败: %v", err)
		return
	}

	validExts := map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true,
		".tif": true, ".tiff": true, ".bmp": true, ".webp": true,
	}

	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if validExts[ext] {
			files = append(files, filepath.Join(dirPath, entry.Name()))
		}
	}

	app.imageFiles = files
	app.currentFileIdx = 0
	if len(files) > 0 {
		app.loadImage(files[0])
		app.statusMessage = fmt.Sprintf("已加载目录，发现 %d 张待处理大图", len(files))
	} else {
		app.currentImage = nil
		app.previewBitmap = nil
		app.statusMessage = "当前目录下未发现支持的图片格式"
	}
}

func (app *CutterApp) loadImage(path string) {
	// 切换图片时清空选区：矩形 ROI 与多边形顶点都是原图像素坐标，
	// 留着会把上一张图的选区错套到新图上。
	app.roiActive = false
	app.polygonPoints = nil

	// Fast decode header in < 1ms to retrieve dimensions immediately
	f, err := os.Open(longPath(path))
	if err != nil {
		app.statusMessage = fmt.Sprintf("打开图片失败: %v", err)
		return
	}
	cfg, _, err := image.DecodeConfig(f)
	f.Close()
	if err != nil {
		app.statusMessage = fmt.Sprintf("读取图片头信息失败: %v", err)
		return
	}

	app.origWidth = cfg.Width
	app.origHeight = cfg.Height
	app.isLoadingImage = true
	app.statusMessage = fmt.Sprintf("正在后台异步载入高分辨率大图 (%d x %d 像素)...", cfg.Width, cfg.Height)

	// Adapt zoom scale immediately based on original dimensions
	if app.zoomStr == "自适应窗口" || app.zoomStr == "" {
		app.setZoom("自适应窗口")
	}

	if app.win != nil {
		app.win.Invalidate()
	}

	if app.loadCancel != nil {
		app.loadCancel()
		app.loadCancel = nil
	}
	atomic.StoreInt32(&app.loadProgress, 0)
	ctx, cancel := context.WithCancel(context.Background())
	app.loadCancel = cancel

	seq := atomic.AddUint64(&app.loadSeq, 1)

	go func(currentSeq uint64, imgPath string, origW, origH int) {
		defer cancel()

		raw, err := readFileWithProgress(ctx, imgPath, func(pct int) {
			atomic.StoreInt32(&app.loadProgress, int32(pct*55/100))
			if app.win != nil {
				app.win.Invalidate()
			}
		})
		if err != nil {
			if ctx.Err() == nil {
				app.reportLoadError(currentSeq, fmt.Sprintf("读取图像数据失败: %v", err))
			}
			return
		}

		atomic.StoreInt32(&app.loadProgress, 60)
		if app.win != nil {
			app.win.Invalidate()
		}

		decoded, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			app.reportLoadError(currentSeq, fmt.Sprintf("解码图像失败: %v", err))
			return
		}

		atomic.StoreInt32(&app.loadProgress, 88)

		if atomic.LoadUint64(&app.loadSeq) != currentSeq {
			return
		}

		// Build downsampled base preview proxy (max dimension 2048px)
		maxDim := 2048
		targetW := maxDim
		targetH := maxDim
		if origW >= origH {
			targetH = int(float64(origH) * float64(maxDim) / float64(origW))
			if targetH <= 0 {
				targetH = 1
			}
		} else {
			targetW = int(float64(origW) * float64(maxDim) / float64(origH))
			if targetW <= 0 {
				targetW = 1
			}
		}

		base := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
		xdraw.ApproxBiLinear.Scale(base, base.Bounds(), decoded, decoded.Bounds(), xdraw.Over, nil)

		if atomic.LoadUint64(&app.loadSeq) != currentSeq {
			return
		}

		if app.win != nil {
			app.win.Update(func() {
				if atomic.LoadUint64(&app.loadSeq) != currentSeq {
					return
				}
				app.currentImage = decoded
				app.basePreview = base
				app.isLoadingImage = false
				app.loadCancel = nil
				atomic.StoreInt32(&app.loadProgress, 100)
				app.statusMessage = fmt.Sprintf("已成功载入图像: %s (%d x %d 像素)", filepath.Base(imgPath), origW, origH)

				if app.zoomStr == "自适应窗口" || app.zoomStr == "" {
					app.setZoom("自适应窗口")
				} else {
					app.refreshPreview()
				}
			})
		}
	}(seq, path, cfg.Width, cfg.Height)
}

// readFileWithProgress reads path in chunks so that a huge image load can be
// cancelled and reported as a percentage while it runs.
func readFileWithProgress(ctx context.Context, path string, onProgress func(int)) ([]byte, error) {
	f, err := os.Open(longPath(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var total int64
	if st, statErr := f.Stat(); statErr == nil {
		total = st.Size()
	}
	var buf bytes.Buffer
	if total > 0 && total < 1<<31 {
		buf.Grow(int(total))
	}
	chunk := make([]byte, 4<<20)
	var read int64
	for {
		n, readErr := f.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			read += int64(n)
			if total > 0 {
				onProgress(int(read * 100 / total))
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
	}
	onProgress(100)
	return buf.Bytes(), nil
}

// reportLoadError shows a load failure in the status bar, unless a newer load
// has started meanwhile.
func (app *CutterApp) reportLoadError(seq uint64, msg string) {
	if app.win == nil {
		return
	}
	app.win.Update(func() {
		if atomic.LoadUint64(&app.loadSeq) != seq {
			return
		}
		app.isLoadingImage = false
		app.loadCancel = nil
		app.statusMessage = msg
		app.errorMessage = msg
	})
}

// cancelLoading stops the background image load in flight, so that a huge
// input no longer locks the window.
func (app *CutterApp) cancelLoading() {
	if app.loadCancel != nil {
		app.loadCancel()
		app.loadCancel = nil
	}
	atomic.AddUint64(&app.loadSeq, 1)
	atomic.StoreInt32(&app.loadProgress, 0)
	app.isLoadingImage = false
	app.currentImage = nil
	app.basePreview = nil
	app.previewBitmap = nil
	app.statusMessage = "已取消加载，可重新选择图片"
	if app.win != nil {
		app.win.Invalidate()
	}
}

func (app *CutterApp) nextImage() {
	if len(app.imageFiles) == 0 {
		return
	}
	app.currentFileIdx = (app.currentFileIdx + 1) % len(app.imageFiles)
	app.loadImage(app.imageFiles[app.currentFileIdx])
}

func (app *CutterApp) prevImage() {
	if len(app.imageFiles) == 0 {
		return
	}
	app.currentFileIdx = (app.currentFileIdx - 1 + len(app.imageFiles)) % len(app.imageFiles)
	app.loadImage(app.imageFiles[app.currentFileIdx])
}

func (app *CutterApp) getStepSize() int {
	step, err := strconv.Atoi(app.valStepSizeStr)
	if err != nil || step <= 0 {
		return 16
	}
	return step
}

func (app *CutterApp) adjustIntStr(str *string, delta int, minVal int, maxVal int) {
	v, _ := strconv.Atoi(*str)
	v += delta
	if v < minVal {
		v = minVal
	}
	if maxVal > minVal && v > maxVal {
		v = maxVal
	}
	*str = strconv.Itoa(v)
	app.refreshPreview()
}

func (app *CutterApp) parseConfig() (TileConfig, error) {
	tw, _ := strconv.Atoi(app.tileWidthStr)
	if tw <= 0 {
		tw = 512
	}
	th, _ := strconv.Atoi(app.tileHeightStr)
	if th <= 0 {
		th = 512
	}
	ox, _ := strconv.Atoi(app.overlapXStr)
	oy, _ := strconv.Atoi(app.overlapYStr)

	if app.overlapUnitStr == "百分比 (%)" {
		if ox < 0 {
			ox = 0
		}
		if ox > 95 {
			ox = 95
		}
		if oy < 0 {
			oy = 0
		}
		if oy > 95 {
			oy = 95
		}
		ox = int(math.Round(float64(tw) * float64(ox) / 100.0))
		oy = int(math.Round(float64(th) * float64(oy) / 100.0))
	}

	rows, _ := strconv.Atoi(app.gridRowsStr)
	if rows <= 0 {
		rows = 4
	}
	cols, _ := strconv.Atoi(app.gridColsStr)
	if cols <= 0 {
		cols = 4
	}

	// 手动选区页的批量入口语义是「按选区裁切所有图片」，必须优先于切图模式下拉框；
	// 否则默认的「等分网格切分」会让 ModeManualROI 永远走不到，选区被静默绕过。
	mode := ModeSlidingWindow
	if app.activeTab == TabManualROI {
		mode = ModeManualROI
	} else if app.sliceModeStr == "等分网格切分" {
		mode = ModeGrid
	}

	edge := EdgeShiftBack
	switch app.edgeModeStr {
	case "填充补全 (固定尺寸)":
		edge = EdgePad
	case "丢弃边缘 (忽略余量)":
		edge = EdgeDiscard
	case "保留实际 (不规则尺寸)":
		edge = EdgeKeep
	default:
		edge = EdgeShiftBack
	}

	roi, poly, selErr := app.resolveSelection()
	usePoly := poly != nil

	outFmt := strings.ToLower(app.outputFormatStr)
	if outFmt != "jpg" && outFmt != "jpeg" {
		outFmt = "png"
	}

	var multiScales []float64
	if app.multiScale100 {
		multiScales = append(multiScales, 1.0)
	}
	if app.multiScale50 {
		multiScales = append(multiScales, 0.5)
	}
	if app.multiScale25 {
		multiScales = append(multiScales, 0.25)
	}
	if len(multiScales) == 0 {
		multiScales = []float64{1.0}
	}

	cfg := TileConfig{
		Mode:                mode,
		TileWidth:           tw,
		TileHeight:          th,
		OverlapX:            ox,
		OverlapY:            oy,
		GridRows:            rows,
		GridCols:            cols,
		EdgeMode:            edge,
		FilterBlank:         app.filterBlank,
		BlankThreshold:      app.blankThreshold,
		FilterVariance:      app.filterVariance,
		MinVariance:         app.minVariance,
		FilterLaplacianBlur: app.filterLaplacianBlur,
		MinLaplacianVar:     app.minLaplacianVar,
		FilterForeground:    app.filterForeground,
		MinForegroundRatio:  app.minForegroundRatio,
		ROI:                 roi,
		OnlyInROI:           app.onlyInROI,
		UsePolygonROI:       usePoly,
		PolygonROI:          poly,
		StrokesByFile:       app.selectionStrokes,
		OutputFormat:        outFmt,
		JpegQuality:         int(app.jpegQuality),
		MultiScales:         multiScales,
	}
	// 选区参与本次任务时（手动选区页或仅选区内切分），未完成的当前形态直接报错，
	// 不回退到已隐藏的旧矩形；预览忽略错误仍可绘制，预估与开始会拦下。
	if selErr != nil && (app.activeTab == TabManualROI || app.onlyInROI) {
		return cfg, selErr
	}
	if ox < 0 || oy < 0 || ox >= tw || oy >= th {
		return cfg, fmt.Errorf("重叠必须小于切片尺寸：横向 %d/%d px，纵向 %d/%d px", ox, tw, oy, th)
	}
	return cfg, nil
}

// resolveSelection 只提交屏幕上当前选中的形态：套索未满 3 点视为未完成，
// 不使用已隐藏的旧矩形；两种草稿都保留，切回矩形可继续编辑。
func (app *CutterApp) resolveSelection() (image.Rectangle, Polygon, error) {
	if app.roiShapeMode == "任意多边形/套索" {
		if app.polygonPoints.Empty() {
			return image.Rectangle{}, nil, fmt.Errorf("套索选区未完成：至少需要 3 个顶点（当前 %d 个）", len(app.polygonPoints))
		}
		poly := append(Polygon(nil), app.polygonPoints...)
		return polygonBounds(poly), poly, nil
	}
	if !app.roiActive {
		return image.Rectangle{}, nil, fmt.Errorf("请先在视图中拖拽框选裁切选区")
	}
	return image.Rect(app.roiMinX, app.roiMinY, app.roiMaxX, app.roiMaxY), nil, nil
}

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

func interpolateHeatmapColor(t float64) color.RGBA {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	if t <= 0.33 {
		u := t / 0.33
		return color.RGBA{
			R: uint8(30 + u*(-30)),
			G: uint8(90 + u*(120)),
			B: uint8(240 + u*(-10)),
			A: 255,
		}
	} else if t <= 0.66 {
		u := (t - 0.33) / 0.33
		return color.RGBA{
			R: uint8(0 + u*(120)),
			G: uint8(210 + u*(10)),
			B: uint8(230 + u*(-180)),
			A: 255,
		}
	} else {
		u := (t - 0.66) / 0.34
		if u > 1.0 {
			u = 1.0
		}
		return color.RGBA{
			R: uint8(120 + u*(125)),
			G: uint8(220 + u*(-180)),
			B: uint8(50 + u*(-10)),
			A: 255,
		}
	}
}

func drawLine(dst *image.RGBA, x0, y0, x1, y1 int, col color.RGBA, thickness int) {
	dx := int(math.Abs(float64(x1 - x0)))
	dy := int(math.Abs(float64(y1 - y0)))
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	errVal := dx - dy

	b := dst.Bounds()
	for {
		for ty := -thickness / 2; ty <= thickness/2; ty++ {
			for tx := -thickness / 2; tx <= thickness/2; tx++ {
				px, py := x0+tx, y0+ty
				if px >= b.Min.X && px < b.Max.X && py >= b.Min.Y && py < b.Max.Y {
					dst.SetRGBA(px, py, col)
				}
			}
		}
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * errVal
		if e2 > -dy {
			errVal -= dy
			x0 += sx
		}
		if e2 < dx {
			errVal += dx
			y0 += sy
		}
	}
}

// drawRectOutline 按坐标自动取向绘制矩形四边框线，绘制范围由 drawLine 负责裁剪。
func drawRectOutline(dst *image.RGBA, x1, y1, x2, y2 int, col color.RGBA, thickness int) {
	if x2 < x1 {
		x1, x2 = x2, x1
	}
	if y2 < y1 {
		y1, y2 = y2, y1
	}
	drawLine(dst, x1, y1, x2, y1, col, thickness)
	drawLine(dst, x1, y2, x2, y2, col, thickness)
	drawLine(dst, x1, y1, x1, y2, col, thickness)
	drawLine(dst, x2, y1, x2, y2, col, thickness)
}

func (app *CutterApp) refreshPreview() {
	if app.basePreview == nil {
		app.previewBitmap = nil
		if app.win != nil {
			app.win.Invalidate()
		}
		return
	}

	origW := app.origWidth
	origH := app.origHeight
	if origW <= 0 || origH <= 0 {
		return
	}

	scale := app.zoomScale
	if scale <= 0.0001 {
		scale = 0.05
	}

	dstW := int(float64(origW) * scale)
	dstH := int(float64(origH) * scale)
	if dstW <= 0 {
		dstW = 1
	}
	if dstH <= 0 {
		dstH = 1
	}

	const maxViewportDim = 4096
	if dstW > maxViewportDim {
		dstW = maxViewportDim
	}
	if dstH > maxViewportDim {
		dstH = maxViewportDim
	}

	app.previewWidth = dstW
	app.previewHeight = dstH

	previewImg := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	// Fast scaling from basePreview proxy or high-resolution full decoded image
	if app.currentImage != nil && (scale > 0.3 || dstW > 2048 || dstH > 2048) {
		xdraw.NearestNeighbor.Scale(previewImg, previewImg.Bounds(), app.currentImage, app.currentImage.Bounds(), xdraw.Over, nil)
	} else {
		xdraw.NearestNeighbor.Scale(previewImg, previewImg.Bounds(), app.basePreview, app.basePreview.Bounds(), xdraw.Over, nil)
	}

	cfg, _ := app.parseConfig()

	// 1. Draw Grid Overlay in Batch mode
	if app.showGridOverlay && app.activeTab == TabBatchSlice {
		allCropsCfg := cfg
		allCropsCfg.OnlyInROI = false
		crops := calculateCrops(origW, origH, allCropsCfg)

		cyanBorder := color.RGBA{R: 0, G: 210, B: 255, A: 200}
		greenBorder := color.RGBA{R: 40, G: 210, B: 96, A: 235}
		redBorder := color.RGBA{R: 240, G: 45, B: 45, A: 240}
		redFill := color.RGBA{R: 240, G: 45, B: 45, A: 40}

		renderScaleX := float64(dstW) / float64(origW)
		renderScaleY := float64(dstH) / float64(origH)

		baseW := app.basePreview.Bounds().Dx()
		baseH := app.basePreview.Bounds().Dy()
		baseScaleX := float64(baseW) / float64(origW)
		baseScaleY := float64(baseH) / float64(origH)

		for _, crop := range crops {
			strokeKept, _ := app.tileStrokeDecision(crop.Bounds)
			isManuallyExcluded := !strokeKept

			var isOutsideROI bool
			if cfg.OnlyInROI {
				if cfg.UsePolygonROI && !cfg.PolygonROI.Empty() {
					isOutsideROI = !cfg.PolygonROI.OverlapsRect(crop.Bounds)
				} else if !cfg.ROI.Empty() {
					isOutsideROI = !crop.Bounds.Overlaps(cfg.ROI)
				}
			}

			var metrics TileMetrics
			isQualityFiltered := false
			if baseW > 0 && baseH > 0 {
				baseRect := image.Rect(
					int(float64(crop.Bounds.Min.X)*baseScaleX),
					int(float64(crop.Bounds.Min.Y)*baseScaleY),
					int(float64(crop.Bounds.Max.X)*baseScaleX),
					int(float64(crop.Bounds.Max.Y)*baseScaleY),
				)
				metrics = computeTileMetrics(app.basePreview, baseRect, cfg)
				isQualityFiltered = metrics.IsFiltered
			}

			isDiscarded := isManuallyExcluded || isOutsideROI || isQualityFiltered

			x1 := int(float64(crop.Bounds.Min.X) * renderScaleX)
			y1 := int(float64(crop.Bounds.Min.Y) * renderScaleY)
			x2 := int(float64(crop.Bounds.Max.X) * renderScaleX)
			y2 := int(float64(crop.Bounds.Max.Y) * renderScaleY)

			if x2 >= dstW {
				x2 = dstW - 1
			}
			if y2 >= dstH {
				y2 = dstH - 1
			}

			if isDiscarded {
				// Translucent red fill
				for py := y1; py <= y2; py++ {
					for px := x1; px <= x2; px++ {
						origC := previewImg.RGBAAt(px, py)
						blended := color.RGBA{
							R: uint8((int(origC.R)*(255-40) + int(redFill.R)*40) / 255),
							G: uint8((int(origC.G)*(255-40) + int(redFill.G)*40) / 255),
							B: uint8((int(origC.B)*(255-40) + int(redFill.B)*40) / 255),
							A: 255,
						}
						previewImg.SetRGBA(px, py, blended)
					}
				}

				// Red border
				for px := x1; px <= x2; px++ {
					if y1 >= 0 && y1 < dstH && px >= 0 && px < dstW {
						previewImg.Set(px, y1, redBorder)
					}
					if y2 >= 0 && y2 < dstH && px >= 0 && px < dstW {
						previewImg.Set(px, y2, redBorder)
					}
				}
				for py := y1; py <= y2; py++ {
					if x1 >= 0 && x1 < dstW && py >= 0 && py < dstH {
						previewImg.Set(x1, py, redBorder)
					}
					if x2 >= 0 && x2 < dstW && py >= 0 && py < dstH {
						previewImg.Set(x2, py, redBorder)
					}
				}

				// Diagonal red X
				w := x2 - x1
				h := y2 - y1
				if w > 4 && h > 4 {
					for i := 0; i <= w; i++ {
						px := x1 + i
						py1 := y1 + int(float64(i)*float64(h)/float64(w))
						py2 := y2 - int(float64(i)*float64(h)/float64(w))
						if py1 >= 0 && py1 < dstH && px >= 0 && px < dstW {
							previewImg.Set(px, py1, redBorder)
						}
						if py2 >= 0 && py2 < dstH && px >= 0 && px < dstW {
							previewImg.Set(px, py2, redBorder)
						}
					}
				}
			} else {
				// Heatmap color overlay when enabled
				if app.showHeatmap {
					var valNorm float64
					switch app.heatmapMetric {
					case "清晰度 (Laplacian)":
						valNorm = metrics.LaplacianVar / 80.0
					case "组织前景比 (Otsu)":
						valNorm = metrics.ForegroundRatio
					default: // "纹理方差"
						valNorm = metrics.Variance / 40.0
					}
					heatColor := interpolateHeatmapColor(valNorm)
					for py := y1; py <= y2; py++ {
						for px := x1; px <= x2; px++ {
							origC := previewImg.RGBAAt(px, py)
							blended := color.RGBA{
								R: uint8((int(origC.R)*(255-65) + int(heatColor.R)*65) / 255),
								G: uint8((int(origC.G)*(255-65) + int(heatColor.G)*65) / 255),
								B: uint8((int(origC.B)*(255-65) + int(heatColor.B)*65) / 255),
								A: 255,
							}
							previewImg.SetRGBA(px, py, blended)
						}
					}
				}

				// 边框颜色区分默认保留与框选保留
				keptBorder := cyanBorder
				if strokeKept {
					keptBorder = greenBorder
				}
				for px := x1; px <= x2; px++ {
					if y1 >= 0 && y1 < dstH && px >= 0 && px < dstW {
						previewImg.Set(px, y1, keptBorder)
					}
					if y2 >= 0 && y2 < dstH && px >= 0 && px < dstW {
						previewImg.Set(px, y2, keptBorder)
					}
				}
				for py := y1; py <= y2; py++ {
					if x1 >= 0 && x1 < dstW && py >= 0 && py < dstH {
						previewImg.Set(x1, py, keptBorder)
					}
					if x2 >= 0 && x2 < dstW && py >= 0 && py < dstH {
						previewImg.Set(x2, py, keptBorder)
					}
				}
			}
		}
	}

	// 1.5 拖拽框选中的橡皮筋预览框；已录入的笔迹不在图上保留标记，去留结果由切片边框颜色体现
	if app.activeTab == TabBatchSlice {
		strokeKeepCol := color.RGBA{R: 40, G: 210, B: 96, A: 245}
		strokeDropCol := color.RGBA{R: 250, G: 140, B: 30, A: 245}

		if app.strokeDragging {
			col := strokeKeepCol
			if !app.strokeKeepMode() {
				col = strokeDropCol
			}
			mx1 := int(app.strokeStartX)
			my1 := int(app.strokeStartY)
			mx2 := int(app.strokeCurX)
			my2 := int(app.strokeCurY)
			drawRectOutline(previewImg, mx1, my1, mx2, my2, col, 2)
		}
	}

	// 2. Draw Manual Rectangle ROI Overlay
	if app.roiActive && (app.activeTab == TabManualROI || (app.activeTab == TabBatchSlice && app.onlyInROI)) && app.roiShapeMode != "任意多边形/套索" {
		renderScaleX := float64(dstW) / float64(origW)
		renderScaleY := float64(dstH) / float64(origH)
		rx1 := int(float64(app.roiMinX) * renderScaleX)
		ry1 := int(float64(app.roiMinY) * renderScaleY)
		rx2 := int(float64(app.roiMaxX) * renderScaleX)
		ry2 := int(float64(app.roiMaxY) * renderScaleY)

		if rx1 > rx2 {
			rx1, rx2 = rx2, rx1
		}
		if ry1 > ry2 {
			ry1, ry2 = ry2, ry1
		}
		if rx1 < 0 {
			rx1 = 0
		}
		if ry1 < 0 {
			ry1 = 0
		}
		if rx2 >= dstW {
			rx2 = dstW - 1
		}
		if ry2 >= dstH {
			ry2 = dstH - 1
		}

		borderColor := color.RGBA{R: 255, G: 190, B: 0, A: 255}
		fillColor := color.RGBA{R: 255, G: 190, B: 0, A: 45}

		for py := ry1; py <= ry2; py++ {
			for px := rx1; px <= rx2; px++ {
				origC := previewImg.RGBAAt(px, py)
				blended := color.RGBA{
					R: uint8((int(origC.R)*(255-45) + int(fillColor.R)*45) / 255),
					G: uint8((int(origC.G)*(255-45) + int(fillColor.G)*45) / 255),
					B: uint8((int(origC.B)*(255-45) + int(fillColor.B)*45) / 255),
					A: 255,
				}
				previewImg.SetRGBA(px, py, blended)
			}
		}

		for w := 0; w < 2; w++ {
			for px := rx1; px <= rx2; px++ {
				if ry1+w >= 0 && ry1+w < dstH && px >= 0 && px < dstW {
					previewImg.Set(px, ry1+w, borderColor)
				}
				if ry2-w >= 0 && ry2-w < dstH && px >= 0 && px < dstW {
					previewImg.Set(px, ry2-w, borderColor)
				}
			}
			for py := ry1; py <= ry2; py++ {
				if rx1+w >= 0 && rx1+w < dstW && py >= 0 && py < dstH {
					previewImg.Set(rx1+w, py, borderColor)
				}
				if rx2-w >= 0 && rx2-w < dstW && py >= 0 && py < dstH {
					previewImg.Set(rx2-w, py, borderColor)
				}
			}
		}
	}

	// 3. Draw Polygon ROI Overlay
	if (app.activeTab == TabManualROI || (app.activeTab == TabBatchSlice && app.onlyInROI)) &&
		app.roiShapeMode == "任意多边形/套索" && len(app.polygonPoints) > 0 {
		renderScaleX := float64(dstW) / float64(origW)
		renderScaleY := float64(dstH) / float64(origH)
		polyColor := color.RGBA{R: 255, G: 200, B: 0, A: 255}
		vertexColor := color.RGBA{R: 0, G: 220, B: 255, A: 255}

		for i := 0; i < len(app.polygonPoints); i++ {
			p1 := app.polygonPoints[i]
			var p2 image.Point
			if i+1 < len(app.polygonPoints) {
				p2 = app.polygonPoints[i+1]
			} else if len(app.polygonPoints) >= 3 {
				p2 = app.polygonPoints[0]
			} else {
				break
			}
			x1 := int(float64(p1.X) * renderScaleX)
			y1 := int(float64(p1.Y) * renderScaleY)
			x2 := int(float64(p2.X) * renderScaleX)
			y2 := int(float64(p2.Y) * renderScaleY)
			drawLine(previewImg, x1, y1, x2, y2, polyColor, 2)
		}

		for _, pt := range app.polygonPoints {
			vx := int(float64(pt.X) * renderScaleX)
			vy := int(float64(pt.Y) * renderScaleY)
			for dy := -3; dy <= 3; dy++ {
				for dx := -3; dx <= 3; dx++ {
					px, py := vx+dx, vy+dy
					if px >= 0 && px < dstW && py >= 0 && py < dstH {
						previewImg.Set(px, py, vertexColor)
					}
				}
			}
		}
	}

	app.previewBitmap = ui.NewBitmap(previewImg)
	app.refreshMiniMap()
	if app.win != nil {
		app.win.Invalidate()
	}
}

// refreshMiniMap builds an isolated floating mini-map HUD showing full thumbnail and current viewport rectangle.
func (app *CutterApp) refreshMiniMap() {
	if !app.showMiniMap || app.basePreview == nil || app.origWidth <= 0 || app.origHeight <= 0 {
		app.miniMapBitmap = nil
		return
	}

	miniW := 170
	miniH := int(float64(miniW) * float64(app.origHeight) / float64(app.origWidth))
	if miniH > 130 {
		miniH = 130
	}
	if miniH < 50 {
		miniH = 50
	}

	miniImg := image.NewRGBA(image.Rect(0, 0, miniW, miniH))
	xdraw.ApproxBiLinear.Scale(miniImg, miniImg.Bounds(), app.basePreview, app.basePreview.Bounds(), xdraw.Over, nil)

	// Draw subtle border around thumbnail
	borderColor := color.RGBA{R: 90, G: 130, B: 180, A: 240}
	for x := 0; x < miniW; x++ {
		miniImg.Set(x, 0, borderColor)
		miniImg.Set(x, miniH-1, borderColor)
	}
	for y := 0; y < miniH; y++ {
		miniImg.Set(0, y, borderColor)
		miniImg.Set(miniW-1, y, borderColor)
	}

	// Calculate visible viewport rectangle on the minimap
	winW, winH := 1280, 900
	if app.win != nil {
		winW, winH = app.win.Size()
	}
	availW := float64(winW - 400)
	availH := float64(winH - 200)
	if availW <= 100 {
		availW = 600
	}
	if availH <= 100 {
		availH = 500
	}

	dispW := float64(app.previewWidth)
	dispH := float64(app.previewHeight)
	if dispW <= 0 {
		dispW = float64(miniW)
	}
	if dispH <= 0 {
		dispH = float64(miniH)
	}

	var vx, vy, vw, vh int
	if dispW <= availW && dispH <= availH {
		// Entire image fits in viewport
		vx, vy = 0, 0
		vw, vh = miniW, miniH
	} else {
		scaleMiniX := float64(miniW) / dispW
		scaleMiniY := float64(miniH) / dispH

		vx = int(float64(app.canvasScroll.X) * scaleMiniX)
		vy = int(float64(app.canvasScroll.Y) * scaleMiniY)
		vw = int(availW * scaleMiniX)
		vh = int(availH * scaleMiniY)

		if vw > miniW {
			vw = miniW
		}
		if vh > miniH {
			vh = miniH
		}
		if vw < 12 {
			vw = 12
		}
		if vh < 10 {
			vh = 10
		}
		if vx < 0 {
			vx = 0
		}
		if vy < 0 {
			vy = 0
		}
		if vx+vw > miniW {
			vx = miniW - vw
		}
		if vy+vh > miniH {
			vy = miniH - vh
		}
		if vx < 0 {
			vx = 0
		}
		if vy < 0 {
			vy = 0
		}
	}

	// Draw yellow viewport indicator rectangle on minimap
	boxColor := color.RGBA{R: 255, G: 215, B: 0, A: 255}
	fillColor := color.RGBA{R: 255, G: 215, B: 0, A: 35}

	for py := vy; py < vy+vh; py++ {
		for px := vx; px < vx+vw; px++ {
			if px >= 0 && px < miniW && py >= 0 && py < miniH {
				if px == vx || px == vx+vw-1 || py == vy || py == vy+vh-1 {
					miniImg.Set(px, py, boxColor)
				} else {
					origC := miniImg.RGBAAt(px, py)
					blended := color.RGBA{
						R: uint8((int(origC.R)*220 + int(fillColor.R)*35) / 255),
						G: uint8((int(origC.G)*220 + int(fillColor.G)*35) / 255),
						B: uint8((int(origC.B)*220 + int(fillColor.B)*35) / 255),
						A: 255,
					}
					miniImg.SetRGBA(px, py, blended)
				}
			}
		}
	}

	app.miniMapBitmap = ui.NewBitmap(miniImg)
}

func (app *CutterApp) setZoom(mode string) {
	app.zoomStr = mode
	if app.origWidth <= 0 || app.origHeight <= 0 {
		return
	}
	origW := app.origWidth
	origH := app.origHeight

	switch mode {
	case "适应窗口", "自适应窗口":
		app.zoomStr = "适应窗口"
		winW, winH := 1280, 900
		if app.win != nil {
			winW, winH = app.win.Size()
		}
		availW := float64(winW - 460) // Subtract control panel width
		availH := float64(winH - 200) // Subtract header tabs, zoom bar, and status bar
		if availW <= 100 {
			availW = 600
		}
		if availH <= 100 {
			availH = 500
		}
		scaleX := availW / float64(origW)
		scaleY := availH / float64(origH)
		scale := scaleX
		if scaleY < scale {
			scale = scaleY
		}
		if scale > 1.0 {
			scale = 1.0
		}
		app.zoomScale = scale
	case "5%":
		app.zoomScale = 0.05
	case "10%":
		app.zoomScale = 0.10
	case "20%":
		app.zoomScale = 0.20
	case "35%":
		app.zoomScale = 0.35
	case "50%":
		app.zoomScale = 0.50
	case "75%":
		app.zoomScale = 0.75
	case "100%":
		app.zoomScale = 1.0
	case "150%":
		app.zoomScale = 1.50
	case "200%":
		app.zoomScale = 2.0
	default:
		if strings.HasSuffix(mode, "%") {
			pct, err := strconv.ParseFloat(strings.TrimSuffix(mode, "%"), 64)
			if err == nil && pct > 0 {
				app.zoomScale = pct / 100.0
			}
		}
	}
	app.refreshPreview()
}

func (app *CutterApp) zoomIn() {
	newScale := app.zoomScale * 1.25
	if newScale > 4.0 {
		newScale = 4.0
	}
	app.zoomScale = newScale
	app.zoomStr = fmt.Sprintf("%.0f%%", newScale*100)
	app.refreshPreview()
}

func (app *CutterApp) zoomOut() {
	newScale := app.zoomScale / 1.25
	if newScale < 0.01 {
		newScale = 0.01
	}
	app.zoomScale = newScale
	app.zoomStr = fmt.Sprintf("%.0f%%", newScale*100)
	app.refreshPreview()
}

// watchDPI keeps layout metrics in step with the monitor's scale factor, so
// labels and fixed-width panels do not clip after crossing monitors with
// different DPI (the process already runs PerMonitorV2).
func (app *CutterApp) watchDPI() {
	if app.win == nil {
		return
	}
	app.dpiScale = mygo.Screen.DisplayMatching(app.win.Bounds()).ScaleFactor
	app.win.OnMove(func() {
		if app.win == nil {
			return
		}
		app.applyDPIScale(mygo.Screen.DisplayMatching(app.win.Bounds()).ScaleFactor)
	})
}

// applyDPIScale re-derives preview metrics for a new scale factor.
func (app *CutterApp) applyDPIScale(scale float64) {
	if scale <= 0 || scale == app.dpiScale {
		return
	}
	app.dpiScale = scale
	app.refreshPreview()
	app.statusMessage = fmt.Sprintf("显示缩放已切换至 %.0f%%，已按新 DPI 重新适配预览", scale*100)
	if app.win != nil {
		app.win.Invalidate()
	}
}

// zoomStepAt zooms around the pointer: the image point under the cursor stays
// anchored, instead of every step scaling from the view's top-left corner.
func (app *CutterApp) zoomStepAt(cursorX, cursorY float32, zoomInDirection bool) {
	oldScale := app.zoomScale
	if zoomInDirection {
		app.zoomIn()
	} else {
		app.zoomOut()
	}
	if oldScale <= 0 || app.zoomScale <= 0 || oldScale == app.zoomScale {
		return
	}
	ratio := float32(app.zoomScale / oldScale)
	nx := (app.canvasScroll.X+cursorX)*ratio - cursorX
	ny := (app.canvasScroll.Y+cursorY)*ratio - cursorY
	if nx < 0 {
		nx = 0
	}
	if ny < 0 {
		ny = 0
	}
	app.canvasScroll.X = nx
	app.canvasScroll.Y = ny
}

func (app *CutterApp) updateROIStrings() {
	app.roiXStr = strconv.Itoa(app.roiMinX)
	app.roiYStr = strconv.Itoa(app.roiMinY)
	app.roiWStr = strconv.Itoa(app.roiMaxX - app.roiMinX)
	app.roiHStr = strconv.Itoa(app.roiMaxY - app.roiMinY)
}

func (app *CutterApp) applyROIFromStrings() {
	if app.origWidth <= 0 || app.origHeight <= 0 {
		return
	}
	origW := app.origWidth
	origH := app.origHeight

	x, _ := strconv.Atoi(app.roiXStr)
	y, _ := strconv.Atoi(app.roiYStr)
	w, _ := strconv.Atoi(app.roiWStr)
	h, _ := strconv.Atoi(app.roiHStr)

	if w <= 0 || h <= 0 {
		return
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x+w > origW {
		w = origW - x
	}
	if y+h > origH {
		h = origH - y
	}

	app.roiMinX = x
	app.roiMinY = y
	app.roiMaxX = x + w
	app.roiMaxY = y + h
	app.roiActive = true
	app.refreshPreview()
}

// currentStrokeKey 返回当前图片在框选笔迹表中的键，同目录内文件名唯一，故直接取文件名。
func (app *CutterApp) currentStrokeKey() string {
	if app.currentFileIdx < 0 || app.currentFileIdx >= len(app.imageFiles) {
		return ""
	}
	return filepath.Base(app.imageFiles[app.currentFileIdx])
}

func (app *CutterApp) currentStrokes() []SelectionStroke {
	key := app.currentStrokeKey()
	if key == "" {
		return nil
	}
	return app.selectionStrokes[key]
}

// tileStrokeDecision 给出切片在框选笔迹下的最终去留。命中的切片按最后一笔判定；未命中时，只要存在保留框就排除，否则保留。
func (app *CutterApp) tileStrokeDecision(bounds image.Rectangle) (kept bool, hit bool) {
	strokes := app.currentStrokes()
	kept, hit = ResolveStroke(strokes, bounds)
	if !hit {
		kept = !StrokesHaveKeep(strokes)
	}
	return kept, hit
}

// addStroke 追加一笔框选，keep 为 true 表示框内保留、false 表示框内排除。
func (app *CutterApp) addStroke(rect image.Rectangle, keep bool) {
	key := app.currentStrokeKey()
	if key == "" {
		return
	}
	if app.selectionStrokes == nil {
		app.selectionStrokes = make(map[string][]SelectionStroke)
	}
	app.selectionStrokes[key] = append(app.selectionStrokes[key], SelectionStroke{Rect: rect, Keep: keep})
}

// toggleTileStroke 用一笔单片框选切换该切片去留，返回切换后是否保留。
func (app *CutterApp) toggleTileStroke(bounds image.Rectangle) bool {
	kept, _ := app.tileStrokeDecision(bounds)
	app.addStroke(bounds, !kept)
	return !kept
}

// undoStroke 撤销当前图片最后录入的一笔框选，返回是否确有笔迹被撤销。
func (app *CutterApp) undoStroke() bool {
	key := app.currentStrokeKey()
	if key == "" {
		return false
	}
	list := app.selectionStrokes[key]
	if len(list) == 0 {
		return false
	}
	if len(list) == 1 {
		delete(app.selectionStrokes, key)
	} else {
		app.selectionStrokes[key] = list[:len(list)-1]
	}
	return true
}

// clearStrokes 清空当前图片的全部框选笔迹。
func (app *CutterApp) clearStrokes() {
	if app.currentStrokeKey() == "" {
		return
	}
	delete(app.selectionStrokes, app.currentStrokeKey())
}

func (app *CutterApp) strokeKeepMode() bool {
	return app.strokeMode != "排除框内"
}

func (app *CutterApp) toggleStrokeMode() {
	if app.strokeKeepMode() {
		app.strokeMode = "排除框内"
	} else {
		app.strokeMode = "保留框内"
	}
}

// marqueeDragThreshold 区分单击与拖拽框选的位移阈值，单位为预览图坐标像素。
const marqueeDragThreshold = 4.0

// applyStrokeSelection 结束一次画布手势：位移超过阈值按框选笔迹录入，否则视为单击切换单片去留。
func (app *CutterApp) applyStrokeSelection(endX, endY float32) {
	scaleX := float64(app.previewWidth) / float64(app.origWidth)
	scaleY := float64(app.previewHeight) / float64(app.origHeight)
	if scaleX <= 0 {
		scaleX = 1.0
	}
	if scaleY <= 0 {
		scaleY = 1.0
	}

	cfg, _ := app.parseConfig()
	crops := calculateCrops(app.origWidth, app.origHeight, cfg)

	dragged := math.Abs(float64(endX-app.strokeStartX)) > marqueeDragThreshold ||
		math.Abs(float64(endY-app.strokeStartY)) > marqueeDragThreshold
	if !dragged {
		origX := int(float64(endX) / scaleX)
		origY := int(float64(endY) / scaleY)
		for _, crop := range crops {
			if origX >= crop.Bounds.Min.X && origX < crop.Bounds.Max.X &&
				origY >= crop.Bounds.Min.Y && origY < crop.Bounds.Max.Y {
				if app.toggleTileStroke(crop.Bounds) {
					app.statusMessage = fmt.Sprintf("已恢复切片 [第 %d 行, 第 %d 列]", crop.Row+1, crop.Col+1)
				} else {
					app.statusMessage = fmt.Sprintf("已排除切片 [第 %d 行, 第 %d 列] (红色打X)", crop.Row+1, crop.Col+1)
				}
				app.saveConfig()
				break
			}
		}
		app.refreshPreview()
		return
	}

	x1 := int(float64(app.strokeStartX) / scaleX)
	y1 := int(float64(app.strokeStartY) / scaleY)
	x2 := int(float64(endX) / scaleX)
	y2 := int(float64(endY) / scaleY)
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	box := image.Rect(x1, y1, x2, y2)
	keep := app.strokeKeepMode()
	app.addStroke(box, keep)
	app.saveConfig()

	hits := 0
	keptNow := 0
	strokes := app.currentStrokes()
	for _, crop := range crops {
		if crop.Bounds.Overlaps(box) {
			hits++
		}
		if StrokeDecision(strokes, crop.Bounds) {
			keptNow++
		}
	}
	if keep {
		app.statusMessage = fmt.Sprintf("已框选保留 [%d,%d - %d,%d]: 框内 %d 片，当前共 %d/%d 片参与切分",
			x1, y1, x2, y2, hits, keptNow, len(crops))
	} else {
		app.statusMessage = fmt.Sprintf("已框选排除 [%d,%d - %d,%d]: 框内 %d 片，当前共 %d/%d 片参与切分",
			x1, y1, x2, y2, hits, keptNow, len(crops))
	}
	app.refreshPreview()
}

func (app *CutterApp) estimateTiles() {
	if app.origWidth <= 0 || app.origHeight <= 0 {
		app.statusMessage = "请先选择原图目录并加载图片"
		return
	}
	if app.basePreview == nil {
		if app.isLoadingImage {
			app.statusMessage = "图片仍在加载，请稍候再预估"
		} else {
			app.statusMessage = "图片解码失败，请重新加载后再预估"
		}
		return
	}
	cfg, err := app.parseConfig()
	if err != nil {
		app.statusMessage = fmt.Sprintf("参数错误: %v", err)
		return
	}

	currentStrokes := app.currentStrokes()
	baseW := app.basePreview.Bounds().Dx()
	baseH := app.basePreview.Bounds().Dy()
	baseScaleX := float64(baseW) / float64(app.origWidth)
	baseScaleY := float64(baseH) / float64(app.origHeight)

	// 与预览覆盖层同口径：框选 + 选区 + 质量过滤全部生效。
	// 质量指标在 basePreview（长边约 2048px）上估算，与画布上红叉标记的判定一致；
	// 非 100% 倍率没有对应预览，只计框选与选区过滤，实际产出可能略少。
	totalPerImage := 0
	for _, sc := range cfg.MultiScales {
		workW, workH := scaledImageSize(app.origWidth, app.origHeight, sc)
		if cfg.Mode == ModeGrid && (cfg.GridRows > workH || cfg.GridCols > workW) {
			app.statusMessage = fmt.Sprintf("网格超出倍率 %g 的图像尺寸 %d×%d", sc, workW, workH)
			return
		}
		scaleCfg := scaledTileConfig(cfg, sc)
		strokes := ScaleStrokes(currentStrokes, sc)
		isFullScale := fullScale(sc)
		for _, crop := range calculateCrops(workW, workH, scaleCfg) {
			if !StrokeDecision(strokes, crop.Bounds) {
				continue
			}
			if isFullScale {
				baseRect := image.Rect(
					int(float64(crop.Bounds.Min.X)*baseScaleX),
					int(float64(crop.Bounds.Min.Y)*baseScaleY),
					int(float64(crop.Bounds.Max.X)*baseScaleX),
					int(float64(crop.Bounds.Max.Y)*baseScaleY),
				)
				if computeTileMetrics(app.basePreview, baseRect, cfg).IsFiltered {
					continue
				}
			}
			totalPerImage++
		}
	}

	batchCount := len(app.imageFiles)
	if app.singleImageOnly {
		app.statusMessage = fmt.Sprintf("预估切图: 仅当前图片 %d 片（已开启单张切图，其余 %d 张跳过）",
			totalPerImage, len(app.imageFiles)-1)
	} else {
		app.statusMessage = fmt.Sprintf("预估切图: 当前单图 %d 片 | 整批 %d 张原图预计产出约 %d 个切片",
			totalPerImage, batchCount, totalPerImage*batchCount)
	}
}

func (app *CutterApp) startBatchSlicing() {
	if app.inputDir == "" {
		app.statusMessage = "请先选择包含原图的文件夹"
		return
	}
	if app.outputDir == "" {
		app.outputDir = filepath.Join(app.inputDir, "tiles_output")
	}

	cfg, err := app.parseConfig()
	if err != nil {
		app.statusMessage = fmt.Sprintf("参数错误: %v", err)
		return
	}
	if app.activeTab == TabManualROI {
		if _, _, err := app.resolveSelection(); err != nil {
			app.statusMessage = err.Error() + "，再执行批量切图"
			return
		}
	}
	// 「仅处理当前预览图片」只在批量页可见；手动选区页的「以此选区批量切所有图片」
	// 按钮文案承诺处理全部图片，不能被不可见的单张开关静默降级。
	singleOnly := app.singleImageOnly && app.activeTab == TabBatchSlice
	if singleOnly {
		if app.currentFileIdx < 0 || app.currentFileIdx >= len(app.imageFiles) {
			app.statusMessage = "当前没有可处理的图片，请先在左侧切换到目标图片"
			return
		}
		cfg.OnlyFile = app.imageFiles[app.currentFileIdx]
	}
	app.saveConfig()

	app.mu.Lock()
	if app.cancelFunc != nil {
		app.mu.Unlock()
		return
	}
	// 后台任务持有启动时的选区，界面仍可编辑下一次任务的笔迹。
	cfg.PolygonROI = slices.Clone(cfg.PolygonROI)
	strokes := make(map[string][]SelectionStroke, len(cfg.StrokesByFile))
	for name, items := range cfg.StrokesByFile {
		strokes[name] = slices.Clone(items)
	}
	cfg.StrokesByFile = strokes
	ctx, cancel := context.WithCancel(context.Background())
	app.cancelFunc = cancel
	taskInput, taskOutput := app.inputDir, app.outputDir
	app.mu.Unlock()

	go func() {
		err := ExecuteBatchSlicing(ctx, taskInput, taskOutput, cfg, &app.progress)
		app.mu.Lock()
		app.cancelFunc = nil
		if err != nil {
			if ctx.Err() != nil {
				app.statusMessage = "切图任务已由用户主动终止"
			} else {
				app.statusMessage = fmt.Sprintf("切图过程异常: %v", err)
			}
		} else {
			state := app.progress.Snapshot()
			app.statusMessage = fmt.Sprintf("切图全部完成！共处理 %d 张图像，生成 %d 个切片，清单已写入 manifest.json", state.ProcessedFiles, state.TotalTiles)
		}
		app.mu.Unlock()
		if app.win != nil {
			app.win.Invalidate()
		}
	}()
}

func (app *CutterApp) startStitching() {
	if app.manifestPath == "" {
		app.statusMessage = "请先选择切片清单文件 manifest.json"
		return
	}
	if app.outputDir == "" {
		app.outputDir = filepath.Join(filepath.Dir(app.manifestPath), "stitched_output")
	}

	app.mu.Lock()
	if app.cancelFunc != nil {
		app.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	app.cancelFunc = cancel
	taskManifest, taskOutput := app.manifestPath, app.outputDir
	app.mu.Unlock()

	go func() {
		err := ExecuteStitching(ctx, taskManifest, taskOutput, &app.progress)
		app.mu.Lock()
		app.cancelFunc = nil
		if err != nil {
			if ctx.Err() != nil {
				app.statusMessage = "拼接任务已由用户主动终止"
			} else {
				app.statusMessage = fmt.Sprintf("拼接过程异常: %v", err)
			}
		} else {
			app.statusMessage = fmt.Sprintf("按倍率拼接完成！已输出至: %s", taskOutput)
		}
		app.mu.Unlock()
		if app.win != nil {
			app.win.Invalidate()
		}
	}()
}

func (app *CutterApp) stopTask() {
	app.mu.Lock()
	if app.cancelFunc != nil {
		app.cancelFunc()
	}
	app.mu.Unlock()
}

func (app *CutterApp) cropCurrentROI() {
	if len(app.imageFiles) == 0 || app.currentImage == nil {
		app.statusMessage = "当前无打开的图像文件"
		return
	}

	roi, poly, err := app.resolveSelection()
	if err != nil {
		app.statusMessage = err.Error()
		return
	}
	if app.outputDir == "" {
		app.outputDir = filepath.Join(filepath.Dir(app.imageFiles[app.currentFileIdx]), "roi_crops")
	}

	outFmt := strings.ToLower(app.outputFormatStr)
	outPath, err := ExecuteCropSingleImage(app.imageFiles[app.currentFileIdx], app.outputDir, roi, poly, outFmt, int(app.jpegQuality))
	if err != nil {
		app.statusMessage = fmt.Sprintf("裁剪保存失败: %v", err)
		return
	}
	app.statusMessage = fmt.Sprintf("当前选区已裁剪保存: %s", filepath.Base(outPath))
}

func (app *CutterApp) openFolderInExplorer(path string) {
	if path == "" {
		return
	}
	_ = os.MkdirAll(path, 0755)
	_ = exec.Command("explorer.exe", path).Start()
}

func drawTile(dst *image.RGBA, x0, y0, w, h int, fill, stroke color.RGBA) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			if x == x0 || x == x0+w-1 || y == y0 || y == y0+h-1 {
				dst.Set(x, y, stroke)
			} else {
				dst.Set(x, y, fill)
			}
		}
	}
}

func generatePlaceholderBitmap() *ui.Bitmap {
	w, h := 260, 160
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))

	bg := color.RGBA{R: 246, G: 248, B: 252, A: 255}
	border := color.RGBA{R: 216, G: 226, B: 238, A: 255}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x == 0 || x == w-1 || y == 0 || y == h-1 {
				rgba.Set(x, y, border)
			} else {
				rgba.Set(x, y, bg)
			}
		}
	}

	cx, cy := w/2, h/2-4
	tileW, tileH := 42, 42
	gap := 10

	// 4 tiles representing image tile slicing
	drawTile(rgba, cx-tileW-gap/2, cy-tileH-gap/2, tileW, tileH,
		color.RGBA{R: 215, G: 238, B: 255, A: 255}, color.RGBA{R: 50, G: 145, B: 240, A: 255})
	drawTile(rgba, cx+gap/2, cy-tileH-gap/2, tileW, tileH,
		color.RGBA{R: 230, G: 226, B: 255, A: 255}, color.RGBA{R: 115, G: 95, B: 230, A: 255})
	drawTile(rgba, cx-tileW-gap/2, cy+gap/2, tileW, tileH,
		color.RGBA{R: 255, G: 244, B: 215, A: 255}, color.RGBA{R: 235, G: 160, B: 25, A: 255})
	drawTile(rgba, cx+gap/2, cy+gap/2, tileW, tileH,
		color.RGBA{R: 218, G: 250, B: 232, A: 255}, color.RGBA{R: 40, G: 185, B: 110, A: 255})

	// Dashed crosshair lines representing cutting axes
	dashCol := color.RGBA{R: 255, G: 110, B: 110, A: 220}
	for y := cy - tileH - gap - 4; y <= cy+tileH+gap+4; y++ {
		if (y/4)%2 == 0 && y >= 0 && y < h {
			rgba.Set(cx, y, dashCol)
		}
	}
	for x := cx - tileW - gap - 4; x <= cx+tileW+gap+4; x++ {
		if (x/4)%2 == 0 && x >= 0 && x < w {
			rgba.Set(x, cy, dashCol)
		}
	}

	return ui.NewBitmap(rgba)
}

// galleryCacheEntry 缓存画廊中一张切片的适配位图及其原始分辨率。
type galleryCacheEntry struct {
	bm *ui.Bitmap
	w  int
	h  int
}

// galleryFitBitmap 返回按当前窗口可用区域等比缩小后的切片位图，窗口尺寸变化时按新尺寸重建缓存。
func (app *CutterApp) galleryFitBitmap(path string) (*ui.Bitmap, int, int) {
	winW, winH := 1280, 900
	if app.win != nil {
		winW, winH = app.win.Size()
	}
	maxW := winW - 320 - 100
	maxH := winH - 280
	if maxW < 200 {
		maxW = 200
	}
	if maxH < 200 {
		maxH = 200
	}
	key := fmt.Sprintf("%s@%dx%d", path, maxW, maxH)
	if entry, ok := app.galleryBitmaps[key]; ok {
		return entry.bm, entry.w, entry.h
	}

	f, err := os.Open(longPath(path))
	if err != nil {
		return nil, 0, 0
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, 0, 0
	}
	b := img.Bounds()
	origW, origH := b.Dx(), b.Dy()

	scale := 1.0
	if float64(origW) > float64(maxW) {
		scale = float64(maxW) / float64(origW)
	}
	if float64(origH)*scale > float64(maxH) {
		scale = float64(maxH) / float64(origH)
	}
	if scale < 1.0 {
		dstW := int(float64(origW) * scale)
		dstH := int(float64(origH) * scale)
		if dstW < 1 {
			dstW = 1
		}
		if dstH < 1 {
			dstH = 1
		}
		dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, xdraw.Over, nil)
		img = dst
	}
	bm := ui.NewBitmap(img)
	if app.galleryBitmaps == nil {
		app.galleryBitmaps = make(map[string]galleryCacheEntry)
	}
	app.galleryBitmaps[key] = galleryCacheEntry{bm: bm, w: origW, h: origH}
	return bm, origW, origH
}

func (app *CutterApp) renderGalleryView(c *ui.Context) {
	ui.Column(c).Grow(1).Fill().Children(func() {
		ui.Row(c).Padding(8, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			if ui.Button(c, "🔄 重新扫描切片").Clicked() {
				app.refreshGallery()
			}
			ui.Text(c, fmt.Sprintf("输出目录共发现 %d 个切片图片", len(app.galleryFiles))).TextColor(ui.RGB(100, 115, 135)).Bold()

			if len(app.galleryFiles) > 0 {
				if ui.Button(c, "🗑 删除当前切片废片").TextColor(ui.RGB(210, 45, 45)).Tooltip("从磁盘中永久删除当前切片文件").Clicked() {
					app.deleteCurrentGalleryTile()
				}
				if app.selectedGalleryIdx >= 0 && app.selectedGalleryIdx < len(app.galleryFiles) {
					curFile := filepath.Base(app.galleryFiles[app.selectedGalleryIdx])
					ui.Text(c, fmt.Sprintf("当前切片: %s (%d / %d)", middleTruncate(curFile, 44), app.selectedGalleryIdx+1, len(app.galleryFiles))).TextColor(ui.RGB(50, 130, 220)).Tooltip(app.galleryFiles[app.selectedGalleryIdx])
				}
			}
		})

		ui.Divider(c)

		if len(app.galleryFiles) == 0 {
			ui.Column(c).Grow(1).Fill().Center().Gap(10).Children(func() {
				ui.Text(c, "暂无可抽检的切片").FontSize(16).Bold().TextColor(ui.RGB(140, 150, 165))
				ui.Text(c, "请先在【批量智能切图】标签页完成切图任务，或确认输出目录是否正确").TextColor(ui.RGB(160, 170, 185))
				if ui.Button(c, "立即扫描输出目录").Clicked() {
					app.refreshGallery()
				}
			})
		} else {
			ui.Row(c).Grow(1).Fill().Children(func() {
				ui.Scroll(c).Width(320).FillHeight().Padding(10, 10).Children(func() {
					for idx, p := range app.galleryFiles {
						base := filepath.Base(p)
						btnLabel := middleTruncate(base, 30)
						if idx == app.selectedGalleryIdx {
							btnLabel = "▶ " + btnLabel
						}
						btn := ui.Button(c, btnLabel).Tooltip(p)
						if btn.Clicked() {
							app.selectedGalleryIdx = idx
						}
					}
				})

				ui.Divider(c)

				ui.Column(c).Grow(1).Fill().Center().Padding(16, 16).Children(func() {
					if app.selectedGalleryIdx >= 0 && app.selectedGalleryIdx < len(app.galleryFiles) {
						selPath := app.galleryFiles[app.selectedGalleryIdx]
						tb, origW, origH := app.galleryFitBitmap(selPath)
						if tb != nil {
							ui.Image(c, tb)
							info := fmt.Sprintf("文件路径: %s | 分辨率: %d x %d 像素", selPath, origW, origH)
							ui.Text(c, info).FontSize(12).TextColor(ui.RGB(120, 135, 150)).Padding(8, 0)
						}
					}
				})
			})
		}
	})
}

func (app *CutterApp) view(c *ui.Context) {
	t := nui.App(c, app.nuConfig)

	// Global Keyboard Shortcuts
	if c.Shortcut(0, ui.KeyF1) && !c.ShortcutRepeated() {
		app.showHelp = true
	}
	if c.Shortcut(ui.Ctrl, ui.KeyO) {
		app.selectInputDir()
	}
	if c.Shortcut(ui.Ctrl, ui.Key1) {
		app.setActiveTab(TabBatchSlice)
	}
	if c.Shortcut(ui.Ctrl, ui.Key2) {
		app.setActiveTab(TabManualROI)
	}
	if c.Shortcut(ui.Ctrl, ui.Key3) {
		app.setActiveTab(TabStitching)
	}
	if c.Shortcut(ui.Ctrl, ui.Key4) {
		app.setActiveTab(TabGallery)
	}
	if c.Shortcut(ui.Ctrl, ui.KeyZ) {
		if app.activeTab == TabManualROI && len(app.polygonPoints) > 0 {
			app.polygonPoints = app.polygonPoints[:len(app.polygonPoints)-1]
			app.refreshPreview()
		} else if app.activeTab == TabBatchSlice {
			if app.undoStroke() {
				app.saveConfig()
				app.statusMessage = "已撤销最后一笔框选"
			}
			app.refreshPreview()
		}
	}
	if c.Shortcut(0, ui.KeyEnter) && !c.ShortcutRepeated() {
		if !app.progress.Snapshot().IsRunning {
			if app.activeTab == TabBatchSlice {
				app.startBatchSlicing()
			} else if app.activeTab == TabManualROI {
				app.cropCurrentROI()
			} else if app.activeTab == TabStitching {
				app.startStitching()
			}
		}
	}

	ui.Column(c).Fill().Children(func() {
		// 1. 目录操作按钮与模式导航
		ui.Row(c).Wrap().Padding(8, 16).Gap(10).AlignItems(ui.Center).Children(func() {
			nui.Button(c.Key("select-input-dir"), t, "选择原图目录", nui.ButtonOptions{
				Variant: nui.Soft, Color: nui.Primary, Leading: lucide.FolderOpen(),
			}).OnClick(func() { app.selectInputDir() })
			inDisplay := app.inputDir
			if inDisplay == "" {
				inDisplay = "未指定原图目录 (支持直接拖拽图片文件夹到窗口)"
			} else {
				inDisplay = middleTruncate(inDisplay, 40)
			}
			ui.Text(c, inDisplay).TextColor(t.Muted).Tooltip(app.inputDir)

			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				nui.Button(c.Key("select-output-dir"), t, "选择输出目录", nui.ButtonOptions{
					Variant: nui.Soft, Color: nui.Neutral, Leading: lucide.Folder(),
				}).OnClick(func() { app.selectOutputDir() })
				outDisplay := app.outputDir
				if outDisplay == "" {
					outDisplay = "默认 tiles_output"
				} else {
					outDisplay = middleTruncate(outDisplay, 30)
				}
				ui.Text(c, outDisplay).TextColor(t.Muted).Tooltip(app.outputDir)
			})

			if app.outputDir != "" {
				nui.Button(c.Key("open-output-dir"), t, "打开输出文件夹", nui.ButtonOptions{
					Variant: nui.Ghost, Color: nui.Neutral, Leading: lucide.ExternalLink(),
				}).OnClick(func() { app.openFolderInExplorer(app.outputDir) })
			}

			ui.Spacer(c)
			nui.Button(c.Key("header-help"), t, "快捷键", nui.ButtonOptions{
				Variant: nui.Ghost, Color: nui.Neutral, Leading: lucide.Info(),
			}).OnClick(func() { app.showHelp = true })
		})

		nui.Separator(c.Key("header-separator"), t, nui.SeparatorOptions{})

		ui.Row(c).Wrap().Padding(6, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			nui.Tabs(c.Key("mode-tabs"), t, &app.navTab, []nui.TabItem{
				{ID: "batch", Label: "批量智能切图", Icon: lucide.Grid2x2()},
				{ID: "roi", Label: "交互框选裁剪", Icon: lucide.Scissors()},
				{ID: "stitch", Label: "反向还原拼接", Icon: lucide.Combine()},
				{ID: "gallery", Label: "切片画廊抽检", Icon: lucide.Images()},
			}, nui.TabsOptions{
				Underline: true,
				Content:   nui.Set(false),
				OnChange: func(id string) {
					switch id {
					case "roi":
						app.setActiveTab(TabManualROI)
					case "stitch":
						app.setActiveTab(TabStitching)
					case "gallery":
						app.setActiveTab(TabGallery)
					default:
						app.setActiveTab(TabBatchSlice)
					}
				},
			}).Grow(1)

			sidebarLabel := "收起侧栏"
			sidebarIcon := lucide.PanelRightClose()
			if !app.sidebarVisible {
				sidebarLabel = "展开侧栏"
				sidebarIcon = lucide.PanelRightOpen()
			}
			nui.Button(c.Key("toggle-sidebar"), t, sidebarLabel, nui.ButtonOptions{
				Variant: nui.Ghost, Color: nui.Neutral, Leading: sidebarIcon,
			}).OnClick(func() { app.sidebarVisible = !app.sidebarVisible })
		})

		nui.Separator(c.Key("nav-separator"), t, nui.SeparatorOptions{})

		// 3. Main Work Area: Left Workspace Viewport + Vertical Divider + Right Parameter Sidebar
		if app.activeTab == TabGallery {
			app.renderGalleryView(c)
		} else {
			ui.Row(c).Grow(1).Fill().Children(func() {
				// Left: Interactive Preview Canvas Area
				ui.Column(c).Grow(1).Fill().Children(func() {
					// Viewport Toolbar: Pager, Zoom & Overlay Controls (Single responsive row)
					ui.Row(c).Wrap().Padding(6, 12).Gap(8).AlignItems(ui.Center).Children(func() {
						// 1. File Pager
						if len(app.imageFiles) > 0 {
							if ui.Button(c, "◀").Clicked() {
								app.prevImage()
							}
							fname := filepath.Base(app.imageFiles[app.currentFileIdx])
							if len(fname) > 22 {
								fname = fname[:9] + "..." + fname[len(fname)-9:]
							}
							infoStr := fmt.Sprintf("%d/%d: %s", app.currentFileIdx+1, len(app.imageFiles), fname)
							ui.Text(c, infoStr).TextColor(ui.RGB(65, 80, 100)).Bold()
							if ui.Button(c, "▶").Clicked() {
								app.nextImage()
							}
						} else {
							ui.Text(c, "未加载大图文件").TextColor(ui.RGB(140, 150, 165))
						}

						ui.Text(c, "┆").TextColor(ui.RGB(200, 210, 225))

						// 2. Zoom Controls
						if ui.Button(c, "－").Clicked() {
							app.zoomOut()
						}
						if ui.Button(c, "＋").Clicked() {
							app.zoomIn()
						}
						if ui.Button(c, "适应窗口").Clicked() {
							app.setZoom("适应窗口")
						}
						if ui.Button(c, "1:1").Clicked() {
							app.setZoom("100%")
						}
						zoomLevels := []string{"适应窗口", "5%", "10%", "20%", "35%", "50%", "75%", "100%", "150%", "200%"}
						zoomSel := ui.Select(c, &app.zoomStr, zoomLevels).Width(95)
						if zoomSel.Changed() {
							app.setZoom(app.zoomStr)
						}

						// 3. Overlays (Batch slicing mode)
						if app.activeTab == TabBatchSlice {
							ui.Text(c, "┆").TextColor(ui.RGB(200, 210, 225))

							gridLabel := "切分网格: 开启"
							if !app.showGridOverlay {
								gridLabel = "切分网格: 关闭"
							}
							if ui.Button(c, gridLabel).Clicked() {
								app.showGridOverlay = !app.showGridOverlay
								app.refreshPreview()
							}

							mapLabel := "鸟瞰小地图: 开启"
							if !app.showMiniMap {
								mapLabel = "鸟瞰小地图: 关闭"
							}
							if ui.Button(c, mapLabel).Clicked() {
								app.showMiniMap = !app.showMiniMap
								app.refreshMiniMap()
								if app.win != nil {
									app.win.Invalidate()
								}
							}

							heatLabel := "热力图: 关闭"
							if app.showHeatmap {
								heatLabel = "热力图: 开启"
							}
							if ui.Button(c, heatLabel).Clicked() {
								app.showHeatmap = !app.showHeatmap
								app.refreshPreview()
							}
							if app.showHeatmap {
								heatSel := ui.Select(c, &app.heatmapMetric, []string{"纹理方差", "清晰度", "组织比"}).Width(95)
								if heatSel.Changed() {
									app.refreshPreview()
								}
							}
						}
					})

					ui.Divider(c)

					// Image Rendering & Drag Interaction Area OR Centered Placeholder / Loading View
					if app.isLoadingImage {
						pct := int(atomic.LoadInt32(&app.loadProgress))
						ui.Column(c).Grow(1).Fill().Center().Gap(14).Children(func() {
							ui.Text(c, "正在后台解码高分辨率图像...").FontSize(t.FontSize + 4).FontWeight(600).TextColor(t.Warning).TextAlign(ui.Center)
							dimStr := fmt.Sprintf("原始分辨率: %d x %d 像素 · 载入进度 %d%%", app.origWidth, app.origHeight, pct)
							ui.Text(c, dimStr).FontSize(13).TextColor(t.Muted).TextAlign(ui.Center)
							nui.Progress(c.Key("image-load-progress"), t, float64(pct), nui.ProgressOptions{
								Label: "图像载入进度", Max: nui.Set(float64(100)), Color: nui.Warning,
							}).Width(320)
							nui.Button(c.Key("cancel-load"), t, "取消加载 (Esc)", nui.ButtonOptions{
								Variant: nui.Outline, Color: nui.Neutral,
							}).OnClick(func() { app.cancelLoading() })
						})
					} else if app.previewBitmap != nil {
						ui.Box(c).Grow(1).Fill().Children(func() {
							ui.ScrollBoth(c).TrackScroll(&app.canvasScroll).Grow(1).Fill().HandleInput(func(ev ui.InputEvent) bool {
								if ev.Kind == ui.InputScroll {
									if ev.DY < 0 {
										app.zoomStepAt(ev.X, ev.Y, true)
										return true
									} else if ev.DY > 0 {
										app.zoomStepAt(ev.X, ev.Y, false)
										return true
									}
								}
								if ev.Kind == ui.InputZoom {
									if ev.Scale > 1.0 {
										app.zoomIn()
										return true
									} else if ev.Scale < 1.0 {
										app.zoomOut()
										return true
									}
								}
								if ev.Kind == ui.InputKeyUp {
									if ev.Key == ui.KeySpace {
										app.spacePan = false
										return true
									}
								}
								if ev.Kind == ui.InputKeyDown {
									switch ev.Key {
									case ui.KeySpace:
										app.spacePan = true
										return true
									case ui.KeyF1:
										app.showHelp = true
										return true
									case ui.KeyEscape:
										if app.isLoadingImage {
											app.cancelLoading()
											return true
										}
									case ui.KeyEqual:
										app.zoomIn()
										return true
									case ui.KeyMinus:
										app.zoomOut()
										return true
									case ui.Key0:
										app.setZoom("自适应窗口")
										return true
									case ui.Key1:
										app.setZoom("100%")
										return true
									case ui.KeyW, ui.KeyUp:
										app.canvasScroll.Y -= 64
										if app.canvasScroll.Y < 0 {
											app.canvasScroll.Y = 0
										}
										return true
									case ui.KeyS, ui.KeyDown:
										app.canvasScroll.Y += 64
										return true
									case ui.KeyA, ui.KeyLeft:
										app.canvasScroll.X -= 64
										if app.canvasScroll.X < 0 {
											app.canvasScroll.X = 0
										}
										return true
									case ui.KeyD, ui.KeyRight:
										app.canvasScroll.X += 64
										return true
									case ui.KeyX:
										if app.strokeToolEnabled {
											app.toggleStrokeMode()
											app.statusMessage = "框选模式已切换: " + app.strokeMode
											return true
										}
									}
								}
								// 框选工具关闭时左键拖拽平移画布；开启时左键留给框选手势，平移走空格+拖拽
								leftDragPan := app.activeTab == TabBatchSlice && !app.onlyInROI && !app.strokeToolEnabled
								if app.spacePan || leftDragPan {
									if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
										app.panning = true
										app.panLastX = ev.X
										app.panLastY = ev.Y
										return true
									}
									if ev.Kind == ui.InputPointerMove && app.panning {
										dx := ev.X - app.panLastX
										dy := ev.Y - app.panLastY
										app.panLastX = ev.X
										app.panLastY = ev.Y
										nx := app.canvasScroll.X - dx
										ny := app.canvasScroll.Y - dy
										if nx < 0 {
											nx = 0
										}
										if ny < 0 {
											ny = 0
										}
										app.canvasScroll.X = nx
										app.canvasScroll.Y = ny
										return true
									}
									if ev.Kind == ui.InputPointerUp {
										app.panning = false
									}
								}
								return false
							}).Children(func() {
								imgElem := ui.Image(c, app.previewBitmap).HandleInput(func(ev ui.InputEvent) bool {
									if ev.Kind == ui.InputScroll {
										if ev.DY < 0 {
											app.zoomIn()
											return true
										} else if ev.DY > 0 {
											app.zoomOut()
											return true
										}
									}
									if ev.Kind == ui.InputZoom {
										if ev.Scale > 1.0 {
											app.zoomIn()
											return true
										} else if ev.Scale < 1.0 {
											app.zoomOut()
											return true
										}
									}
									return false
								})

								px, py, over := imgElem.PointerPosition()
								if over && app.previewWidth > 0 && app.previewHeight > 0 && app.origWidth > 0 && app.origHeight > 0 {
									origX := int(float64(px) * float64(app.origWidth) / float64(app.previewWidth))
									origY := int(float64(py) * float64(app.origHeight) / float64(app.previewHeight))

									cfg, _ := app.parseConfig()
									cfg.OnlyInROI = false
									crops := calculateCrops(app.origWidth, app.origHeight, cfg)
									foundTile := false
									for _, crop := range crops {
										if origX >= crop.Bounds.Min.X && origX < crop.Bounds.Max.X &&
											origY >= crop.Bounds.Min.Y && origY < crop.Bounds.Max.Y {
											foundTile = true
											strokeKept, strokeHit := app.tileStrokeDecision(crop.Bounds)
											statusText := "保留切片"
											if !strokeKept {
												if strokeHit {
													statusText = "框选排除 (红色打X)"
												} else {
													statusText = "保留框之外自动排除 (红色打X)"
												}
											} else if strokeHit {
												statusText = "框选保留"
											}
											baseW := app.basePreview.Bounds().Dx()
											baseH := app.basePreview.Bounds().Dy()
											if baseW > 0 && baseH > 0 {
												baseScaleX := float64(baseW) / float64(app.origWidth)
												baseScaleY := float64(baseH) / float64(app.origHeight)
												baseRect := image.Rect(
													int(float64(crop.Bounds.Min.X)*baseScaleX),
													int(float64(crop.Bounds.Min.Y)*baseScaleY),
													int(float64(crop.Bounds.Max.X)*baseScaleX),
													int(float64(crop.Bounds.Max.Y)*baseScaleY),
												)
												m := computeTileMetrics(app.basePreview, baseRect, cfg)
												if m.IsFiltered && strokeKept {
													statusText = "质量剔除: " + m.FilterReason
												}
												app.hoveredTileInfo = fmt.Sprintf("切片 [第 %d 行, 第 %d 列] | 像素范围:[%d,%d - %d,%d] | 均值亮度:%.0f | 标准差:%.1f | 清晰度:%.1f | 组织比:%.0f%% | 判定: %s",
													crop.Row+1, crop.Col+1, crop.Bounds.Min.X, crop.Bounds.Min.Y, crop.Bounds.Max.X, crop.Bounds.Max.Y,
													m.MeanLum, m.Variance, m.LaplacianVar, m.ForegroundRatio*100, statusText)
											}
											break
										}
									}
									if !foundTile {
										app.hoveredTileInfo = fmt.Sprintf("大图像素坐标: X=%d, Y=%d", origX, origY)
									}
								}

								// 1. Polygon point placement when polygon ROI is selected
								if (app.activeTab == TabManualROI || (app.activeTab == TabBatchSlice && app.onlyInROI)) && app.roiShapeMode == "任意多边形/套索" {
									if imgElem.Clicked() && over {
										if app.previewWidth > 0 && app.previewHeight > 0 && app.origWidth > 0 && app.origHeight > 0 {
											origX := int(float64(px) * float64(app.origWidth) / float64(app.previewWidth))
											origY := int(float64(py) * float64(app.origHeight) / float64(app.previewHeight))
											app.polygonPoints = append(app.polygonPoints, image.Point{X: origX, Y: origY})
											app.statusMessage = fmt.Sprintf("已采集多边形顶点 #%d: (%d, %d)", len(app.polygonPoints), origX, origY)
											app.refreshPreview()
										}
									}
								}

								// 2. 批量切图模式的画布手势：仅在侧栏开启框选工具后，拖拽录入框选笔迹，松开时无位移则按单击切换单片
								if app.activeTab == TabBatchSlice && app.strokeToolEnabled && !app.onlyInROI && !app.spacePan && !app.panning &&
									app.previewWidth > 0 && app.previewHeight > 0 && app.origWidth > 0 && app.origHeight > 0 {
									if imgElem.Pressed() {
										if !app.strokeDragging {
											if over {
												app.strokeDragging = true
												app.strokeStartX = px
												app.strokeStartY = py
												app.strokeCurX = px
												app.strokeCurY = py
											}
										} else {
											app.strokeCurX = px
											app.strokeCurY = py
											app.refreshPreview()
										}
									} else if app.strokeDragging {
										app.strokeDragging = false
										app.applyStrokeSelection(px, py)
									}
								}

								// 3. Interactive rectangular ROI drag selection
								if (app.activeTab == TabManualROI || (app.activeTab == TabBatchSlice && app.onlyInROI)) && app.roiShapeMode != "任意多边形/套索" {
									isPressed := imgElem.Pressed()
									if isPressed {
										if !app.isDragging && over {
											app.isDragging = true
											app.dragStartX = px
											app.dragStartY = py
										} else if app.isDragging {
											renderScaleX := float64(app.previewWidth) / float64(app.origWidth)
											renderScaleY := float64(app.previewHeight) / float64(app.origHeight)
											if renderScaleX <= 0 {
												renderScaleX = 1.0
											}
											if renderScaleY <= 0 {
												renderScaleY = 1.0
											}
											x1 := int(float64(app.dragStartX) / renderScaleX)
											y1 := int(float64(app.dragStartY) / renderScaleY)
											x2 := int(float64(px) / renderScaleX)
											y2 := int(float64(py) / renderScaleY)

											if x1 > x2 {
												x1, x2 = x2, x1
											}
											if y1 > y2 {
												y1, y2 = y2, y1
											}

											app.roiMinX = x1
											app.roiMinY = y1
											app.roiMaxX = x2
											app.roiMaxY = y2
											app.roiActive = true
											app.updateROIStrings()
											app.refreshPreview()
										}
									} else if app.isDragging {
										app.isDragging = false
										app.updateROIStrings()
										app.refreshPreview()
									}
								}
							})

							// 2. Isolated Floating Mini-Map HUD at Bottom-Left (never scales with image zoom)
							if app.showMiniMap && app.miniMapBitmap != nil {
								ui.Box(c).Absolute().Left(16).Bottom(16).Children(func() {
									ui.Column(c).Padding(6, 6).Background(ui.RGBA(18, 22, 28, 230)).Border(1, ui.RGBA(70, 95, 125, 230)).Radius(8).Children(func() {
										ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
											ui.Text(c, "🗺 鸟瞰小地图").FontSize(11).Bold().TextColor(ui.RGB(140, 185, 235)).Grow(1)
											if ui.Button(c, "✕").Padding(1, 6).FontSize(10).Clicked() {
												app.showMiniMap = false
												app.refreshMiniMap()
												if app.win != nil {
													app.win.Invalidate()
												}
											}
										})
										miniImgElem := ui.Image(c, app.miniMapBitmap).Cursor(ui.CursorPointer)
										if px, py, over := miniImgElem.PointerPosition(); over && miniImgElem.Clicked() {
											if app.previewWidth > 0 && app.previewHeight > 0 {
												w, h := 1280, 900
												if app.win != nil {
													w, h = app.win.Size()
												}
												availW := float64(w - 400)
												availH := float64(h - 200)
												miniW, miniH := app.miniMapBitmap.Size()
												if miniW > 0 && miniH > 0 {
													ratioX := float64(px) / float64(miniW)
													ratioY := float64(py) / float64(miniH)
													app.canvasScroll.X = float32(ratioX*float64(app.previewWidth) - availW/2)
													app.canvasScroll.Y = float32(ratioY*float64(app.previewHeight) - availH/2)
													if app.canvasScroll.X < 0 {
														app.canvasScroll.X = 0
													}
													if app.canvasScroll.Y < 0 {
														app.canvasScroll.Y = 0
													}
													app.refreshMiniMap()
													if app.win != nil {
														app.win.Invalidate()
													}
												}
											}
										}
									})
								})
							}
						})
					} else {
						// Elegant Centered Placeholder View
						ui.Column(c).Grow(1).Fill().Center().Gap(14).Children(func() {
							if app.placeholderBitmap != nil {
								ui.Image(c, app.placeholderBitmap)
							}
							ui.Text(c, "尚未加载图像").FontSize(18).Bold().TextAlign(ui.Center)
							ui.Text(c, "点击下方按钮选择文件夹，或直接拖拽图片文件夹到此窗口").FontSize(13).TextColor(ui.RGB(130, 140, 155)).TextAlign(ui.Center)
							nui.Button(c.Key("empty-select-dir"), t, "选择原图目录...", nui.ButtonOptions{
								Variant: nui.Soft, Color: nui.Primary, Leading: lucide.FolderOpen(),
							}).OnClick(func() { app.selectInputDir() })
							ui.Text(c, "支持格式: TIFF · PNG · JPG · WEBP · BMP").FontSize(11).TextColor(ui.RGB(160, 170, 185)).TextAlign(ui.Center)
						})
					}
				})

				if app.sidebarVisible {
					// Vertical Divider separating left viewport and right sidebar
					nui.Separator(c.Key("sidebar-divider"), t, nui.SeparatorOptions{Vertical: true})

					// Right: 参数配置面板
					ui.Scroll(c).WidthPercent(34).MinWidth(280).MaxWidth(380).FillHeight().TrackScroll(&app.sidebarScroll).Padding(14, 18).Children(func() {
						switch app.activeTab {
						case TabBatchSlice:
							app.renderBatchConfigView(c, t)
						case TabManualROI:
							app.renderManualROIConfigView(c, t)
						case TabStitching:
							app.renderStitchingConfigView(c, t)
						}
					})
				}
			})
		}

		nui.Separator(c.Key("bottom-separator"), t, nui.SeparatorOptions{})

		// 4. 执行按钮、任务进度与状态提示
		progress := app.progress.Snapshot()
		ui.Column(c).Padding(10, 16).Gap(8).Children(func() {
			ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
				if progress.IsRunning {
					nui.Button(c.Key("stop-task"), t, "终止切图任务", nui.ButtonOptions{
						Variant: nui.Solid, Color: nui.Error, Leading: lucide.CircleStop(),
					}).OnClick(func() { app.stopTask() })
					statusStr := fmt.Sprintf("正在切分处理中: %d / %d 张原图 | 已产生 %d 个切片...",
						progress.ProcessedFiles, progress.TotalFiles, progress.TotalTiles)
					ui.Text(c, statusStr).TextColor(t.Warning).FontWeight(600)
					if progress.TotalFiles > 0 {
						nui.Progress(c.Key("task-progress"), t, float64(progress.ProcessedFiles), nui.ProgressOptions{
							Label: "切图任务进度", Max: nui.Set(float64(progress.TotalFiles)), Color: nui.Primary,
						}).Width(180)
					}
				} else {
					switch app.activeTab {
					case TabBatchSlice:
						nui.Button(c.Key("estimate-tiles"), t, "预估切图数量", nui.ButtonOptions{
							Variant: nui.Outline, Color: nui.Neutral, Leading: lucide.Calculator(),
						}).OnClick(func() { app.estimateTiles() })
						nui.Button(c.Key("start-batch"), t, "开始批量切图", nui.ButtonOptions{
							Variant: nui.Solid, Color: nui.Primary, Leading: lucide.Play(),
						}).OnClick(func() { app.startBatchSlicing() })
					case TabManualROI:
						nui.Button(c.Key("crop-current"), t, "裁剪保存当前单图选区", nui.ButtonOptions{
							Variant: nui.Solid, Color: nui.Primary, Leading: lucide.Scissors(),
						}).OnClick(func() { app.cropCurrentROI() })
						nui.Button(c.Key("batch-roi"), t, "以此选区批量切所有图片", nui.ButtonOptions{
							Variant: nui.Outline, Color: nui.Neutral, Leading: lucide.Play(),
						}).OnClick(func() { app.startBatchSlicing() })
					case TabStitching:
						nui.Button(c.Key("start-stitching"), t, "开始大图反向还原拼接", nui.ButtonOptions{
							Variant: nui.Solid, Color: nui.Primary, Leading: lucide.Combine(),
						}).OnClick(func() { app.startStitching() })
					}

					ui.Text(c, "┆").TextColor(t.Border)

					if app.activeTab == TabGallery {
						if app.selectedGalleryIdx >= 0 && app.selectedGalleryIdx < len(app.galleryFiles) {
							info := fmt.Sprintf("切片 %d / %d · %s", app.selectedGalleryIdx+1, len(app.galleryFiles), middleTruncate(filepath.Base(app.galleryFiles[app.selectedGalleryIdx]), 48))
							ui.Text(c, info).FontSize(11).TextColor(t.Muted).SingleLine()
						}
					} else if app.hoveredTileInfo != "" {
						ui.Text(c, app.hoveredTileInfo).FontSize(11).TextColor(t.Info).FontWeight(600).SingleLine()
					} else if app.origWidth > 0 && app.origHeight > 0 {
						dimInfo := fmt.Sprintf("原图尺寸: %d × %d 像素 (显示: %.1f%%) · 滚轮光标缩放 · 空格拖拽平移 · F1 快捷键", app.origWidth, app.origHeight, app.zoomScale*100)
						ui.Text(c, dimInfo).FontSize(11).TextColor(t.Muted).SingleLine()
					}
				}
			})

			if app.statusMessage != "" {
				nui.Alert(c.Key("status-alert"), t, nui.AlertOptions{
					Title:       app.statusMessage,
					Color:       nui.Info,
					Variant:     nui.Subtle,
					Icon:        lucide.Info(),
					Orientation: nui.Set(nui.Horizontal),
					Actions: func() {
						nui.Button(c.Key("copy-status"), t, "复制", nui.ButtonOptions{
							Variant: nui.Ghost, Color: nui.Neutral, Size: nui.SM, Leading: lucide.Clipboard(),
						}).OnClick(func() {
							_ = mygo.Clipboard.Write(transfer.TextData(app.statusMessage))
						})
					},
				})
			}
		})

		nui.Modal(c.Key("shortcut-help"), t, &app.showHelp, "快捷键速查", func(mt nui.Theme) {
			app.renderShortcutHelp(c, mt)
		}).OnShortcut(0, ui.KeyF1, func() { app.showHelp = false })
	})
}

// renderShortcutHelp 用 NuxtUI 卡片集中列出画布快捷键，F1 打开或关闭。
func (app *CutterApp) renderShortcutHelp(c *ui.Context, t nui.Theme) {
	nui.Card(c.Key("help-card"), t, nui.CardOptions{
		Variant:     nui.Soft,
		Title:       "画布与工具快捷键",
		Description: "在图像预览区按下快捷键即可执行对应操作。",
	}, func() {
		ui.Column(c).Gap(6).Children(func() {
			for _, line := range []string{
				"滚轮 / = / -  ：以光标为中心缩放",
				"0  ：适应窗口",
				"1  ：100% 原始比例",
				"WASD / 方向键  ：平移画布 (64 像素)",
				"空格 + 拖拽  ：自由平移画布",
				"Esc  ：取消正在进行的图像加载",
				"F1  ：打开 / 关闭本速查面板",
				"左键拖拽  ：框选工具开启时画框批量保留 / 排除，关闭时平移画布",
				"单击切片  ：框选工具开启时切换该切片去留",
				"X  ：切换框选模式 (保留框内 / 排除框内)",
				"Ctrl+Z  ：撤销最后一笔框选 (选区页为撤销多边形顶点)",
			} {
				ui.Text(c, line).FontSize(t.FontSize).TextColor(t.Text)
			}
		})
	})
	ui.Row(c).Gap(8).Children(func() {
		nui.Button(c.Key("help-close"), t, "关闭", nui.ButtonOptions{
			Variant: nui.Solid, Color: nui.Primary,
		}).OnClick(func() { app.showHelp = false })
	})
}

func (app *CutterApp) numberField(c *ui.Context, t nui.Theme, id, label string, value *string, minusDelta, plusDelta, minVal, maxVal int) {
	nui.FormField(c.Key(id+"-field"), t, nui.FormFieldOptions{
		Label: label,
		Help:  fmt.Sprintf("可输入数值，范围 %d - %d", minVal, maxVal),
	}, func(inner nui.Theme) {
		nui.FieldGroup(c.Key(id+"-group"), inner, nui.FieldGroupOptions{}, []nui.FieldGroupItem{
			{ID: id + "-minus", Build: func(c *ui.Context, t nui.Theme) ui.Element {
				return nui.Button(c.Key(id+"-minus"), t, "", nui.ButtonOptions{
					Variant: nui.Outline, Color: nui.Neutral, Leading: lucide.Minus(), AccessibleLabel: "减小" + label,
				}).OnClick(func() { app.adjustIntStr(value, minusDelta, minVal, maxVal) })
			}},
			{ID: id + "-value", Build: func(c *ui.Context, t nui.Theme) ui.Element {
				return nui.Input(c.Key(id+"-value"), t, value, nui.InputOptions{
					OnChange: func(string) { app.refreshPreview() },
				}).Grow(1)
			}},
			{ID: id + "-plus", Build: func(c *ui.Context, t nui.Theme) ui.Element {
				return nui.Button(c.Key(id+"-plus"), t, "", nui.ButtonOptions{
					Variant: nui.Outline, Color: nui.Neutral, Leading: lucide.Plus(), AccessibleLabel: "增大" + label,
				}).OnClick(func() { app.adjustIntStr(value, plusDelta, minVal, maxVal) })
			}},
		}).FillWidth()
	})
}

func (app *CutterApp) renderBatchConfigView(c *ui.Context, t nui.Theme) {
	ui.Column(c).Gap(10).Children(func() {
		ui.Text(c, "切分模式与尺寸规格").FontSize(t.FontSize + 1).FontWeight(600).TextColor(t.Highlighted)

		nui.FormField(c.Key("slice-mode-field"), t, nui.FormFieldOptions{Label: "切图模式"}, func(inner nui.Theme) {
			nui.Select(c.Key("slice-mode"), inner, &app.sliceModeStr, app.selectState("sliceMode"), nui.SelectOptions{
				OnChange: func() { app.refreshPreview() },
			}).FillWidth()
		})
		nui.FormField(c.Key("step-size-field"), t, nui.FormFieldOptions{Label: "微调步长", Help: "点击加减按钮时每次变更的像素数"}, func(inner nui.Theme) {
			nui.Select(c.Key("step-size"), inner, &app.valStepSizeStr, app.selectState("stepSize"), nui.SelectOptions{}).FillWidth()
		})

		if app.sliceModeStr == "滑动窗口切分" {
			stepDelta := app.getStepSize()
			app.numberField(c, t, "tile-width", "切片宽度", &app.tileWidthStr, -stepDelta, stepDelta, 32, 16384)
			app.numberField(c, t, "tile-height", "切片高度", &app.tileHeightStr, -stepDelta, stepDelta, 32, 16384)

			nui.FormField(c.Key("overlap-unit-field"), t, nui.FormFieldOptions{Label: "重叠单位"}, func(inner nui.Theme) {
				nui.Select(c.Key("overlap-unit"), inner, &app.overlapUnitStr, app.selectState("overlapUnit"), nui.SelectOptions{
					OnChange: func() {
						// 切换单位时换算数值，保持实际重叠量不变，不重新解释旧数字。
						tw, _ := strconv.Atoi(app.tileWidthStr)
						th, _ := strconv.Atoi(app.tileHeightStr)
						if tw <= 0 {
							tw = 512
						}
						if th <= 0 {
							th = 512
						}
						ox, _ := strconv.Atoi(app.overlapXStr)
						oy, _ := strconv.Atoi(app.overlapYStr)
						if app.overlapUnitStr == "百分比 (%)" {
							app.overlapXStr = strconv.Itoa(min(95, max(0, int(math.Round(float64(ox)*100/float64(tw))))))
							app.overlapYStr = strconv.Itoa(min(95, max(0, int(math.Round(float64(oy)*100/float64(th))))))
						} else {
							app.overlapXStr = strconv.Itoa(int(math.Round(float64(tw) * float64(ox) / 100)))
							app.overlapYStr = strconv.Itoa(int(math.Round(float64(th) * float64(oy) / 100)))
						}
						app.refreshPreview()
					},
				}).FillWidth()
			})

			isPct := app.overlapUnitStr == "百分比 (%)"
			overlapStep := stepDelta
			unitLabel := "px"
			maxOverlap := 8192
			if isPct {
				overlapStep = 5
				unitLabel = "%"
				maxOverlap = 95
			}
			app.numberField(c, t, "overlap-x", "横向重叠 ("+unitLabel+")", &app.overlapXStr, -overlapStep, overlapStep, 0, maxOverlap)
			app.numberField(c, t, "overlap-y", "纵向重叠 ("+unitLabel+")", &app.overlapYStr, -overlapStep, overlapStep, 0, maxOverlap)
			if cfg, err := app.parseConfig(); err != nil {
				ui.Text(c, err.Error()).TextColor(t.Error)
			} else {
				ui.Text(c, fmt.Sprintf("有效步进：横向 %d px，纵向 %d px", cfg.TileWidth-cfg.OverlapX, cfg.TileHeight-cfg.OverlapY)).TextColor(t.Muted)
			}
		} else {
			app.numberField(c, t, "grid-rows", "等分行数", &app.gridRowsStr, -1, 1, 1, 100)
			app.numberField(c, t, "grid-cols", "等分列数", &app.gridColsStr, -1, 1, 1, 100)
		}

		nui.FormField(c.Key("edge-mode-field"), t, nui.FormFieldOptions{Label: "边缘处理"}, func(inner nui.Theme) {
			nui.Select(c.Key("edge-mode"), inner, &app.edgeModeStr, app.selectState("edgeMode"), nui.SelectOptions{
				OnChange: func() { app.refreshPreview() },
			}).FillWidth()
		})

		nui.Separator(c.Key("batch-sep-1"), t, nui.SeparatorOptions{})

		ui.Text(c, "多尺度金字塔切片 (可选)").FontSize(t.FontSize + 1).FontWeight(600).TextColor(t.Highlighted)
		nui.Checkbox(c.Key("scale-100"), t, &app.multiScale100, nui.CheckboxOptions{Label: "100% 原始细节", OnChange: func(bool) { app.refreshPreview() }})
		nui.Checkbox(c.Key("scale-50"), t, &app.multiScale50, nui.CheckboxOptions{Label: "50% 中景", OnChange: func(bool) { app.refreshPreview() }})
		nui.Checkbox(c.Key("scale-25"), t, &app.multiScale25, nui.CheckboxOptions{Label: "25% 全景", OnChange: func(bool) { app.refreshPreview() }})
		ui.Text(c, "勾选多尺度时，切片将在输出目录按分级子文件夹(scale_1.0x / scale_0.5x 等)分别保存").FontSize(t.FontSize - 1).TextColor(t.Muted)

		nui.Separator(c.Key("batch-sep-2"), t, nui.SeparatorOptions{})

		ui.Text(c, "智能内容质量过滤").FontSize(t.FontSize + 1).FontWeight(600).TextColor(t.Highlighted)

		nui.Switch(c.Key("filter-blank"), t, &app.filterBlank, nui.SwitchOptions{
			Label: "过滤空白 / 纯单色背景切片", OnChange: func(bool) { app.refreshPreview() },
		})
		if app.filterBlank {
			nui.FormField(c.Key("blank-threshold"), t, nui.FormFieldOptions{Label: fmt.Sprintf("单色占比: %.0f%%", app.blankThreshold*100)}, func(inner nui.Theme) {
				nui.Slider(c.Key("blank-threshold-slider"), inner, &app.blankThreshold, nui.SliderOptions{
					Min: nui.Set(0.5), Max: nui.Set(1.0), Step: 0.01, OnChange: func(float64) { app.refreshPreview() },
				}).FillWidth()
			})
		}
		nui.Switch(c.Key("filter-variance"), t, &app.filterVariance, nui.SwitchOptions{
			Label: "过滤低纹理平坦切片 (灰度标准差)", OnChange: func(bool) { app.refreshPreview() },
		})
		if app.filterVariance {
			nui.FormField(c.Key("min-variance"), t, nui.FormFieldOptions{Label: fmt.Sprintf("最小标准差: %.1f", app.minVariance)}, func(inner nui.Theme) {
				nui.Slider(c.Key("min-variance-slider"), inner, &app.minVariance, nui.SliderOptions{
					Min: nui.Set(1.0), Max: nui.Set(50.0), Step: 0.5, OnChange: func(float64) { app.refreshPreview() },
				}).FillWidth()
			})
		}
		nui.Switch(c.Key("filter-laplacian"), t, &app.filterLaplacianBlur, nui.SwitchOptions{
			Label: "过滤对焦虚焦模糊切片 (拉普拉斯梯度)", OnChange: func(bool) { app.refreshPreview() },
		})
		if app.filterLaplacianBlur {
			nui.FormField(c.Key("min-laplacian"), t, nui.FormFieldOptions{Label: fmt.Sprintf("清晰度阈值: %.0f", app.minLaplacianVar)}, func(inner nui.Theme) {
				nui.Slider(c.Key("min-laplacian-slider"), inner, &app.minLaplacianVar, nui.SliderOptions{
					Min: nui.Set(5.0), Max: nui.Set(150.0), Step: 1, OnChange: func(float64) { app.refreshPreview() },
				}).FillWidth()
			})
		}
		nui.Switch(c.Key("filter-foreground"), t, &app.filterForeground, nui.SwitchOptions{
			Label: "过滤载玻片空白背景 (大津生物组织比)", OnChange: func(bool) { app.refreshPreview() },
		})
		if app.filterForeground {
			nui.FormField(c.Key("min-foreground"), t, nui.FormFieldOptions{Label: fmt.Sprintf("组织占比: %.0f%%", app.minForegroundRatio*100)}, func(inner nui.Theme) {
				nui.Slider(c.Key("min-foreground-slider"), inner, &app.minForegroundRatio, nui.SliderOptions{
					Min: nui.Set(0.05), Max: nui.Set(0.90), Step: 0.01, OnChange: func(float64) { app.refreshPreview() },
				}).FillWidth()
			})
		}

		nui.Separator(c.Key("batch-sep-3"), t, nui.SeparatorOptions{})

		ui.Text(c, "自选区域与切片控制").FontSize(t.FontSize + 1).FontWeight(600).TextColor(t.Highlighted)

		nui.Switch(c.Key("single-only"), t, &app.singleImageOnly, nui.SwitchOptions{
			Label: "仅处理当前预览图片 (只切单张)",
			OnChange: func(bool) {
				app.saveConfig()
				if app.singleImageOnly {
					app.statusMessage = "已开启单张切图: 预估与开始切图只处理左侧当前显示的图片"
				} else {
					app.statusMessage = "已关闭单张切图: 将处理输入目录中的全部图片"
				}
			},
		})
		ui.Text(c, "勾选后「预估切图数量」与「开始批量切图」只处理左侧当前显示的这张图片，其余跳过").FontSize(t.FontSize - 1).TextColor(t.Muted)

		nui.Switch(c.Key("stroke-tool"), t, &app.strokeToolEnabled, nui.SwitchOptions{
			Label: "启用框选工具 (左键拖拽画框批量保留/排除)",
			OnChange: func(bool) {
				app.saveConfig()
				if app.strokeToolEnabled {
					app.statusMessage = "框选工具已启用: 在图上按住拖拽画框，松开后按当前模式批量处理框内切片"
				} else {
					app.statusMessage = "框选工具已关闭: 左键拖拽恢复为平移画布"
				}
			},
		})

		if app.strokeToolEnabled {
			nui.FormField(c.Key("stroke-mode-field"), t, nui.FormFieldOptions{Label: "框选模式"}, func(inner nui.Theme) {
				nui.Select(c.Key("stroke-mode"), inner, &app.strokeMode, app.selectState("strokeMode"), nui.SelectOptions{
					OnChange: func() {
						app.saveConfig()
						app.statusMessage = "框选模式已切换: " + app.strokeMode
					},
				}).FillWidth()
			})
			nui.Button(c.Key("undo-stroke"), t, "撤销上一笔", nui.ButtonOptions{
				Variant: nui.Outline, Color: nui.Neutral, Leading: lucide.Undo(),
			}).OnClick(func() {
				if app.undoStroke() {
					app.saveConfig()
					app.statusMessage = "已撤销最后一笔框选"
				}
				app.refreshPreview()
			})
			ui.Text(c, "提示: 在左侧大图上按住左键拖拽画框，松开后框内切片按当前模式处理，图上不保留框选标记；单击单片切换去留。关闭本开关后左键拖拽恢复为平移画布。").FontSize(t.FontSize - 1).TextColor(t.Muted)
		}

		nui.Switch(c.Key("only-in-roi"), t, &app.onlyInROI, nui.SwitchOptions{
			Label: "仅在选区范围内切分 (ROI区域限定)", OnChange: func(bool) { app.refreshPreview() },
		})

		if app.onlyInROI {
			nui.FormField(c.Key("roi-shape-field"), t, nui.FormFieldOptions{Label: "选区形态"}, func(inner nui.Theme) {
				nui.Select(c.Key("roi-shape"), inner, &app.roiShapeMode, app.selectState("roiShape"), nui.SelectOptions{
					OnChange: func() { app.refreshPreview() },
				}).FillWidth()
			})
			if app.roiShapeMode == "任意多边形/套索" {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					nui.Badge(c.Key("batch-poly-count"), t, fmt.Sprintf("多边形顶点: %d 个", len(app.polygonPoints)), nui.BadgeOptions{Color: nui.Warning, Variant: nui.Soft})
					nui.Button(c.Key("batch-clear-poly"), t, "清空顶点", nui.ButtonOptions{Variant: nui.Ghost, Color: nui.Neutral}).OnClick(func() {
						app.polygonPoints = nil
						app.refreshPreview()
					})
				})
				ui.Text(c, "提示: 在左侧大图上点击鼠标左键标定顶点(>=3点自动闭合)").FontSize(t.FontSize - 1).TextColor(t.Muted)
			}
		}

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			strokes := app.currentStrokes()
			if len(strokes) > 0 {
				keepCount := 0
				for _, s := range strokes {
					if s.Keep {
						keepCount++
					}
				}
				nui.Badge(c.Key("stroke-count"), t, fmt.Sprintf("框选笔迹: 保留 %d 笔 / 排除 %d 笔", keepCount, len(strokes)-keepCount), nui.BadgeOptions{Color: nui.Success, Variant: nui.Soft})
				nui.Button(c.Key("clear-strokes"), t, "清除全部框选", nui.ButtonOptions{
					Variant: nui.Ghost, Color: nui.Error, Leading: lucide.Trash(),
				}).OnClick(func() {
					app.clearStrokes()
					app.saveConfig()
					app.statusMessage = "已清除当前图片的全部框选"
					app.refreshPreview()
				})
			} else {
				ui.Text(c, "当前图片没有框选笔迹").TextColor(t.Muted)
			}
		})

		if app.roiActive && app.roiShapeMode != "任意多边形/套索" {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("选区: [%d,%d] - [%d,%d]", app.roiMinX, app.roiMinY, app.roiMaxX, app.roiMaxY)).TextColor(t.Warning)
				nui.Button(c.Key("clear-roi-rect"), t, "清除选区框", nui.ButtonOptions{Variant: nui.Ghost, Color: nui.Neutral}).OnClick(func() {
					app.roiActive = false
					app.updateROIStrings()
					app.refreshPreview()
				})
			})
		}

		ui.Text(c, "操作提示: 开启框选工具后，在图上按住拖拽画框即按当前框选模式批量保留或排除框内切片（不在图上保留框选标记）；单击单片切换去留 (绿色边框为框选保留，红框红X为排除)；X 切换框选模式，Ctrl+Z 撤销上一笔；关闭框选工具后左键拖拽平移画布；勾选 ROI 后可拖拽选框或点击绘制多边形。").FontSize(t.FontSize - 1).TextColor(t.Muted)

		nui.Separator(c.Key("batch-sep-4"), t, nui.SeparatorOptions{})

		ui.Text(c, "导出格式设置").FontSize(t.FontSize + 1).FontWeight(600).TextColor(t.Highlighted)
		nui.FormField(c.Key("output-format-field"), t, nui.FormFieldOptions{Label: "图片格式"}, func(inner nui.Theme) {
			nui.Select(c.Key("output-format"), inner, &app.outputFormatStr, app.selectState("outputFormat"), nui.SelectOptions{}).FillWidth()
		})
		if app.outputFormatStr == "JPG" {
			nui.FormField(c.Key("jpeg-quality-field"), t, nui.FormFieldOptions{Label: fmt.Sprintf("质量: %.0f", app.jpegQuality)}, func(inner nui.Theme) {
				nui.Slider(c.Key("jpeg-quality-slider"), inner, &app.jpegQuality, nui.SliderOptions{
					Min: nui.Set(float64(50)), Max: nui.Set(float64(100)), Step: 1,
				}).FillWidth()
			})
		}
	})
}

func (app *CutterApp) renderManualROIConfigView(c *ui.Context, t nui.Theme) {
	ui.Column(c).Gap(10).Children(func() {
		ui.Text(c, "交互式框选选区").FontSize(t.FontSize + 1).FontWeight(600).TextColor(t.Highlighted)

		nui.FormField(c.Key("manual-roi-shape-field"), t, nui.FormFieldOptions{Label: "选区形态"}, func(inner nui.Theme) {
			nui.Select(c.Key("manual-roi-shape"), inner, &app.roiShapeMode, app.selectState("manualRoiShape"), nui.SelectOptions{
				OnChange: func() { app.refreshPreview() },
			}).FillWidth()
		})

		if app.roiShapeMode == "任意多边形/套索" {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				nui.Badge(c.Key("manual-poly-count"), t, fmt.Sprintf("多边形顶点: %d 个", len(app.polygonPoints)), nui.BadgeOptions{Color: nui.Warning, Variant: nui.Soft})
				nui.Button(c.Key("manual-clear-poly"), t, "清空多边形顶点", nui.ButtonOptions{
					Variant: nui.Ghost, Color: nui.Neutral, Leading: lucide.Trash(),
				}).OnClick(func() {
					app.polygonPoints = nil
					app.refreshPreview()
				})
			})
			ui.Text(c, "提示: 在左侧大图上点击鼠标左键可依次标定多边形顶点，达到3点及以上将自动闭合形成裁切多边形；多边形外区域输出为透明（JPG 格式为黑色背景）。").FontSize(t.FontSize - 1).TextColor(t.Muted)
		} else {
			ui.Text(c, "在左侧图像预览区域按住鼠标左键拖拽，即可绘制目标裁切框。").TextColor(t.Muted)

			if app.roiActive {
				nui.Separator(c.Key("manual-roi-sep"), t, nui.SeparatorOptions{})
				ui.Text(c, "当前选区坐标与范围:").FontWeight(600)

				nui.FormField(c.Key("roi-x-field"), t, nui.FormFieldOptions{Label: "起点 X"}, func(inner nui.Theme) {
					nui.Input(c.Key("roi-x"), inner, &app.roiXStr, nui.InputOptions{
						OnChange: func(string) { app.applyROIFromStrings() },
					}).FillWidth()
				})
				nui.FormField(c.Key("roi-y-field"), t, nui.FormFieldOptions{Label: "起点 Y"}, func(inner nui.Theme) {
					nui.Input(c.Key("roi-y"), inner, &app.roiYStr, nui.InputOptions{
						OnChange: func(string) { app.applyROIFromStrings() },
					}).FillWidth()
				})
				nui.FormField(c.Key("roi-w-field"), t, nui.FormFieldOptions{Label: "宽度 W"}, func(inner nui.Theme) {
					nui.Input(c.Key("roi-w"), inner, &app.roiWStr, nui.InputOptions{
						OnChange: func(string) { app.applyROIFromStrings() },
					}).FillWidth()
				})
				nui.FormField(c.Key("roi-h-field"), t, nui.FormFieldOptions{Label: "高度 H"}, func(inner nui.Theme) {
					nui.Input(c.Key("roi-h"), inner, &app.roiHStr, nui.InputOptions{
						OnChange: func(string) { app.applyROIFromStrings() },
					}).FillWidth()
				})

				nui.Button(c.Key("clear-current-roi"), t, "清除当前框选", nui.ButtonOptions{
					Variant: nui.Outline, Color: nui.Neutral, Leading: lucide.Trash(),
				}).OnClick(func() {
					app.roiActive = false
					app.updateROIStrings()
					app.refreshPreview()
				})
			} else {
				ui.Text(c, "当前尚未选定区域，请在左侧预览图拖拽选框。").TextColor(t.Dimmed)
			}
		}

		nui.Separator(c.Key("manual-format-sep"), t, nui.SeparatorOptions{})

		ui.Text(c, "导出格式设置").FontSize(t.FontSize + 1).FontWeight(600).TextColor(t.Highlighted)
		nui.FormField(c.Key("manual-format-field"), t, nui.FormFieldOptions{Label: "保存格式"}, func(inner nui.Theme) {
			nui.Select(c.Key("manual-output-format"), inner, &app.outputFormatStr, app.selectState("manualOutputFormat"), nui.SelectOptions{}).FillWidth()
		})
		if app.outputFormatStr == "JPG" {
			nui.FormField(c.Key("manual-jpeg-field"), t, nui.FormFieldOptions{Label: fmt.Sprintf("质量: %.0f", app.jpegQuality)}, func(inner nui.Theme) {
				nui.Slider(c.Key("manual-jpeg-slider"), inner, &app.jpegQuality, nui.SliderOptions{
					Min: nui.Set(float64(50)), Max: nui.Set(float64(100)), Step: 1,
				}).FillWidth()
			})
		}
	})
}

func (app *CutterApp) renderStitchingConfigView(c *ui.Context, t nui.Theme) {
	nui.Card(c.Key("stitch-card"), t, nui.CardOptions{
		Variant:     nui.Soft,
		Title:       "离散切片按倍率拼接",
		Description: "根据 manifest.json 按源图和缩放倍率分别拼接，输出对应尺寸的 PNG；切片缺失或无法读取时会报告错误。",
	}, func() {
		ui.Column(c).Gap(10).Children(func() {
			nui.Button(c.Key("select-manifest"), t, "选择清单 manifest.json", nui.ButtonOptions{
				Variant: nui.Soft, Color: nui.Primary, Leading: lucide.FolderOpen(),
			}).OnClick(func() { app.selectManifestFile() })
			manifestDisplay := app.manifestPath
			if manifestDisplay == "" {
				manifestDisplay = "未选择清单文件"
			}
			ui.Text(c, manifestDisplay).TextColor(t.Muted)

			nui.Separator(c.Key("stitch-sep"), t, nui.SeparatorOptions{})

			nui.Button(c.Key("stitch-output-dir"), t, "指定拼接输出目录", nui.ButtonOptions{
				Variant: nui.Soft, Color: nui.Neutral, Leading: lucide.Folder(),
			}).OnClick(func() { app.selectOutputDir() })
			outDisplay := app.outputDir
			if outDisplay == "" {
				outDisplay = "默认原切片目录/stitched_output"
			}
			ui.Text(c, outDisplay).TextColor(t.Muted)
		})
	})
}

func main() {
	configureUpdates()
	startUpdateCleanup()
	app := &CutterApp{
		activeTab:           TabBatchSlice,
		sliceModeStr:        "等分网格切分",
		tileWidthStr:        "512",
		tileHeightStr:       "512",
		overlapXStr:         "64",
		overlapYStr:         "64",
		overlapUnitStr:      "像素 (px)",
		valStepSizeStr:      "16",
		selectionStrokes:    make(map[string][]SelectionStroke),
		strokeMode:          "保留框内",
		gridRowsStr:         "4",
		gridColsStr:         "4",
		edgeModeStr:         "回溯对齐 (保持尺寸)",
		filterBlank:         true,
		blankThreshold:      0.95,
		filterVariance:      false,
		minVariance:         10.0,
		filterLaplacianBlur: false,
		minLaplacianVar:     35.0,
		filterForeground:    false,
		minForegroundRatio:  0.20,
		multiScale100:       true,
		multiScale50:        false,
		multiScale25:        false,
		showHeatmap:         false,
		heatmapMetric:       "纹理方差",
		roiShapeMode:        "矩形框选",
		showMiniMap:         true,
		outputFormatStr:     "PNG",
		jpegQuality:         90,
		zoomScale:           1.0,
		zoomStr:             "适应窗口",
		showGridOverlay:     true,
		sidebarVisible:      true,
		nuConfig:            nui.DefaultApp(),
		navTab:              "batch",
		selectStates:        make(map[string]*nui.SelectState[string]),
		statusMessage:       "就绪：请选择原图文件夹或直接拖拽图片文件夹到窗口",
	}
	app.placeholderBitmap = generatePlaceholderBitmap()
	app.loadConfig()
	app.initSelectOptions()

	if len(os.Args) > 1 {
		p := os.Args[1]
		info, err := os.Stat(p)
		if err == nil {
			if info.IsDir() {
				app.loadDirectory(p)
			} else {
				app.loadDirectory(filepath.Dir(p))
			}
		}
	}

	mygo.Use(updater.New(updater.Options{
		Icon:     appIconPNG,
		Language: "zh-Hans",
	}))

	mygo.App.SetName("ImageTileCutter")
	mygo.App.SetLanguages(nui.SupportedLocales()...)
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		if app.win != nil {
			app.win.Show()
			app.win.Focus()
			if len(args) > 0 {
				p := args[0]
				info, err := os.Stat(p)
				if err == nil {
					if info.IsDir() {
						app.loadDirectory(p)
					} else {
						app.loadDirectory(filepath.Dir(p))
					}
				}
			}
		}
	})

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		app.quitting = true
		app.saveConfig()
	})
	mygo.App.WhenReady(func() {
		initW := 1280
		initH := 860
		disp := mygo.Screen.PrimaryDisplay()
		if wa := disp.WorkArea; wa.Width > 0 && wa.Height > 0 {
			if initW > wa.Width-40 {
				initW = wa.Width - 40
			}
			if initH > wa.Height-60 {
				initH = wa.Height - 60
			}
			if initW < 720 {
				initW = wa.Width
			}
			if initH < 520 {
				initH = wa.Height
			}
		}

		app.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "ImageTileCutter · 大图切片与交互裁剪工具",
			Width:     initW,
			Height:    initH,
			MinWidth:  720,
			MinHeight: 520,
			Content:   ui.View(app.view),
		})
		_ = app.win.SetIcon(appIconPNG)
		app.watchDPI()
		app.win.Center()

		app.setupTray()

		hasNotifiedTray := false
		app.win.OnClose(func(e *mygo.CloseEvent) {
			if !app.quitting {
				e.PreventDefault()
				app.win.Hide()
				if !hasNotifiedTray {
					hasNotifiedTray = true
					_ = mygo.NewNotification(mygo.NotificationOptions{
						Title: "ImageTileCutter 已转入后台",
						Body:  "程序已最小化至系统托盘继续运行。如需彻底退出，请右键托盘图标选择退出。",
					}).Show()
				}
			}
		})

		app.win.OnResize(func() {
			if (app.zoomStr == "适应窗口" || app.zoomStr == "自适应窗口") && app.origWidth > 0 && app.origHeight > 0 {
				app.setZoom("适应窗口")
			}
		})

		app.win.OnFileDrop(func(e *mygo.FileDropEvent) {
			if len(e.Paths) > 0 {
				p := e.Paths[0]
				info, err := os.Stat(p)
				if err == nil {
					if info.IsDir() {
						app.loadDirectory(p)
					} else {
						app.loadDirectory(filepath.Dir(p))
					}
				}
			}
		})
	})

	mygo.App.OnWindowAllClosed(func() {})

	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
}
