// Command merry-desktop is the desktop app: a main window that shows and cleans
// up what is in the engine, and a tray icon that also runs the engine VM where
// the app has one (Windows).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/tricknotes/merry-desktop/frontend"
	"github.com/tricknotes/merry-desktop/internal/appinfo"
	"github.com/tricknotes/merry-desktop/internal/applog"
	"github.com/tricknotes/merry-desktop/internal/appservice"
	"github.com/tricknotes/merry-desktop/internal/core"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/language"
	"github.com/tricknotes/merry-desktop/internal/settings"
	"github.com/tricknotes/merry-desktop/internal/ui/icons"
	"github.com/tricknotes/merry-desktop/internal/vm"
)

// refreshInterval is how often the tray re-reads the VM status, to notice
// changes made outside the app (for example `wsl --shutdown`).
const refreshInterval = 10 * time.Second

// memoryCheckEvery is how many refreshes pass between memory pressure checks
// (I-07): once a minute.
const memoryCheckEvery = 6

// sleepingLabel is shown instead of "running" while the engine is stopped for
// being idle (F-06).
var sleepingLabel = i18n.Lazy("休止中(docker コマンドで再開)", "Sleeping (any docker command wakes it)")

var statusLabels = map[vm.Status]i18n.Phrase{
	vm.StatusStopped:  i18n.Lazy("停止中", "Stopped"),
	vm.StatusStarting: i18n.Lazy("起動中", "Starting"),
	vm.StatusRunning:  i18n.Lazy("稼働中", "Running"),
	vm.StatusError:    i18n.Lazy("異常", "Error"),
}

// engineName is the VM to drive. MERRY_ENGINE_NAME overrides it, which lets a
// VM made by scripts/phase0/wsl2 (phase0-engine) be used before F-10 exists.
func engineName() string {
	if name := os.Getenv("MERRY_ENGINE_NAME"); name != "" {
		return name
	}
	return appinfo.EngineName
}

// autostartArg marks a launch at user login (F-05). Such a launch also starts
// the VM, so that `docker` works right after login without opening the tray.
const autostartArg = "--autostart"

