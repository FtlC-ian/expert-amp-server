package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/FtlC-ian/expert-amp-server/internal/api"
	"github.com/FtlC-ian/expert-amp-server/internal/apidocs"
	"github.com/FtlC-ian/expert-amp-server/internal/config"
	"github.com/FtlC-ian/expert-amp-server/internal/display"
	"github.com/FtlC-ian/expert-amp-server/internal/fanpolicy"
	"github.com/FtlC-ian/expert-amp-server/internal/font"
	"github.com/FtlC-ian/expert-amp-server/internal/menudebug"
	"github.com/FtlC-ian/expert-amp-server/internal/monitoring"
	"github.com/FtlC-ian/expert-amp-server/internal/protocol"
	"github.com/FtlC-ian/expert-amp-server/internal/rawpassthrough"
	"github.com/FtlC-ian/expert-amp-server/internal/runtime"
	"github.com/FtlC-ian/expert-amp-server/internal/serial"
	"github.com/FtlC-ian/expert-amp-server/internal/server"
	"github.com/FtlC-ian/expert-amp-server/internal/transport"
)

//go:embed web
var webFS embed.FS

var (
	Version   = "dev"
	Commit    = ""
	BuildDate = ""
	Channel   = "dev"
)

const defaultMenuReportCollectorURL = "https://expert-amp-menu-reports.sociallabs.workers.dev/v1/menu-reports"

func main() {
	addr := flag.String("addr", ":8088", "listen address")
	configPath := flag.String("config", "config/expert-amp-server.json", "path to local runtime config")
	pollInterval := flag.Duration("poll-interval", 200*time.Millisecond, "snapshot poll interval")
	lcdFlagDebug := flag.Bool("lcd-flag-debug", false, "log changes in unknown GetLCD flag bits for protocol investigation")
	collectorURL := flag.String("menu-report-collector-url", menuReportCollectorURL(), "HTTPS endpoint for consented sanitized menu reports (empty disables uploads)")
	flag.Parse()

	if err := runPlatform(func(ctx context.Context) error {
		return runContext(ctx, *addr, *configPath, *pollInterval, *lcdFlagDebug, *collectorURL)
	}); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, errSignalStop) {
		log.Fatal(err)
	}
}

func menuReportCollectorURL() string {
	if value := strings.TrimSpace(os.Getenv("EXPERT_AMP_MENU_REPORT_COLLECTOR_URL")); value != "" {
		return value
	}
	return defaultMenuReportCollectorURL
}

var errRestart = errors.New("restart requested")
var errSignalStop = errors.New("signal-driven stop")

func serviceExitDecision(stopping bool, err error) (bool, uint32) {
	if stopping || errors.Is(err, errSignalStop) || err == nil {
		return false, 0
	}
	return true, 1
}

func runContext(parent context.Context, addr, configPath string, pollInterval time.Duration, lcdFlagDebug bool, collectorURL string) error {
	cfg, err := config.NewManager(configPath, addr)
	if err != nil {
		return err
	}
	var uploader server.MenuDebugUploader
	if strings.TrimSpace(collectorURL) != "" {
		uploader, err = server.NewMenuReportHTTPUploader(collectorURL, nil)
		if err != nil {
			return err
		}
	}

	baseCtx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()

	handler, snapshot, poller, serialSource, requestRestart, rawPassthroughController := newServerWithUploader(cfg, pollInterval, stop, uploader, lcdFlagDebug)

	srv := &http.Server{
		Addr:    snapshot.Settings.ListenAddress,
		Handler: handler,
	}

	ctx := requestRestart.attach(baseCtx)

	if serialSource != nil {
		serialSource.Start(ctx)
		defer func() {
			if err := serialSource.Stop(); err != nil {
				log.Printf("serial stop: %v", err)
			}
		}()
		log.Printf("live serial ingest started on %s", snapshot.Settings.SerialPort)
	}

	if rawPassthroughController != nil {
		go func() {
			if err := rawPassthroughController.Start(ctx); err != nil {
				log.Printf("raw serial passthrough stopped: %v", err)
			}
		}()
	}

	go func() {
		if err := poller.Run(ctx); err != nil && err != context.Canceled {
			log.Printf("snapshot poller stopped: %v", err)
		}
	}()

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("http shutdown failed: %v", err)
		}
	}()

	log.Printf("expert-amp-server %s starting (commit=%s buildDate=%s channel=%s)", Version, Commit, BuildDate, Channel)
	log.Printf("expert-amp-server server listening on %s (config: %s)", srv.Addr, snapshot.Path)
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		<-shutdownDone
	}
	return requestRestart.exitError(baseCtx, err)
}

type restartSignal struct {
	ch chan struct{}
}

