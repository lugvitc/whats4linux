package cmd

import (
	"fmt"
	"io/fs"

	apiPkg "github.com/lugvitc/whats4linux/api"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/server"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/urfave/cli"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
)

func run(assets fs.FS) cli.ActionFunc {
	// Create an instance of the app structure
	api := apiPkg.New()

	// Create application with options
	return func(ctx *cli.Context) error {
		cfg, err := gtkConfigFrom(ctx)
		if err != nil {
			return cli.NewExitError(fmt.Sprintf("%s: %v", APP_NAME, err), exitUsage)
		}
		if cfg.scenario != "" {
			return exitErr(runFake(cfg))
		}

		// Real backend: still the Wails UI until the GTK UI is wired to it.
		// Load settings inside the action so the file handle stays open for
		// the whole app lifetime. Doing this in run() itself closed the file
		// (via the deferred CloseSettings) before wails.Run even started,
		// silently breaking every SaveSettings call.
		store.LoadSettings()
		defer store.CloseSettings()

		return wails.Run(&options.App{
			Title:  misc.APP_NAME,
			Width:  1024,
			Height: 768,
			AssetServer: &assetserver.Options{
				Assets:  assets,
				Handler: server.NewAssetFileServer(),
			},
			BackgroundColour: &options.RGBA{R: 27, G: 38, B: 54, A: 1},
			OnStartup:        api.Startup,
			OnShutdown:       api.Shutdown,
			SingleInstanceLock: &options.SingleInstanceLock{
				UniqueId:               misc.APP_ID,
				OnSecondInstanceLaunch: api.OnSecondInstanceLaunch,
			},
			Bind: []any{
				api,
			},
			Linux: &linux.Options{
				WindowIsTranslucent: false,
				// Software rendering avoids WebKitGTK GPU-process crashes across
				// mixed Mesa/NVIDIA/Wayland setups.
				WebviewGpuPolicy: linux.WebviewGpuPolicyNever,
				ProgramName:      APP_NAME,
			},
		})
	}
}