func main() {
	launchedAtLogin := flag.Bool(autostartArg[2:], false, "launched at user login; also start the VM")
	flag.Parse()

	configDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	cacheDir, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		log.Fatal(err)
	}
	logDir := filepath.Join(cacheDir, appinfo.ID, "logs")
	logger, logWriter := applog.New()
	slog.SetDefault(logger)
	// macOS has no VM of its own (it uses the engine the user has).
	backend := newBackend()
	var controller *core.Controller
	if backend != nil {
		controller = core.NewController(backend, logger)
	}
	store := &settings.Store{Path: filepath.Join(configDir, appinfo.ID, "settings.json")}
	saved, loadErr := store.Load()
	language.Use(saved.Language)
	var app *application.App
	service := appservice.New(controller, store, func(name string, data any) {
		if app != nil {
			app.Event.Emit(name, data)
		}
	})

	options := host.Options{DataDir: filepath.Join(configDir, appinfo.ID), Log: logger}
	if controller != nil {
		options.OwnVM = engineName()
		if e, ok := backend.(interface{ HostEndpoint() string }); ok {
			options.OwnAddress = e.HostEndpoint
		}
	}
	board := host.NewManager(options)
	service.Board = board
	service.Envs = host.NewEnvs(options)
	service.History = host.NewHistory(board)
	if loadErr == nil {
		board.Prefer(saved.Endpoint)
	}

	if home, err := os.UserHomeDir(); err == nil {
		// Not Documents: that folder is often synced (OneDrive), and backups
		// can be large.
		service.BackupDir = filepath.Join(home, appinfo.DisplayName, "volume-backups")
	}

	services := []application.Service{application.NewService(service)}
	var notifier *notifications.NotificationService
	if controller != nil { // only the VM has something to notify about
		notifier = notifications.New()
		services = append(services, application.NewService(notifier))
	}
	// A second launch asks for the main window; served once it exists.
	secondLaunch := make(chan struct{}, 1)
	app = application.New(application.Options{
		Name:     appinfo.DisplayName,
		Services: services,
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(frontend.Dist),
		},
		// One app per user: a second one would fight over the named pipe and
		// the engine-agent session. Launching it again opens the window of
		// the running one instead (the new process exits inside New).
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: appinfo.ID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				logger.Info("second launch: showing the window")
				select {
				case secondLaunch <- struct{}{}:
				default: // one request is already waiting
				}
			},
		},
		// Stay in the tray when the windows close; only Quit exits.
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		Linux:   application.LinuxOptions{DisableQuitOnLastWindowClosed: true},
	})

	// Only the first instance gets here: now the log file can be opened.
	if logFile, err := logWriter.OpenFile(logDir); err != nil {
		logger.Warn("log file", "err", err)
	} else {
		defer logFile.Close()
	}

	openMain, _ := singleWindow(app, i18n.Lazy(appinfo.DisplayName, appinfo.DisplayName), application.WebviewWindowOptions{
		Name: "main", Width: 1180, Height: 780, MinWidth: 720, MinHeight: 480, URL: "/",
	})
	openSettings, renameSettings := singleWindow(app, i18n.Lazy(appinfo.DisplayName+" - VM の設定", appinfo.DisplayName+" - VM settings"), application.WebviewWindowOptions{
		Name: "settings", Width: 460, Height: 720, URL: "/settings.html?window",
	})
	openSetup, renameSetup := singleWindow(app, i18n.Lazy(appinfo.DisplayName+" - セットアップ", appinfo.DisplayName+" - Setup"), application.WebviewWindowOptions{
		Name: "setup", Width: 480, Height: 560, URL: "/setup.html?window",
	})

	go func() {
		for range secondLaunch {
			application.InvokeAsync(openMain)
		}
	}()

	// VM operations block (Start waits for the engine), so run them off the UI thread.
	run := func(op func(context.Context)) {
		go op(context.Background())
	}

	tray := app.SystemTray.New()
	menu := app.NewMenu()
	// What is on the screen already gets its text again when the language changes.
	relabel := []func(){renameSettings, renameSetup}
	labelled := func(add func(string) *application.MenuItem, ja, en string) *application.MenuItem {
		label := i18n.Lazy(ja, en)
		item := add(label.String())
		relabel = append(relabel, func() { item.SetLabel(label.String()) })
		return item
	}
	labelled(menu.Add, "開く", "Open").OnClick(func(*application.Context) { openMain() })
	menu.AddSeparator()
	statusItem := menu.Add("").SetEnabled(false)
	setTray := func(status vm.Status, label, message string) {
		tray.SetIcon(icons.Tray(status))
		tooltip := appinfo.DisplayName + ": " + label
		if message != "" {
			tooltip += "\n" + message
		}
		tray.SetTooltip(tooltip)
		statusItem.SetLabel(i18n.T("状態: ", "Status: ") + label)
	}
	var showState func()
	if controller != nil {
		startItem := labelled(menu.Add, "VM を起動", "Start VM").OnClick(func(*application.Context) { run(controller.Start) })
		stopItem := labelled(menu.Add, "VM を停止", "Stop VM").OnClick(func(*application.Context) { run(controller.Stop) })
		restartItem := labelled(menu.Add, "VM を再起動", "Restart VM").OnClick(func(*application.Context) { run(controller.Restart) })
		menu.AddSeparator()
		labelled(menu.Add, "VM のセットアップ...", "Set up VM...").OnClick(func(*application.Context) { openSetup() })
		labelled(menu.Add, "VM の設定", "VM settings").OnClick(func(*application.Context) { openSettings() })
		labelled(menu.Add, "診断レポートを作成", "Create diagnostic report").OnClick(func(*application.Context) {
			go writeDiagnostics(app, controller, service, logDir, logger)
		})
		refreshTray := func(s core.Snapshot) {
			label := statusLabels[s.Status]
			if s.Status == vm.StatusRunning && s.Sleeping {
				label = sleepingLabel
			}
			setTray(s.Status, i18n.T("VM は", "VM: ")+label.String(), s.Message)
			startItem.SetEnabled(s.Status == vm.StatusStopped || s.Status == vm.StatusError)
			stopItem.SetEnabled(s.Status == vm.StatusRunning || s.Status == vm.StatusError)
			restartItem.SetEnabled(s.Status == vm.StatusRunning || s.Status == vm.StatusError)
			menu.Update()
		}
		refreshTray(controller.Snapshot())
		controller.OnChange(refreshTray)
		// Notices (such as a slow bind mount) also reach docker compose users, who
		// do not see the warnings the docker CLI prints.
		controller.OnNotice(func(msg string) {
			err := notifier.SendNotification(notifications.NotificationOptions{
				ID: fmt.Sprintf("notice-%d", time.Now().UnixNano()), Title: appinfo.DisplayName, Body: msg,
			})
			if err != nil {
				logger.Warn("notification", "err", err)
			}
		})
		showState = func() { refreshTray(controller.Snapshot()) }
	} else {
		setTray(vm.StatusStopped, i18n.T("接続していません", "Not connected"), "")
		showState = func() {
			if e := board.Engine(context.Background()); e.Connected {
				setTray(vm.StatusRunning, i18n.T(e.Endpoint.Name+" に接続中", "Connected to "+e.Endpoint.Name), "")
			} else {
				setTray(vm.StatusStopped, i18n.T("接続していません", "Not connected"), "")
			}
			menu.Update()
		}
	}
	autostartItem := labelled(func(s string) *application.MenuItem { return menu.AddCheckbox(s, false) }, "ログイン時に起動", "Start at login")
	autostartItem.OnClick(func(ctx *application.Context) {
		item := ctx.ClickedMenuItem()
		if err := setAutostart(app, item.Checked()); err != nil {
			logger.Error("autostart", "err", err)
			item.SetChecked(!item.Checked())
			menu.Update()
		}
	})
	menu.AddSeparator()
	labelled(menu.Add, "終了", "Quit").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
	service.OnLanguage = func() {
		for _, f := range relabel {
			f()
		}
		menu.Update()
		go showState() // it may have to connect
	}

	if enabled, err := app.Autostart.IsEnabled(); err == nil {
		autostartItem.SetChecked(enabled)
		menu.Update()
	} else {
		logger.Warn("autostart status", "err", err)
	}

	// Start the background work once the app is up, so that windows can be opened.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		if !*launchedAtLogin {
			openMain()
		}
		go board.Watch(context.Background(), func() {
			app.Event.Emit(appservice.EventBoard, nil)
			if controller == nil {
				showState()
			}
		})
		if controller != nil {
			go backgroundLoop(service, logger, *launchedAtLogin)
		}
	})
	// macOS: a click on the Dock icon when all windows are closed.
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { openMain() })

	err = app.Run()
	service.CloseShells()
	if err != nil {
		log.Fatal(err)
	}
}