func (r *restartSignal) exitError(parent context.Context, err error) error {
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if parent.Err() != nil {
		return errSignalStop
	}
	if r.requested() {
		return errRestart
	}
	return err
}

func newRestartSignal() *restartSignal {
	return &restartSignal{ch: make(chan struct{}, 1)}
}

func (r *restartSignal) request(context.Context) error {
	go func() {
		// Let the HTTP handler return its JSON response before the process starts
		// graceful shutdown. Without this small deferral, clients can observe an
		// empty reply even though systemd restarts the service correctly.
		time.Sleep(250 * time.Millisecond)
		select {
		case r.ch <- struct{}{}:
		default:
		}
	}()
	return nil
}

func (r *restartSignal) requested() bool {
	select {
	case <-r.ch:
		select {
		case r.ch <- struct{}{}:
		default:
		}
		return true
	default:
		return false
	}
}

func (r *restartSignal) attach(parent context.Context) context.Context {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		select {
		case <-parent.Done():
		case <-r.ch:
			cancel()
		}
	}()
	return ctx
}

func newServer(cfg *config.Manager, pollInterval time.Duration, stop context.CancelFunc, lcdFlagDebugOpt ...bool) (http.Handler, config.Snapshot, *runtime.Poller, *runtime.SerialSource, *restartSignal) {
	handler, snapshot, poller, serialSource, signal, _ := newServerWithUploader(cfg, pollInterval, stop, nil, lcdFlagDebugOpt...)
	return handler, snapshot, poller, serialSource, signal
}

