package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/app"
	"vsgo/internal/transport"
)

func main() {
	a := app.New()
	// Smoke-run convenience: VSGO_PROJECT=/path/to/dir opens it at startup.
	if dir := os.Getenv("VSGO_PROJECT"); dir != "" {
		if lt, err := transport.NewLocal(dir); err == nil {
			a.OpenProjectSoon(lt)
		}
	}
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "vsgo",
			Width:     1280,
			Height:    800,
			MinWidth:  640,
			MinHeight: 400,
			StateKey:  "main",
			// No system title bar (it doubled our own): the view draws
			// the classic VS Code title bar, the native window controls
			// sit over its right end, and it drags the window.
			TitleBarStyle: mygo.TitleBarHidden,
			Content:       ui.View(a.View),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