// setAutostart registers or removes the login item (HKCU\...\Run on Windows).
func setAutostart(app *application.App, enabled bool) error {
	if !enabled {
		return app.Autostart.Disable()
	}
	return app.Autostart.EnableWithOptions(application.AutostartOptions{
		Identifier: appinfo.ID,
		Arguments:  []string{autostartArg},
	})
}

// singleWindow returns a function that shows the window, creating it on first
// use and again after it was closed (windows are destroyed on close), and one
// that sets its title again.
func singleWindow(app *application.App, title i18n.Phrase, opts application.WebviewWindowOptions) (show, rename func()) {
	var (
		mu     sync.Mutex
		window *application.WebviewWindow
	)
	show = func() {
		mu.Lock()
		defer mu.Unlock()
		if window != nil {
			window.Show()
			window.Focus()
			return
		}
		o := opts
		o.Title = title.String()
		if screen := app.Screen.GetPrimary(); screen != nil && screen.WorkArea.Width > 0 {
			// Title bar and taskbar must stay in sight on a small screen.
			o.Width = min(o.Width, screen.WorkArea.Width)
			o.Height = min(o.Height, screen.WorkArea.Height)
		}
		w := app.Window.NewWithOptions(o)
		w.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
			mu.Lock()
			defer mu.Unlock()
			window = nil
		})
		window = w
	}
	rename = func() {
		mu.Lock()
		defer mu.Unlock()
		if window != nil {
			window.SetTitle(title.String())
		}
	}
	return show, rename
}

