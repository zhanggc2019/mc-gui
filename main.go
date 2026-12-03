package main

import (
	"context"
	_ "embed"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed resources/icon.png
var logoPNG []byte

// main opens the native workspace and restores an encrypted connection when present.
func main() {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	logo, err := ui.DecodeBitmap(logoPNG)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	profile, profileErr := profilePath()
	app := &nativeApp{
		store: &Storage{mcPath: filepath.Join(filepath.Dir(exe), "mc.exe")},
		ctx:   ctx, logo: logo, profile: profile, remember: profileErr == nil,
		sort: ui.SortOrder{Column: "size", Descending: true},
	}
	mygo.App.WhenReady(func() {
		app.window = mygo.NewWindow(mygo.WindowOptions{
			Title: "MC GUI · MinIO 客户端", Width: 1260, Height: 830, MinWidth: 900, MinHeight: 660,
			Content: ui.View(app.view),
		})
		app.window.OnClosed(cancel)
		app.window.SetWindowButtonsTheme(mygo.ThemeLight)
		if err := app.window.SetIcon(logoPNG); err != nil {
			log.Print(err)
		}
		configureWindowClose(app.window)
		app.restore()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
