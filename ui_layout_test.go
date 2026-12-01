package main

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	nui "github.com/josexy/nuxt-ui-go/ui"
)

func TestSmallWindowNavigationAndHelp(t *testing.T) {
	for _, size := range [][2]int{{720, 520}, {960, 720}, {1280, 860}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			app := &CutterApp{
				activeTab: TabBatchSlice, navTab: "batch", sidebarVisible: true,
				nuConfig: nui.DefaultApp(), selectStates: make(map[string]*nui.SelectState[string]),
				sliceModeStr: "等分网格切分", gridRowsStr: "4", gridColsStr: "4",
				valStepSizeStr: "16", edgeModeStr: "回溯对齐 (保持尺寸)",
				outputFormatStr: "PNG", roiShapeMode: "矩形框选", multiScale100: true,
				blankThreshold: 0.95, jpegQuality: 90, zoomScale: 1, zoomStr: "适应窗口",
				selectedGalleryIdx: -1,
			}
			app.initSelectOptions()
			tester := ui.NewTester(app.view, size[0], size[1])
			tester.SetLocale("zh-Hans")
			assertVisible := func(label string) {
				t.Helper()
				r, ok := tester.Find(label)
				if !ok {
					info, found := tester.Access(label)
					r, ok = info.Bounds, found
				}
				if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > float32(size[0])+1 || r.Y+r.H > float32(size[1])+1 {
					t.Fatalf("%s 没有完整显示：%+v，存在=%v", label, r, ok)
				}
			}
			for _, tc := range []struct {
				label string
				tab   int
				id    string
			}{{"反向还原拼接", TabStitching, "stitch"}, {"交互框选裁剪", TabManualROI, "roi"}, {"切片画廊抽检", TabGallery, "gallery"}, {"批量智能切图", TabBatchSlice, "batch"}} {
				assertVisible(tc.label)
				if err := tester.Click(tc.label); err != nil {
					t.Fatal(err)
				}
				if app.activeTab != tc.tab || app.navTab != tc.id {
					t.Fatalf("导航状态未同步：%d %q", app.activeTab, app.navTab)
				}
			}
			assertVisible("快捷键")
			if err := tester.Click("快捷键"); err != nil {
				t.Fatal(err)
			}
			assertVisible("快捷键速查")
			assertVisible("关闭快捷键速查")
			tester.Key(0, ui.KeyEscape)
			if app.showHelp {
				t.Fatal("Esc 没有关闭帮助弹窗")
			}
		})
	}
}
