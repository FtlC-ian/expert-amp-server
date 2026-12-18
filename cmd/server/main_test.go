package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/FtlC-ian/expert-amp-server/internal/config"
)

type configTelemetry struct {
	Source string `json:"source"`
}

func htmlHasID(body, id string) bool {
	return regexp.MustCompile(`\bid="` + regexp.QuoteMeta(id) + `"`).MatchString(body)
}

func htmlHasOption(body, value, label string) bool {
	pattern := `<option\b[^>]*\bvalue="` + regexp.QuoteMeta(value) + `"[^>]*>\s*` + regexp.QuoteMeta(label) + `\s*</option>`
	return regexp.MustCompile(pattern).MatchString(body)
}

func htmlHasIDWithClass(body, id, class string) bool {
	pattern := `<[^>]+\bid="` + regexp.QuoteMeta(id) + `"[^>]+\bclass="[^"]*\b` + regexp.QuoteMeta(class) + `\b[^"]*"|` +
		`<[^>]+\bclass="[^"]*\b` + regexp.QuoteMeta(class) + `\b[^"]*"[^>]+\bid="` + regexp.QuoteMeta(id) + `"`
	return regexp.MustCompile(pattern).MatchString(body)
}

func htmlHasClasses(body string, classes ...string) bool {
	classAttr := regexp.MustCompile(`class="([^"]*)"`)
	for _, match := range classAttr.FindAllStringSubmatch(body, -1) {
		fields := strings.Fields(match[1])
		foundAll := true
		for _, class := range classes {
			found := false
			for _, field := range fields {
				if field == class {
					found = true
					break
				}
			}
			if !found {
				foundAll = false
				break
			}
		}
		if foundAll {
			return true
		}
	}
	return false
}

func TestMenuReportCollectorURL(t *testing.T) {
	t.Setenv("EXPERT_AMP_MENU_REPORT_COLLECTOR_URL", "")
	if got := menuReportCollectorURL(); got != defaultMenuReportCollectorURL {
		t.Fatalf("menuReportCollectorURL() = %q, want %q", got, defaultMenuReportCollectorURL)
	}

	const override = "https://collector.example/v1/menu-reports"
	t.Setenv("EXPERT_AMP_MENU_REPORT_COLLECTOR_URL", "  "+override+"  ")
	if got := menuReportCollectorURL(); got != override {
		t.Fatalf("menuReportCollectorURL() = %q, want override %q", got, override)
	}
}