func newServerWithUploader(cfg *config.Manager, pollInterval time.Duration, stop context.CancelFunc, uploader server.MenuDebugUploader, lcdFlagDebugOpt ...bool) (http.Handler, config.Snapshot, *runtime.Poller, *runtime.SerialSource, *restartSignal, *rawpassthrough.Controller) {
	lcdFlagDebug := false
	if len(lcdFlagDebugOpt) > 0 {
		lcdFlagDebug = lcdFlagDebugOpt[0]
	}
	signal := newRestartSignal()
	snapshot := cfg.Get()
	rom := font.Builtin()
	demoState := display.DemoState()
	altState := display.DemoStateAlt()
	fixtures := loadFixtures(demoState)

	telemetry := protocol.TelemetryFromDisplayState(fixtures.States["home"], "fixture:home")
	telemetry.Confidence = "fixture-derived"
	telemetry.Notes = append([]string{"fixture default mirrors current captured home screen"}, telemetry.Notes...)

	store := runtime.NewStore(runtime.Snapshot{
		State:     fixtures.States["home"],
		Telemetry: telemetry,
		Frame:     fixtures.Frames["home"],
		FrameKind: "home",
		Source:    "fixture:home",
		Sequence:  1,
		UpdatedAt: time.Now().UTC(),
	})

	var source runtime.Source
	statusState := runtime.NewStatusState(api.Status{})
	var serialSource *runtime.SerialSource

	if snapshot.Settings.SerialPort != "" && snapshot.Settings.PollingMode != string(config.PollingModeOff) {
		defaults := runtime.DefaultSerialSourceConfig(snapshot.Settings.SerialPort)
		serialCfg := runtime.SerialSourceConfig{
			Port:                      snapshot.Settings.SerialPort,
			BaudRate:                  snapshot.Settings.SerialBaudRate,
			ReadTimeout:               time.Duration(snapshot.Settings.SerialReadTimeoutMs) * time.Millisecond,
			ReadSize:                  512,
			PollingMode:               snapshot.Settings.PollingMode,
			PollInterval:              time.Duration(snapshot.Settings.PollIntervalMs) * time.Millisecond,
			DisplayPollEnabled:        snapshot.Settings.DisplayPollingEnabled,
			DisplayPollInterval:       time.Duration(snapshot.Settings.PollIntervalMs) * time.Millisecond,
			DisplayPollFrameHex:       defaults.DisplayPollFrameHex,
			StatusPollCommandEnabled:  snapshot.Settings.StatusPollCommandEnabled,
			StatusPollCommandInterval: time.Duration(snapshot.Settings.PollIntervalMs) * time.Millisecond,
			StatusPollCommandFrameHex: defaults.StatusPollCommandFrameHex,
			AssertDTR:                 snapshot.Settings.SerialAssertDTR,
			AssertRTS:                 snapshot.Settings.SerialAssertRTS,
			LCDFlagDebug:              lcdFlagDebug,
			PollingModeFn: func() string {
				return cfg.Get().Settings.PollingMode
			},
			DisplayPollEnabledFn: func() bool {
				return cfg.Get().Settings.DisplayPollingEnabled
			},
			StatusPollEnabledFn: func() bool {
				settings := cfg.Get().Settings
				return settings.StatusPollingEnabled && settings.StatusPollCommandEnabled
			},
			TemperatureUnitFn: func() string {
				return cfg.Get().Settings.AmplifierTemperatureUnit
			},
		}
		serialSource = runtime.NewSerialSource(serialCfg, serial.OpenRealPort{}, runtime.Update{
			State:     fixtures.States["home"],
			Telemetry: telemetry,
			Frame:     fixtures.Frames["home"],
			FrameKind: "home",
			Source:    "fixture:home",
		})
		source = serialSource
		log.Printf("serial source configured on %s, will start live ingest", snapshot.Settings.SerialPort)
	} else {
		source = runtime.FixtureSource{
			Catalog:   fixtures,
			Kind:      "home",
			Telemetry: telemetry,
		}
		if snapshot.Settings.SerialPort == "" {
			log.Printf("no serial port configured, using fixture source")
		} else {
			log.Printf("display polling disabled, using fixture source")
		}
	}

	poller := &runtime.Poller{
		Source:   source,
		Store:    store,
		Interval: pollInterval,
		Logger:   log.Default(),
	}

	indexHTML, err := loadWebPage()
	if err != nil {
		log.Fatal(err)
	}

	var rawButtonTransport transport.ButtonTransport
	var buttonTransport transport.ButtonTransport
	var wakeTransport transport.WakeTransport
	if serialSource != nil {
		rawButtonTransport = serialSource
		wakeTransport = serialSource
		statusState = serialSource.StatusState()
	} else if snapshot.Settings.SerialPort != "" {
		rawButtonTransport = transport.NewLocalButtonTransport(snapshot.Settings.SerialPort, snapshot.Settings.SerialBaudRate, serial.OpenRealPort{}, transport.DefaultButtonTimeout)
		wakeTransport = transport.NewLocalWakeTransport(snapshot.Settings.SerialPort, snapshot.Settings.SerialBaudRate, serial.OpenRealPort{}, transport.DefaultButtonTimeout)
	}
	var safetyButtonTransport transport.ButtonTransport
	var fanButtonTransport transport.ButtonTransport
	var menuDebugButtonTransport transport.LeaseButtonTransport
	var rawPassthroughLease rawpassthrough.Lease
	if rawButtonTransport != nil {
		coordinator := transport.NewActuationCoordinator(rawButtonTransport)
		buttonTransport = coordinator
		wakeTransport = coordinator.GateWake(wakeTransport)
		safetyButtonTransport = coordinator.Owner(transport.ActuationOwnerSafety, true)
		fanButtonTransport = coordinator.Owner(transport.ActuationOwnerFan, false)
		menuDebugButtonTransport = coordinator.Owner(transport.ActuationOwnerMenuDebug, false)
		// Passthrough holds the actuator lease for its whole session, so button
		// callers get the usual 409 instead of racing a port they cannot reach.
		rawPassthroughLease = coordinator.Owner(transport.ActuationOwnerRawPassthrough, false)
	}
	rawPassthroughController := rawpassthrough.New(rawpassthrough.Config{
		Enabled:           snapshot.Settings.RawPassthroughEnabled,
		ListenAddress:     snapshot.Settings.RawPassthroughListenAddress,
		ClientIdleTimeout: time.Duration(snapshot.Settings.RawPassthroughClientIdleTimeoutSeconds) * time.Second,
		Source:            serialSource,
		Lease:             rawPassthroughLease,
		AllowWhileArmed:   func() bool { return cfg.Get().Settings.RawPassthroughAllowWhileArmed },
		// Read live rather than from the startup snapshot: an operator can arm
		// either control after the server starts, and the refusal has to
		// reflect what is armed at the moment a client connects.
		ArmedAutomaticControls: func() []string {
			settings := cfg.Get().Settings
			var armed []string
			if settings.AutomaticFanPolicyEnabled {
				armed = append(armed, "automatic fan control")
			}
			if settings.SafetyMonitoringEnabled && settings.OvertemperatureStandbyArmed {
				armed = append(armed, "overtemperature standby")
			}
			return armed
		},
	})
	safetyController := monitoring.NewController(safetyButtonTransport)
	fanPolicyController := fanpolicy.NewController(fanButtonTransport)
	menuDebugController := menudebug.NewController(menuDebugButtonTransport)
	persistedFanState := cfg.FanPolicyState()
	fanPolicyController.ConfigurePersistence(fanpolicy.PersistentState{
		ManualOverride:                persistedFanState.ManualOverride,
		ManualOverrideDurationMinutes: persistedFanState.ManualOverrideDurationMinutes,
		ManualOverrideUntil:           persistedFanState.ManualOverrideUntil,
		LastVerifiedPolicy:            persistedFanState.LastVerifiedPolicy,
		LastVerifiedAt:                persistedFanState.LastVerifiedAt,
		LastVerifiedSource:            persistedFanState.LastVerifiedSource,
		LastVerifiedModel:             persistedFanState.LastVerifiedModel,
	}, snapshot.Settings.VerifyFanModeOnStartup, func(state fanpolicy.PersistentState) error {
		return cfg.UpdateFanPolicyState(config.FanPolicyRuntimeState{
			ManualOverride:                state.ManualOverride,
			ManualOverrideDurationMinutes: state.ManualOverrideDurationMinutes,
			ManualOverrideUntil:           state.ManualOverrideUntil,
			LastVerifiedPolicy:            state.LastVerifiedPolicy,
			LastVerifiedAt:                state.LastVerifiedAt,
			LastVerifiedSource:            state.LastVerifiedSource,
			LastVerifiedModel:             state.LastVerifiedModel,
		})
	})
	if serialSource != nil {
		serialSource.ConfigureSafetyController(safetyController, func() monitoring.ControlSettings {
			settings := cfg.Get().Settings
			return monitoring.ControlSettings{
				Enabled: settings.SafetyMonitoringEnabled,
				Armed:   settings.OvertemperatureStandbyArmed,
				Thresholds: monitoring.Thresholds{
					TemperatureWarningC: settings.TemperatureWarningC,
					TemperatureTripC:    settings.TemperatureTripC,
					TemperatureResetC:   settings.TemperatureResetC,
					SWRWarning:          settings.SWRWarning,
					SWRTrip:             settings.SWRTrip,
				},
			}
		})
		serialSource.ConfigureFanPolicyController(fanPolicyController, func() fanpolicy.Settings {
			settings := cfg.Get().Settings
			return fanpolicy.Settings{
				Enabled:            settings.AutomaticFanPolicyEnabled,
				HighTemperatureC:   settings.FanHighTemperatureC,
				NormalTemperatureC: settings.FanNormalTemperatureC,
				DisplayProfile:     settings.FanDisplayProfile,
				FirmwareVersion:    settings.FanPolicyFirmwareVersion,
				SafetyStandbyArmed: settings.SafetyMonitoringEnabled && settings.OvertemperatureStandbyArmed,
				SafetyStandbyTripC: settings.TemperatureTripC,
			}
		})
		serialSource.ConfigureMenuDebugController(menuDebugController)
	}

	handler := server.NewHandler(server.Options{
		IndexHTML:          indexHTML,
		StaticFS:           webFS,
		DocsHTML:           apidocs.MustDocsHTML(),
		OpenAPIJSON:        apidocs.MustOpenAPIJSON(),
		ROM:                rom,
		Store:              store,
		StatusState:        statusState,
		SerialSource:       serialSource,
		DemoState:          demoState,
		AltState:           altState,
		Fixtures:           fixtures,
		Config:             cfg,
		SafetyController:   safetyController,
		FanPolicy:          fanPolicyController,
		MenuDebug:          menuDebugController,
		MenuDebugTransport: menuDebugButtonTransport,
		MenuDebugUploader:  uploader,
		ButtonTransport:    buttonTransport,
		WakeTransport:      wakeTransport,
		RawPassthrough:     rawPassthroughController,
		Version:            server.VersionInfo{Version: Version, Commit: Commit, BuildDate: BuildDate, Channel: Channel},
		RestartServer:      signal.request,
	})

	return handler, snapshot, poller, serialSource, signal, rawPassthroughController
}

