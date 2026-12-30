// rihtim-desktop is the local stack's desktop app: the services and where each runs, their logs,
// environments and builds, and the configuration, over the same operations as the rihtim CLI.
package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	goruntime "runtime"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/desktop"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/ownengine"
	"github.com/chtcngz/rihtim/internal/pet"
	"github.com/chtcngz/rihtim/internal/report"
)

//go:embed all:frontend
var assets embed.FS

// The window icon on Linux; on Windows the executable's, from winres (README.md); on macOS the .app
// bundle's (icons/). All made by icons/make.py.
//
//go:embed winres/icon.png
var icon []byte

// The tray's own, in 16 to 64 pixels: its anchor takes the state's color (tray_systray.go).
//
//go:embed winres/icon-tray.png
var trayPNG []byte

// Set by the release build.
var version = "dev"

func main() {
	// Run once before the engine is set up, to see whether this computer lets it (ownengine.TryHelper).
	if len(os.Args) == 2 && os.Args[1] == ownengine.TryFlag {
		return
	}
	// The helper of Rıhtım's own Docker engine is this program too, without a window (ownengine.go).
	if len(os.Args) == 2 && os.Args[1] == ownengine.HelperFlag {
		report.Start(report.HelperLog, version)
		if err := ownengine.RunHelper(version, desktop.Installed); err != nil {
			fatal(err)
		}
		slog.Info("ended")
		applog.Close()
		return
	}
	// The AI's reading tools are this program too, over its input and output (ai.go).
	if len(os.Args) == 3 && os.Args[1] == aiToolsFlag {
		ownengine.UsePath()
		if err := serveAITools(os.Args[2]); err != nil {
			fatal(err)
		}
		return
	}
	names, crash := report.Start(report.WindowLog, version)
	defer applog.Close()
	ownengine.UsePath()
	frontend, err := fs.Sub(assets, "frontend")
	if err != nil {
		fatal(err)
	}
	app := NewApp()
	app.diag.names, app.diag.crash = names, crash
	app.settings = loadSettings() // before the page is served: it opens with them (saved.go)
	// The theme the window opens with, as last chosen (appearance.js): no flash of the other one.
	theme, background := windows.Dark, darkWindow(app.settings.Palette)
	switch app.settings.Theme {
	case "light":
		theme, background = windows.Light, &options.RGBA{R: 243, G: 245, B: 248, A: 255}
	case "system":
		theme = windows.SystemDefault
	}
	err = wails.Run(&options.App{
		Title:            "Rıhtım",
		Width:            1320,
		Height:           840,
		MinWidth:         980,
		MinHeight:        620,
		BackgroundColour: background,
		// The page draws its own title bar, as IntelliJ IDEA does (frontend/titlebar.js): no system frame
		// on Windows and Linux; macOS keeps its traffic lights over the page's top-left corner.
		Frameless: goruntime.GOOS != "darwin",
		AssetServer: &assetserver.Options{
			Assets: frontend,
			Middleware: func(next http.Handler) http.Handler {
				return app.savedHandler(pet.Handler(docker.StreamHandler(app.collector, next)))
			},
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		// With the tray's icon there, closing the window hides it (tray.go).
		OnBeforeClose: app.beforeClose,
		Bind:          []any{app},
		// An error a call ends with, as the window shows it.
		ErrorFormatter: callFailed,
		Logger:         wailsLog{},
		// What Wails tells of itself below this has every call's answer in it.
		LogLevel: logger.INFO, LogLevelProduction: logger.INFO,
		// A second start brings the open window forward instead of a second app on the same stack.
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "rihtim-desktop-7a3d91c2",
			OnSecondInstanceLaunch: app.secondInstance,
		},
		Windows: &windows.Options{Theme: theme},
		Mac:     &mac.Options{TitleBar: mac.TitleBarHidden()},
		Linux:   &linux.Options{ProgramName: "rihtim", Icon: icon},
	})
	if err != nil {
		fatal(err)
	}
}

// fatal ends the program. A program with a window has no console to say why on: the log has it.
func fatal(err error) {
	slog.Error("cannot go on", "err", err)
	applog.Close()
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