func TestSettingsEndpointFirstRun(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	var body struct {
		Success bool            `json:"success"`
		Data    config.Snapshot `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !body.Success || !body.Data.NeedsSetup {
		t.Fatalf("unexpected body: %+v", body)
	}
	if body.Data.Settings.PollIntervalMs != config.DefaultPollIntervalMs {
		t.Fatalf("PollIntervalMs = %d, want %d", body.Data.Settings.PollIntervalMs, config.DefaultPollIntervalMs)
	}
}

func TestSettingsEndpointPersistsSerialPort(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	payload := []byte(`{"serialPort":"/dev/ttyUSB0","listenAddress":":8088","pollIntervalMs":250,"displayPollingEnabled":true,"statusPollingEnabled":true}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	var body struct {
		Success bool            `json:"success"`
		Data    config.Snapshot `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("unexpected failure body")
	}
	if body.Data.NeedsSetup {
		t.Fatalf("NeedsSetup = true, want false")
	}
	if body.Data.Settings.SerialPort != "/dev/ttyUSB0" {
		t.Fatalf("SerialPort = %q", body.Data.Settings.SerialPort)
	}
}

func TestSettingsEndpointPreservesPollingFlagsWhenOmitted(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{
		SerialPort:            "/dev/ttyUSB0",
		ListenAddress:         ":8088",
		PollIntervalMs:        250,
		DisplayPollingEnabled: false,
		StatusPollingEnabled:  false,
	}); err != nil {
		t.Fatalf("seed Update: %v", err)
	}

	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})
	payload := []byte(`{"serialPort":"/dev/ttyUSB1","listenAddress":":8088","pollIntervalMs":500}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	snap := mgr.Get()
	if snap.Settings.DisplayPollingEnabled || snap.Settings.StatusPollingEnabled {
		t.Fatalf("polling flags reset unexpectedly: %+v", snap.Settings)
	}
}

func TestSettingsEndpointReportsRestartNeededForListenAddressChange(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	payload := []byte(`{"serialPort":"/dev/ttyUSB0","listenAddress":":8090","pollIntervalMs":250}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	var body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("unexpected failure body")
	}
	if body.Message != "settings saved, restart the server for the new listen address and runtime changes to take effect" {
		t.Fatalf("Message = %q", body.Message)
	}
}

func TestSettingsEndpointReportsRestartNeededForPollingChange(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	payload := []byte(`{"serialPort":"/dev/ttyUSB0","listenAddress":":8088","pollIntervalMs":500,"displayPollingEnabled":false,"statusPollingEnabled":true}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	var body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("unexpected failure body")
	}
	if body.Message != "settings saved, restart the server for runtime changes to take effect" {
		t.Fatalf("Message = %q", body.Message)
	}
}

func TestWatchUIUsesRuntimeRenderByDefault(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	body := pageWithAssets(t, h, res.Body.String())
	if strings.Contains(body, `src="/api/v1/display/render.png?scale=4"`) {
		t.Fatalf("watch page should not hardcode an initial runtime render src anymore: %q", body)
	}
	if strings.Contains(body, `src="/api/v1/display/render.png?source=protocol&kind=home"`) {
		t.Fatalf("watch page still defaults to fixture render override: %q", body)
	}
	// With dual-layout UI the page should avoid a markup-time image fetch and let
	// JS decide when to refresh the display render.
	if !strings.Contains(body, "function refreshDisplayRender(force = false)") {
		t.Fatalf("watch page missing refreshDisplayRender helper: %q", body)
	}
	if !strings.Contains(body, "/api/v1/display/render.png?scale=${scale}&tick=${tick}`;") {
		t.Fatalf("watch page refresh loop does not contain scaled runtime render path: %q", body)
	}
	if !strings.Contains(body, "/api/v1/display/ws") || !strings.Contains(body, "connectDisplayWebsocket()") || !strings.Contains(body, "snapshot advances") {
		t.Fatalf("watch page missing websocket-driven display refresh wiring: %q", body)
	}
	if !strings.Contains(body, "Display scale") || !htmlHasOption(body, "4", "4×") {
		t.Fatalf("watch page missing display scale control with 4x option: %q", body)
	}
	// Layout selector must be present with panel as the default option.
	if !strings.Contains(body, "Front Panel (default)") {
		t.Fatalf("watch page missing panel layout option: %q", body)
	}
	if !strings.Contains(body, `/api/v1/display/render.png?source=protocol&amp;kind=home`) {
		t.Fatalf("watch page missing explicit fixture render override: %q", body)
	}
}

func TestWatchUIHasPanelLayoutAndOperatorAlternate(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	body := pageWithAssets(t, h, res.Body.String())

	// Panel and operator layouts must be in the HTML.
	if !htmlHasID(body, "layout-panel") {
		t.Fatalf("watch page missing panel layout section: %q", body)
	}
	if strings.Contains(body, `id="layout-simple"`) {
		t.Fatalf("watch page should not include simple layout section anymore: %q", body)
	}

	// Panel layout is shown by default; operator is hidden.
	if htmlHasIDWithClass(body, "layout-panel", "hidden") {
		t.Fatalf("panel layout should not be hidden by default")
	}

	// Layout selector dropdown must offer panel plus the operator layout.
	if !strings.Contains(body, `value="panel"`) {
		t.Fatalf("watch page missing panel option in layout selector: %q", body)
	}
	if strings.Contains(body, `value="simple"`) {
		t.Fatalf("watch page should not include simple option in layout selector: %q", body)
	}
	if !htmlHasOption(body, "operator", "Operator") {
		t.Fatalf("watch page missing operator option in layout selector: %q", body)
	}
	if !htmlHasIDWithClass(body, "layout-operator", "hidden") {
		t.Fatalf("watch page missing hidden operator layout root: %q", body)
	}
	if !htmlHasID(body, "watch-layout-panel-template") || !htmlHasID(body, "watch-layout-operator-template") {
		t.Fatalf("watch page missing template-backed layout definitions: %q", body)
	}
	if strings.Contains(body, `id="watch-layout-simple-template"`) {
		t.Fatalf("watch page should not include simple template anymore: %q", body)
	}
	if !htmlHasIDWithClass(body, "operator-display-tier", "operator-display-tier") {
		t.Fatalf("watch page missing operator display tier with expected id/class: %q", body)
	}
	if !htmlHasIDWithClass(body, "op-tune-state", "operator-control-state") || !strings.Contains(body, "Ready") {
		t.Fatalf("watch page missing operator tune state readout: %q", body)
	}
	for _, id := range []string{"op-set-lcd-indicator", "op-tune-lcd-indicator"} {
		if !htmlHasIDWithClass(body, id, "operator-lcd-indicator") {
			t.Fatalf("watch page missing operator LCD indicator %q: %q", id, body)
		}
	}
	if !htmlHasClasses(body, "operator-card-title", "operator-help-only") || !strings.Contains(body, "Operate and routine controls") {
		t.Fatalf("watch page missing operator help-only routine controls heading: %q", body)
	}
	if !htmlHasClasses(body, "operator-control-button", "operator-control-nav") {
		t.Fatalf("watch page missing operator nav control button class combination: %q", body)
	}
	for _, alias := range []string{"API alias: up", "API alias: down"} {
		if !strings.Contains(body, alias) {
			t.Fatalf("watch page missing nav alias hint %q: %q", alias, body)
		}
	}

	for _, needle := range []string{
		`operator-controls-grid`,
		`operator-display-tier`,
		`operator-nav-tier`,
		`sendButton('tune')`,
		`sendButton('antenna')`,
		`sendButton('input')`,
		`sendButton('cat')`,
		`Preview warnings`,
		`Warning`,
		`Alarm`,
		`Power on`,
		`sendWake()`,
		`Power off`,
		`TUNE`,
		`Band +`,
		`Band -`,
		`DSP`,
		`id="op-temp-main"`,
		`id="op-temp-main-fill"`,
		`id="op-volts"`,
		`id="op-amps"`,
		`id="op-atu-swr"`,
		`id="op-temp-lower"`,
		`id="op-temp-combiner"`,
		`id="op-status-summary"`,
		`display-hidden`,
		`id="operator-fault-region"`,
		`id="op-warning-lane"`,
		`id="op-warning-list"`,
		`id="op-alarm-lane"`,
		`id="op-alarm-list"`,
		`id="operator-show-display"`,
		`id="operator-help-mode"`,
		`id="operator-show-menu-controls"`,
		`id="operator-fault-preview-toggle"`,
		`id="operator-display-tier"`,
		`id="operator-layout"`,
		`expertAmpOperatorHelpMode`,
		`expertAmpOperatorShowMenuControls`,
		`expertAmpOperatorFaultPreview`,
		`DEFAULT_OPERATOR_HELP_MODE = false`,
		`DEFAULT_OPERATOR_SHOW_MENU_CONTROLS = true`,
		`function currentOperatorHelpMode()`,
		`function currentOperatorShowMenuControls()`,
		`function applyOperatorHelpMode(helpMode)`,
		`function applyOperatorMenuControlsVisibility(showMenuControls)`,
		`function applyOperatorDisplayVisibility(showDisplay)`,
		`function currentOperatorFaultPreview()`,
		`function nextOperatorFaultPreview(state)`,
		`function previewOperatorStatus(status)`,
		`function updateOperatorFaultPreviewToggle()`,
		`function displayLEDsFromFrame(frame)`,
		`flags.checksumValid !== true`,
		`function applyOperatorLCDIndicators()`,
		`setOperatorLCDIndicator('op-set-lcd-indicator', 'SET', !!(leds && leds.set))`,
		`setOperatorLCDIndicator('op-tune-lcd-indicator', 'TUNE', !!(leds && leds.tune))`,
		`operator-lcd-indicator`,
		`aria-label="LCD SET indicator inactive"`,
		`aria-label="LCD TUNE indicator inactive"`,
		`title="LCD SET/Menu indicator"`,
		`title="LCD TUNE indicator"`,
		`aria-pressed="false"`,
		`menu-hidden`,
		`operator-help-only`,
		`operator-help-button-label`,
		`op-operate-button`,
		`op-operate-action`,
		`operator-control-button--operate`,
		`operator-operate-active`,
		`operator-operate-standby`,
		`operator-operate-tx-live`,
		`operator-operate-tx-standby`,
		`op-antenna-action`,
		`op-input-action`,
		`op-power-action`,
		`Change operate / standby state`,
		`Switch to next antenna path`,
		`Switch to next station input`,
		`Cycle to next power level preset`,
		`Start tune cycle`,
		`sendButton('display')`,
		`ATU Off`,
		`BANK `,
		`◄▲`,
		`▼►`,
		`id="screen-operator"`,
	} {
		if !strings.Contains(body, needle) {
			t.Fatalf("watch page missing operator element %q: %q", needle, body)
		}
	}

	// Panel layout must include the three-column body marker.
	if !strings.Contains(body, "panel-1k3-body") {
		t.Fatalf("watch page missing 1.3K panel body element: %q", body)
	}

	// Panel layout LEDs must be present.
	for _, ledID := range []string{"led-tx", "led-on", "led-op", "led-set", "led-tune", "led-al"} {
		if !strings.Contains(body, ledID) {
			t.Fatalf("watch page missing LED element %q", ledID)
		}
	}
	for _, needle := range []string{"/api/v1/status/ws", "function updateStatusIndicators(status)", "function pollStatus()"} {
		if !strings.Contains(body, needle) {
			t.Fatalf("watch page missing live status wiring %q", needle)
		}
	}

	// Document-backed wired buttons must be in the panel layout (sendButton calls).
	for _, btn := range []string{"sendButton('display')", "sendButton('set')", "sendButton('left')", "sendButton('right')", "sendButton('up')", "sendButton('down')", "sendButton('input')", "sendButton('antenna')", "sendButton('band-')", "sendButton('band+')", "sendButton('l-')", "sendButton('l+')", "sendButton('c-')", "sendButton('c+')", "sendButton('tune')", "sendButton('off')", "sendButton('power')", "sendButton('operate')", "sendButton('cat')"} {
		if !strings.Contains(body, btn) {
			t.Fatalf("watch page missing button call %q in panel layout", btn)
		}
	}
	if !strings.Contains(body, "sendWake()") {
		t.Fatalf("watch page missing wake call in panel layout")
	}

	// Default layout JS constant must be 'panel'.
	if !strings.Contains(body, `DEFAULT_LAYOUT = 'panel'`) {
		t.Fatalf("watch page DEFAULT_LAYOUT is not 'panel': %q", body)
	}
	for _, needle := range []string{"const WATCH_LAYOUTS = {", "function normalizeLayout(layout)", "function renderWatchLayouts()"} {
		if !strings.Contains(body, needle) {
			t.Fatalf("watch page missing layout plumbing %q", needle)
		}
	}
}

func TestRuntimeEndpointIncludesPollingShape(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{SerialPort: "/dev/ttyUSB0", ListenAddress: ":8088", PollingMode: "status", PollIntervalMs: 250, DisplayPollingEnabled: false, StatusPollingEnabled: true, StatusPollCommandEnabled: true}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			PollingMode           string `json:"pollingMode"`
			PollIntervalMs        int    `json:"pollIntervalMs"`
			DisplayPollingEnabled bool   `json:"displayPollingEnabled"`
			StatusPollingEnabled  bool   `json:"statusPollingEnabled"`
			UpdatedAt             string `json:"updatedAt"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("unexpected failure body: %+v", body)
	}
	if body.Data.PollingMode != "status" {
		t.Fatalf("PollingMode = %q, want status", body.Data.PollingMode)
	}
	if body.Data.PollIntervalMs != 250 {
		t.Fatalf("PollIntervalMs = %d, want 250", body.Data.PollIntervalMs)
	}
	if !body.Data.StatusPollingEnabled || body.Data.DisplayPollingEnabled {
		t.Fatalf("unexpected polling flags: %+v", body.Data)
	}
	if body.Data.UpdatedAt == "" {
		t.Fatalf("UpdatedAt empty")
	}
}

func TestSettingsEndpointRejectsInvalidSerialPort(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	payload := []byte("{\"serialPort\":\"/dev/ttyUSB0\\n/dev/ttyUSB1\",\"listenAddress\":\":8088\",\"pollIntervalMs\":250}")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusBadRequest)
	}
}

// TestWatchUIHasSafeButtonControls verifies that the watch page exposes the
// documented wired subset and keeps only still-undocumented controls blocked.
func TestWatchUIHasSafeButtonControls(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	body := pageWithAssets(t, h, res.Body.String())

	// The documented wired actions should appear as active sendButton targets in the page.
	for _, action := range []string{"left", "right", "set", "display", "input", "antenna", "band-", "band+", "l-", "l+", "c-", "c+", "tune", "off", "power", "operate", "cat"} {
		if !strings.Contains(body, "sendButton('"+action+"')") {
			t.Errorf("watch page missing sendButton onclick for %q", action)
		}
	}

	// up and down are API-level aliases for the combined nav keys; they must appear
	// somewhere in the page (label text, JS comment, or btnIds) so the mapping is
	// visible, even though they do not get separate onclick buttons.
	for _, alias := range []string{"up", "down"} {
		if !strings.Contains(body, alias) {
			t.Errorf("watch page missing any reference to nav alias %q", alias)
		}
	}

	// blocked actions must NOT appear as sendButton calls
	for _, action := range []string{"back", "standby"} {
		if strings.Contains(body, "sendButton('"+action+"')") {
			t.Errorf("watch page exposes blocked action %q as sendButton call", action)
		}
	}
	if strings.Contains(body, "sendButton('on')") {
		t.Error("watch page exposes fake on button action")
	}

	// blocked actions must be mentioned as unavailable (text note, not active buttons)
	for _, action := range []string{"Back", "On", "Standby"} {
		if !strings.Contains(body, action) {
			t.Errorf("watch page does not mention blocked action %q at all", action)
		}
	}
}

// TestWatchUIHasTelemetryPolling verifies that the watch page polls the
// snapshot endpoint and uses the canonical telemetry field names that the
// /api/v1/runtime/snapshot response provides.
func TestWatchUIHasTelemetryPolling(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	body := pageWithAssets(t, h, res.Body.String())

	// page must still fetch the snapshot for metadata/fallback behavior
	if !strings.Contains(body, "/api/v1/runtime/snapshot") {
		t.Error("watch page does not poll /api/v1/runtime/snapshot")
	}
	if !strings.Contains(body, "/api/v1/display/ws") {
		t.Error("watch page missing display websocket endpoint")
	}
	if !strings.Contains(body, "Polling mode") {
		t.Error("watch page missing unified polling mode wording")
	}
	if !strings.Contains(body, "Both alternates protocol status") {
		t.Error("watch page missing unified polling explanation")
	}
	if !strings.Contains(body, "/api/v1/status") {
		t.Error("watch page/API reference missing /api/v1/status")
	}
	if !strings.Contains(body, "/api/v1/docs") {
		t.Error("watch page/API reference missing /api/v1/docs")
	}

	// canonical status/display fields used by the live watch UI must appear in the page JS.
	for _, field := range []string{"modelName", "operatingState", "band", "antenna", "antennaBank", "outputLevel", "powerWatts", "swr", "temperatureC", "mode", "tx"} {
		if !strings.Contains(body, field) {
			t.Errorf("watch page missing status/display field %q", field)
		}
	}
}

// TestWatchUIBlockedActionsDeclaredHonestly verifies that blocked actions are
// called out as unavailable and that the page carries a caution/explanation note
// about hardware confirmation still being needed for the exposed documented subset.
func TestWatchUIBlockedActionsDeclaredHonestly(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	body := pageWithAssets(t, h, res.Body.String())

	// must carry a human-readable note that blocked actions are unavailable
	if !strings.Contains(body, "Not available") {
		t.Error("watch page missing 'Not available' note for blocked actions")
	}
	for _, action := range []string{"Back", "On", "Standby"} {
		if !strings.Contains(body, action) {
			t.Errorf("watch page missing blocked action note for %q", action)
		}
	}
	// must carry the hardware-confirmation caution for the exposed documented subset
	if !strings.Contains(body, "document-backed") || !strings.Contains(body, "physical confirmation") || !strings.Contains(body, "DTR/RTS") {
		t.Error("watch page missing hardware-confirmation caution note")
	}
}

// TestSettingsEndpointPersistsAdvancedSerialFields verifies that the POST
// /api/v1/settings handler accepts and persists the advanced serial fields.
func TestSettingsEndpointPersistsAdvancedSerialFields(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	payload, _ := json.Marshal(map[string]interface{}{
		"serialPort":               "/dev/ttyUSB0",
		"listenAddress":            ":8088",
		"pollingMode":              "off",
		"pollIntervalMs":           250,
		"displayPollingEnabled":    true,
		"statusPollingEnabled":     true,
		"serialBaudRate":           9600,
		"serialReadTimeoutMs":      500,
		"statusPollCommandEnabled": false,
		"statusPollIntervalMs":     750,
		"serialAssertDTR":          false,
		"serialAssertRTS":          false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", res.Code, res.Body.String())
	}

	var body struct{ Data config.Snapshot }
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	s := body.Data.Settings
	if s.SerialBaudRate != 9600 {
		t.Errorf("SerialBaudRate = %d, want 9600", s.SerialBaudRate)
	}
	if s.SerialReadTimeoutMs != 500 {
		t.Errorf("SerialReadTimeoutMs = %d, want 500", s.SerialReadTimeoutMs)
	}
	if s.StatusPollCommandEnabled {
		t.Errorf("StatusPollCommandEnabled = true, want false")
	}
	if s.PollingMode != "off" {
		t.Errorf("PollingMode = %q, want off", s.PollingMode)
	}
	if s.StatusPollIntervalMs != 750 {
		t.Errorf("StatusPollIntervalMs = %d, want 750", s.StatusPollIntervalMs)
	}
	if s.SerialAssertDTR {
		t.Errorf("SerialAssertDTR = true, want false")
	}
	if s.SerialAssertRTS {
		t.Errorf("SerialAssertRTS = true, want false")
	}
}

// TestSettingsPageHasAllConfigFields verifies that the settings page HTML
// contains all the config-backed fields so they're actually editable in the UI.
func TestSettingsPageHasAllConfigFields(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d", res.Code)
	}
	body := pageWithAssets(t, h, res.Body.String())

	// Every config-backed field the settings page wires to the API must be present.
	for _, id := range []string{
		"s-serial-port",
		"s-listen-address",
		"s-polling-mode",
		"s-poll-interval",
		"s-panel-model-label",
		"s-input-1-label",
		"s-input-2-label",
		"s-antenna-1-label",
		"s-antenna-2-label",
		"s-antenna-3-label",
		"s-antenna-4-label",
		"s-antenna-5-label",
		"s-antenna-6-label",
		"s-display-polling",
		"s-status-polling",
		"s-baud",
		"s-read-timeout",
		"s-status-poll-command-enabled",
		"s-status-poll-interval",
		"s-assert-dtr",
		"s-assert-rts",
	} {
		if !strings.Contains(body, `id="`+id+`"`) {
			t.Errorf("settings page missing field id=%q", id)
		}
	}

	// Browser-local-only fields must be present and labeled as local.
	for _, id := range []string{"s-layout", "s-scale", "s-lcd-polarity"} {
		if !strings.Contains(body, `id="`+id+`"`) {
			t.Errorf("settings page missing browser-local field id=%q", id)
		}
	}
	if !strings.Contains(body, "browser only") {
		t.Error("settings page does not label browser-only fields as browser only")
	}
	if !strings.Contains(body, `id="restart-server"`) {
		t.Error("settings page missing restart-server button")
	}
	if !strings.Contains(body, "/api/v1/runtime/restart") {
		t.Error("settings page missing runtime restart API wiring")
	}
	if !strings.Contains(body, "/api/v1/docs") {
		t.Error("settings page missing local API docs link")
	}
	if !strings.Contains(body, "systemd") || !strings.Contains(body, "launchd") {
		t.Error("settings page missing honest restart supervisor caveat")
	}
	if !strings.Contains(body, "Inverted (white-on-black)") || !strings.Contains(body, "LCD Native (black-on-white)") {
		t.Error("settings page missing corrected LCD polarity labels")
	}

	// Settings page must be in a dedicated tab container.
	if !strings.Contains(body, `id="view-settings"`) {
		t.Error("settings page missing view-settings tab container")
	}
	if !strings.Contains(body, `id="tab-settings"`) {
		t.Error("settings page missing tab-settings button")
	}
}

func TestSettingsPageHasGuardedMenuDebugWizard(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d", res.Code)
	}
	body := pageWithAssets(t, h, res.Body.String())

	for _, id := range []string{
		"menu-debug-card",
		"menu-debug-body",
		"s-menu-debug-enabled",
		"menu-debug-firmware",
		"menu-debug-acknowledgement",
		"menu-debug-arm-session",
		"menu-debug-prerequisites",
		"menu-debug-proposal",
		"menu-debug-advance",
		"menu-debug-candidate-verification",
		"menu-debug-restored-verification",
		"menu-debug-abort",
		"menu-debug-report-preview",
		"menu-debug-download-report",
		"menu-debug-upload-consent",
		"menu-debug-upload-report",
	} {
		if !htmlHasID(body, id) {
			t.Errorf("menu debug wizard missing id=%q", id)
		}
	}

	for _, required := range []string{
		"I AM IN STANDBY AND WILL NOT TRANSMIT",
		"Disabled by default. This reveals the separate, short-lived STANDBY-only wizard",
		"X-Menu-Debug-Token",
		"expectedRevision",
		"capabilities: ['fan']",
		"Session armed; the guarded fan transaction is ready.",
		"begin-discovery",
		"Start Guarded Test",
		"Waiting for display evidence",
		"Changed as Expected",
		"Restore Automatically",
		"Original Value Restored",
		"INCOMPLETE sanitized diagnostic report — not promotion evidence",
		"state === 'awaiting-apply-verification'",
		"state === 'awaiting-restore-verification'",
		"the completed Normal fan override was cleared without touching the amplifier",
		"Abort and Stop Sending Commands",
		"OPERATE will not be restored automatically",
		"Review the local preview before consenting to upload",
	} {
		if !strings.Contains(body, required) {
			t.Errorf("menu debug wizard missing safety or workflow text %q", required)
		}
	}
	if strings.Contains(body, "capabilities: ['fan', 'bank']") || strings.Contains(body, "temporarily change the bank setting") {
		t.Error("built-in fan validation wizard must not silently start bank discovery")
	}

	for _, endpoint := range []string{
		"/api/v1/menu-debug/session",
		"/api/v1/menu-debug/session/advance",
		"/api/v1/menu-debug/session/verification",
		"/api/v1/menu-debug/session/abort",
		"/api/v1/menu-debug/report",
		"/api/v1/menu-debug/report.json",
		"/api/v1/menu-debug/report/upload",
	} {
		if !strings.Contains(body, endpoint) {
			t.Errorf("menu debug wizard missing API wiring %q", endpoint)
		}
	}

	if strings.Contains(body, `id="tab-menu-debug"`) {
		t.Error("menu debug wizard must remain a collapsed advanced Settings card, not a top-level tab")
	}
	if !regexp.MustCompile(`<[^>]+id="menu-debug-card"[^>]+hidden`).MatchString(body) {
		t.Error("menu debug wizard card must be hidden until its disabled-by-default server setting is enabled")
	}
	wizardScriptStart := strings.Index(body, "// ─── Menu Debug & Reporting wizard")
	wizardScriptEnd := strings.Index(body, "// ─── Settings page")
	if wizardScriptStart < 0 || wizardScriptEnd <= wizardScriptStart {
		t.Fatal("could not isolate menu debug wizard script")
	}
	wizardScript := body[wizardScriptStart:wizardScriptEnd]
	if strings.Contains(wizardScript, "/api/v1/actions/button") {
		t.Error("menu debug wizard must never bypass the guarded session API with raw button actions")
	}
	if strings.Contains(wizardScript, "localStorage") || strings.Contains(wizardScript, "sessionStorage") {
		t.Error("menu debug token must remain memory-only")
	}

	for _, required := range []string{
		`<main class="wrap">`,
		`<h2 class="visually-hidden" id="watch-heading">Watch</h2>`,
		`<h2 class="visually-hidden" id="settings-heading">Settings</h2>`,
		`aria-label="Primary"`,
		`aria-controls="view-watch" aria-current="page"`,
		`aria-controls="view-settings"`,
		`id="menu-debug-announcer" role="status" aria-live="polite" aria-atomic="true"`,
		`id="menu-debug-candidate-verification" role="group" aria-labelledby="menu-debug-candidate-prompt"`,
		`id="menu-debug-restored-verification" role="group" aria-labelledby="menu-debug-restored-prompt"`,
		`id="menu-debug-toggle" type="button" aria-controls="menu-debug-body" aria-expanded="false"`,
		`Show Menu Debug &amp; Reporting`,
		`id="advanced-serial-toggle" type="button" aria-controls="advanced-serial-body" aria-expanded="false"`,
		`Show Advanced Serial settings`,
		`function announceMenuDebug(key, message)`,
		`state === 'awaiting-physical-home'`,
		`menuDebugPollInFlight`,
		`fanPolicyPollInFlight`,
		`document.hidden`,
		`setTextIfChanged`,
	} {
		if !strings.Contains(body, required) {
			t.Errorf("settings page missing accessibility or change-only rendering contract %q", required)
		}
	}
	if announcer, step := strings.Index(body, `id="menu-debug-announcer"`), strings.Index(body, `id="menu-debug-step"`); announcer < 0 || step < 0 || announcer > step {
		t.Error("menu debug announcer must remain outside the step panel hidden for terminal states")
	}
	if strings.Contains(body, "updateOperatorStatus(") {
		t.Error("settings page retains undefined duplicate operator-status renderer")
	}
	if strings.Contains(body, "setInterval(loadMenuDebugSession") || strings.Contains(body, "setInterval(loadFanPolicyStatus") {
		t.Error("settings page uses overlapping interval polling for Menu Debug or fan policy")
	}
}

// TestSettingsEndpointStatusPollingNoRestartNeeded verifies that toggling
// statusPollingEnabled alone does not trigger a restart-needed message, since
// the poller respects it as a live toggle.
func TestRuntimeRestartEndpointRequestsCleanExit(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, restart := newServer(mgr, 250*time.Millisecond, func() {})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/restart", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", res.Code, res.Body.String())
	}
	var body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("unexpected failure body: %+v", body)
	}
	if !strings.Contains(body.Message, "process will exit cleanly") {
		t.Fatalf("Message = %q, want clean-exit restart note", body.Message)
	}
	for i := 0; i < 20 && !restart.requested(); i++ {
		time.Sleep(25 * time.Millisecond)
	}
	if !restart.requested() {
		t.Fatal("restart was not requested")
	}
}

func TestSettingsEndpointAcceptsLegacySerialPollAliases(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})
	payload, _ := json.Marshal(map[string]interface{}{
		"serialPort":            "/dev/ttyUSB0",
		"listenAddress":         ":8088",
		"pollingMode":           "off",
		"pollIntervalMs":        250,
		"displayPollingEnabled": true,
		"statusPollingEnabled":  true,
		"serialPollEnabled":     false,
		"serialPollIntervalMs":  900,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", res.Code, res.Body.String())
	}
	s := mgr.Get().Settings
	if s.StatusPollCommandEnabled {
		t.Fatalf("StatusPollCommandEnabled = true, want false")
	}
	if s.StatusPollIntervalMs != 900 {
		t.Fatalf("StatusPollIntervalMs = %d, want 900", s.StatusPollIntervalMs)
	}
}

func TestSettingsEndpointDerivesPollingModeFromLegacyBooleans(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})
	falseVal := false
	trueVal := true
	payload, _ := json.Marshal(map[string]interface{}{
		"serialPort":               "/dev/ttyUSB0",
		"listenAddress":            ":8088",
		"pollIntervalMs":           125,
		"displayPollingEnabled":    falseVal,
		"statusPollingEnabled":     trueVal,
		"statusPollCommandEnabled": trueVal,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", res.Code, res.Body.String())
	}
	var body struct{ Data config.Snapshot }
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got := body.Data.Settings.PollingMode; got != "status" {
		t.Fatalf("PollingMode = %q, want status", got)
	}
	if !body.Data.Settings.StatusPollingEnabled || !body.Data.Settings.StatusPollCommandEnabled || body.Data.Settings.DisplayPollingEnabled {
		t.Fatalf("legacy polling fields not synced: %+v", body.Data.Settings)
	}
}

func TestSettingsEndpointPollingModeChangeNeedsRestart(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	// Seed defaults so only statusPollingEnabled changes.
	if _, err := mgr.Update(config.Settings{
		SerialPort:            "/dev/ttyUSB0",
		ListenAddress:         ":8088",
		PollingMode:           "both",
		PollIntervalMs:        250,
		DisplayPollingEnabled: true,
		StatusPollingEnabled:  true,
	}); err != nil {
		t.Fatalf("seed Update: %v", err)
	}

	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})
	payload, _ := json.Marshal(map[string]interface{}{
		"serialPort":            "/dev/ttyUSB0",
		"listenAddress":         ":8088",
		"pollingMode":           "display",
		"pollIntervalMs":        250,
		"displayPollingEnabled": true,
		"statusPollingEnabled":  false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Code)
	}
	var body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("unexpected failure: %+v", body)
	}
	if body.Message != "settings saved, restart the server for runtime changes to take effect" {
		t.Fatalf("Message = %q, want restart-needed runtime note", body.Message)
	}
}

// Keep source-contract checks at the HTTP boundary after externalizing scripts.
func pageWithAssets(t *testing.T, h http.Handler, page string) string {
	t.Helper()
	for _, match := range regexp.MustCompile(`<script src="([^"]+)"></script>`).FindAllStringSubmatch(page, -1) {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, match[1], nil))
		if res.Code != http.StatusOK {
			t.Fatalf("script %s: status %d", match[1], res.Code)
		}
		page = strings.ReplaceAll(page, match[0], "<script>"+res.Body.String()+"</script>")
	}
	return page
}
func TestEmbeddedAssetHTTPContract(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "config.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})
	for _, tc := range []struct{ path, mime string }{{"/web/shared.js", "javascript"}, {"/web/shared.css", "text/css"}, {"/web/layouts/panel.html", "text/html"}} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest("GET", tc.path, nil))
		if res.Code != 200 || !strings.Contains(res.Header().Get("Content-Type"), tc.mime) || res.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: status=%d headers=%v", tc.path, res.Code, res.Header())
		}
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest("GET", "/web/missing.js", nil))
	if res.Code != 404 {
		t.Errorf("missing asset: %d", res.Code)
	}
}