func loadFixtures(fallback display.State) runtime.FixtureCatalog {
	states := map[string]display.State{}
	frames := map[string]api.FrameInfo{}

	fixtures := map[string]string{
		"home":  "fixtures/real_home_status_frame.bin",
		"menu":  "fixtures/real_menu_frame.bin",
		"panel": "fixtures/real_panel_frame.bin",
	}
	for key, path := range fixtures {
		if state, meta, err := protocol.LoadFixtureState(path); err == nil {
			states[key] = state
			frame := api.FrameInfo{
				Source:      meta.Source,
				Length:      meta.Length,
				StartOffset: meta.StartOffset,
				ScreenText:  meta.ScreenText,
			}
			if meta.LCDFlags != nil {
				frame.LCDFlags = &api.LCDFlags{
					RawInverted:     meta.LCDFlags.RawInverted,
					Decoded:         meta.LCDFlags.Decoded,
					ChecksumPresent: meta.LCDFlags.ChecksumPresent,
					ChecksumValid:   meta.LCDFlags.ChecksumValid,
				}
			}
			frames[key] = frame
		}
	}
	if _, ok := states["home"]; !ok {
		states["home"] = fallback
		frames["home"] = api.FrameInfo{Source: "demo"}
	}

	return runtime.FixtureCatalog{States: states, Frames: frames}
}