// backgroundLoop loads the settings, starts the VM after login (F-05) and keeps
// the tray status fresh. The VM is optional: the main window leads to its
// setup when no engine is found.
func backgroundLoop(service *appservice.Service, logger *slog.Logger, launchedAtLogin bool) {
	ctx := context.Background()
	controller, store := service.Controller, service.Settings
	if saved, err := store.Load(); err != nil {
		logger.Warn("load settings", "err", err)
	} else {
		if err := controller.ApplySavedIntegrations(ctx, saved.Integrations); err != nil {
			logger.Warn("apply integrations", "err", err)
		}
		if saved.ContainerCA {
			if err := controller.SetContainerCA(ctx, true); err != nil {
				logger.Warn("container CA", "err", err)
			}
		}
		if err := controller.SetIdleStop(ctx, saved.IdleStop()); err != nil {
			logger.Warn("idle stop", "err", err)
		}
	}
	if err := controller.LoadResources(ctx); err != nil {
		logger.Warn("load resources", "err", err)
	}
	needSetup, err := controller.NeedsSetup(ctx)
	if err != nil {
		logger.Warn("check setup", "err", err)
	}
	controller.Refresh(ctx)
	if launchedAtLogin && !needSetup && controller.Snapshot().Status == vm.StatusStopped {
		controller.Start(ctx)
	}
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()
	for i := 1; ; i++ {
		<-ticker.C
		controller.Refresh(ctx)
		if i%memoryCheckEvery == 0 {
			controller.CheckMemory(ctx)
			appservice.SyncNetwork(ctx, service, logger) // VPN connected or left (C-2)
			if s, err := store.Load(); err == nil && s.AutoCleanupEnabled() {
				controller.MaybeAutoCleanup(ctx) // runs at most once a day
			}
		}
	}
}

// writeDiagnostics writes the diagnostic report (F-14) to the Downloads folder
// and shows it in the file manager.
func writeDiagnostics(app *application.App, controller *core.Controller, service *appservice.Service, logDir string, logger *slog.Logger) {
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, "Downloads", fmt.Sprintf("%s-diagnostics-%s.zip", appinfo.ID, time.Now().Format("20060102-150405")))
	registries, _ := service.Registries()
	err := controller.WriteDiagnostics(context.Background(), path, core.DiagnosticsInput{
		AppLogDir: logDir, SettingsPath: service.Settings.Path, Registries: registries,
	})
	if err != nil {
		logger.Error("diagnostics", "err", err)
		app.Dialog.Error().SetTitle(i18n.T("診断レポート", "Diagnostic report")).SetMessage(i18n.T("作成できませんでした: ", "Could not create it: ") + err.Error()).Show()
		return
	}
	logger.Info("diagnostics written", "path", path)
	if err := app.Env.OpenFileManager(path, true); err != nil {
		app.Dialog.Info().SetTitle(i18n.T("診断レポート", "Diagnostic report")).SetMessage(i18n.T("作成しました: ", "Created: ") + path).Show()
	}
}