func TestDashboardLayoutsAndInstallationAssets(t *testing.T) {
	page, err := loadWebPage()
	if err != nil {
		t.Fatal(err)
	}
	for _, metadata := range []string{`name="apple-mobile-web-app-capable" content="yes"`, `name="apple-mobile-web-app-status-bar-style" content="black-translucent"`, `viewport-fit=cover`, `rel="manifest" href="/web/manifest.webmanifest"`, `rel="apple-touch-icon" href="/web/icon-192.png"`} {
		if !strings.Contains(string(page), metadata) {
			t.Errorf("missing installation metadata %q", metadata)
		}
	}
	for _, name := range []string{"classic", "glance", "strip"} {
		if !htmlHasID(string(page), "layout-"+name) || !htmlHasID(string(page), "watch-layout-"+name+"-template") {
			t.Errorf("%s layout has no mounted template", name)
		}
		fragment, err := webFS.ReadFile("web/layouts/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(fragment), "<button") || strings.Contains(string(fragment), "onclick") {
			t.Errorf("%s must be display only", name)
		}
	}
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "config.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	h, _, _, _, _ := newServer(mgr, 250*time.Millisecond, func() {})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest("GET", "/web/manifest.webmanifest", nil))
	if res.Code != 200 || !strings.Contains(res.Header().Get("Content-Type"), "manifest+json") {
		t.Fatalf("manifest HTTP: %d %v", res.Code, res.Header())
	}
	var manifest struct {
		StartURL string `json:"start_url"`
		Display  string `json:"display"`
		Icons    []struct {
			Src string `json:"src"`
		}
	}
	if err := json.Unmarshal(res.Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.StartURL != "/?kiosk=1&layout=classic" || manifest.Display != "standalone" || len(manifest.Icons) < 2 {
		t.Fatalf("invalid installation manifest: %+v", manifest)
	}
	for _, icon := range manifest.Icons {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest("GET", icon.Src, nil))
		if res.Code != 200 || res.Header().Get("Content-Type") != "image/png" {
			t.Errorf("icon %s: %d %v", icon.Src, res.Code, res.Header())
		}
	}
}
