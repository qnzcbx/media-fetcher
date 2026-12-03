package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"media-fetcher/internal/desktop"
)

func main() {
	if os.Getenv("MEDIA_FETCHER_ALLOW_MULTI_INSTANCE") != "1" && !mygo.App.RequestSingleInstanceLock() {
		return
	}

	svc, err := desktop.NewDesktopService()
	if err != nil {
		log.Fatalf("Failed to start desktop service: %v", err)
	}

	mygo.Bind(svc)
	if err := desktop.RegisterLocalViewerProtocol(svc); err != nil {
		log.Fatalf("Failed to register local viewer: %v", err)
	}
	svc.RegisterAppLifecycleHooks()
	mygo.App.OnSecondInstance(func([]string, string) {
		svc.ShowMainWindow()
	})

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           desktop.AppDisplayName,
			Width:           960,
			Height:          680,
			MinWidth:        800,
			MinHeight:       600,
			BackgroundColor: "light-dark(#f8f9fa, #202427)",
			StateKey:        "main",
			URL:             "/",
		})
		svc.SetWindow(win)
		if err := svc.InitTray(); err != nil {
			log.Printf("System tray unavailable: %v", err)
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
