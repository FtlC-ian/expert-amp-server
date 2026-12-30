package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/FtlC-ian/expert-amp-server/internal/api"
	"github.com/FtlC-ian/expert-amp-server/internal/apidocs"
	"github.com/FtlC-ian/expert-amp-server/internal/config"
	"github.com/FtlC-ian/expert-amp-server/internal/display"
	"github.com/FtlC-ian/expert-amp-server/internal/fanpolicy"
	"github.com/FtlC-ian/expert-amp-server/internal/font"
	"github.com/FtlC-ian/expert-amp-server/internal/menudebug"
	"github.com/FtlC-ian/expert-amp-server/internal/monitoring"
	"github.com/FtlC-ian/expert-amp-server/internal/rawpassthrough"
	"github.com/FtlC-ian/expert-amp-server/internal/runtime"
	"github.com/FtlC-ian/expert-amp-server/internal/serial"
	"github.com/FtlC-ian/expert-amp-server/internal/transport"
)

type stubButtonTransport struct {
	mu     sync.Mutex
	result api.ActionResult
	err    error
	action api.ButtonAction
	calls  int
	hook   func(api.ButtonAction, int)
}

type stubWakeTransport struct {
	result api.ActionResult
	err    error
}

type blockingButtonTransport struct{}

type gatedButtonTransport struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	calls   int
}

func (s *gatedButtonTransport) SendButton(ctx context.Context, action api.ButtonAction) (api.ActionResult, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	s.once.Do(func() { close(s.started) })
	select {
	case <-s.release:
		return api.ActionResult{Name: action.Name, Sent: true}, nil
	case <-ctx.Done():
		return api.ActionResult{Name: action.Name}, ctx.Err()
	}
}

func (blockingButtonTransport) SendButton(ctx context.Context, action api.ButtonAction) (api.ActionResult, error) {
	<-ctx.Done()
	return api.ActionResult{Name: action.Name}, ctx.Err()
}

type stubMenuDebugUploader struct {
	calls int
	err   error
}

func (s *stubMenuDebugUploader) Upload(context.Context, menudebug.Report) error {
	s.calls++
	return s.err
}

func TestMenuDebugAutomaticApplyAndRestoreRemainEvidenceGated(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err = mgr.Update(settings); err != nil {
		t.Fatal(err)
	}

	rx, operate := false, false
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	home := menuDebugTestHomeScreen()
	controller.ObserveDisplay(home, 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{
		DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true,
		ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true,
		DisplayGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, "EXPERT 1.3K-FA", menuDebugEvidence(controller.Runtime(), menudebug.CapabilityFan))
	if err != nil {
		t.Fatal(err)
	}
	normalManagement := menuDebugTestFanScreen("FAN MANAGEMENT", fanpolicy.PolicyNormal)
	controller.ObserveDisplay(normalManagement, 2, true, &rx, &operate)
	view, err = controller.Current(token)
	if err != nil || view.Revision <= auth.Revision {
		t.Fatalf("discovery receipt view=%+v err=%v", view, err)
	}

	contestManagement := menuDebugTestFanScreen("FAN MANAGEMENT", fanpolicy.PolicyHigh)
	contestSave := menuDebugTestFanScreen("SAVE", fanpolicy.PolicyHigh)
	normalSave := menuDebugTestFanScreen("SAVE", fanpolicy.PolicyNormal)
	plan := menudebug.Plan{
		Profile: "expert-1.3k-fa-first-series-fan-v1", ExpectedModel: "EXPERT 1.3K-FA", ExpectedSerialSessionGeneration: 1,
		Capability: menudebug.CapabilityFan, OriginalValue: "normal", CandidateValue: "contest",
		Apply: []menudebug.Step{
			{Action: menudebug.ActionSet, Purpose: menudebug.PurposeChangeValue, FromFingerprint: menudebug.Analyze(normalManagement).Fingerprint, ExpectedKind: menudebug.ScreenFan, ExpectedCapability: menudebug.CapabilityFan, ExpectedValue: "contest", ExpectedSelectionContains: "FAN MANAGEMENT"},
			{Action: menudebug.ActionRight, Purpose: menudebug.PurposeEnumerate, ExpectedKind: menudebug.ScreenFan, ExpectedCapability: menudebug.CapabilityFan, ExpectedValue: "contest", ExpectedSelection: "SAVE", ExpectedSaveVisible: true},
			{Action: menudebug.ActionSet, Purpose: menudebug.PurposeSave, ExpectedKind: menudebug.ScreenHome, ExpectedStandbyHome: true},
		},
		Restore: []menudebug.Step{
			{Action: menudebug.ActionSet, Purpose: menudebug.PurposeEnterCandidate, ExpectedKind: menudebug.ScreenFan, ExpectedCapability: menudebug.CapabilityFan, ExpectedValue: "contest", ExpectedSelectionContains: "FAN MANAGEMENT"},
			{Action: menudebug.ActionSet, Purpose: menudebug.PurposeChangeValue, ExpectedKind: menudebug.ScreenFan, ExpectedCapability: menudebug.CapabilityFan, ExpectedValue: "normal", ExpectedSelectionContains: "FAN MANAGEMENT"},
			{Action: menudebug.ActionRight, Purpose: menudebug.PurposeEnumerate, ExpectedKind: menudebug.ScreenFan, ExpectedCapability: menudebug.CapabilityFan, ExpectedValue: "normal", ExpectedSelection: "SAVE", ExpectedSaveVisible: true},
			{Action: menudebug.ActionSet, Purpose: menudebug.PurposeSave, ExpectedKind: menudebug.ScreenHome, ExpectedStandbyHome: true},
		},
	}
	view, err = controller.InstallPlan(token, view.Revision, plan)
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.BeginApply(token, view.Revision)
	if err != nil {
		t.Fatal(err)
	}
	states := []display.State{contestManagement, contestSave, home, contestManagement, normalManagement, normalSave, home}
	raw.hook = func(_ api.ButtonAction, call int) {
		controller.ObserveDisplay(states[call-1], uint64(call+2), true, &rx, &operate)
	}
	menuAPI := &menuDebugAPI{opts: Options{Config: mgr, MenuDebug: controller, MenuDebugTransport: lease}, stepTimeout: time.Second}
	menuAPI.runGuardedTest(token)
	view, err = controller.Current(token)
	calls, _ := raw.snapshot()
	if err != nil || view.Phase != menudebug.PhaseAwaitingApplyVerify || calls != 3 {
		t.Fatalf("automatic apply view=%+v calls=%d err=%v", view, calls, err)
	}
	view, err = controller.Confirm(token, view.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.BeginRestore(token, view.Revision)
	if err != nil {
		t.Fatal(err)
	}
	menuAPI.runGuardedTest(token)
	view, err = controller.Current(token)
	calls, _ = raw.snapshot()
	if err != nil || view.Phase != menudebug.PhaseAwaitingRestoreVerify || calls != 7 {
		t.Fatalf("automatic restore view=%+v calls=%d err=%v", view, calls, err)
	}
}

func TestMenuDebugRunnerOwnershipSpansApplyAndRestore(t *testing.T) {
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	handoffRan := make(chan struct{})
	var callsMu sync.Mutex
	calls := 0
	menuAPI := &menuDebugAPI{guardedTestRunner: func(string) {
		callsMu.Lock()
		calls++
		call := calls
		callsMu.Unlock()
		if call == 1 {
			close(firstStarted)
			<-releaseFirst
			return
		}
		if call == 2 {
			close(handoffRan)
		}
	}}
	apply := menudebug.SessionView{ID: "same-session", Phase: menudebug.PhaseApplying}
	restore := menudebug.SessionView{ID: "same-session", Phase: menudebug.PhaseRestoring}
	menuAPI.startGuardedTest("token", apply)
	<-firstStarted
	menuAPI.startGuardedTest("token", restore)
	close(releaseFirst)
	select {
	case <-handoffRan:
	case <-time.After(time.Second):
		t.Fatal("restore handoff was dropped while the prior session runner exited")
	}
	deadline := time.Now().Add(time.Second)
	for {
		menuAPI.mu.Lock()
		active := menuAPI.runners[apply.ID]
		pending := menuAPI.runnerPending[apply.ID]
		menuAPI.mu.Unlock()
		if !active && !pending {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("session runner did not release after queued handoff")
		}
		time.Sleep(time.Millisecond)
	}
	callsMu.Lock()
	defer callsMu.Unlock()
	if calls != 2 {
		t.Fatalf("session runner calls=%d want=2", calls)
	}
}

func TestMenuDebugAbortWaitsForDispatchBoundary(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err = mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	rx, operate := false, false
	raw := &gatedButtonTransport{started: make(chan struct{}), release: make(chan struct{})}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{
		DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true,
		ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true,
		DisplayGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	authorization, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, "EXPERT 1.3K-FA", menuDebugEvidence(controller.Runtime(), menudebug.CapabilityFan))
	if err != nil {
		t.Fatal(err)
	}
	menuAPI := &menuDebugAPI{opts: Options{Config: mgr, MenuDebug: controller, MenuDebugTransport: lease}}
	sendDone := make(chan error, 1)
	go func() {
		sendDone <- menuAPI.sendAuthorized(context.Background(), token, authorization, true)
	}()
	<-raw.started
	abortDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session/abort", strings.NewReader(fmt.Sprintf(`{"expectedRevision":%d}`, authorization.Revision)))
		req.Header.Set(menuDebugTokenHeader, token)
		menuAPI.abort(rec, req)
		abortDone <- rec
	}()
	select {
	case rec := <-abortDone:
		t.Fatalf("abort returned before in-flight dispatch stopped: status=%d body=%s", rec.Code, rec.Body.String())
	case <-time.After(20 * time.Millisecond):
	}
	close(raw.release)
	if err = <-sendDone; err != nil {
		t.Fatalf("bounded in-flight dispatch failed: %v", err)
	}
	rec := <-abortDone
	if rec.Code != http.StatusOK {
		t.Fatalf("abort status=%d body=%s", rec.Code, rec.Body.String())
	}
	view, err = controller.Current(token)
	if err != nil || view.Phase != menudebug.PhaseAborted {
		t.Fatalf("abort did not become terminal: view=%+v err=%v", view, err)
	}
	raw.mu.Lock()
	defer raw.mu.Unlock()
	if raw.calls != 1 {
		t.Fatalf("commands sent after abort boundary: %d", raw.calls)
	}
}

func TestMenuDebugHTTPStartAutomaticallyDiscoversAndApplies(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err = mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	rx, operate := false, false
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	states := []display.State{
		menuDebugFirstSeriesSetupScreen("ANTENNA"),
		menuDebugFirstSeriesSetupScreen("CAT"),
		menuDebugFirstSeriesSetupScreen("MANUAL TUNE"),
		menuDebugFirstSeriesSetupScreen("DISPLAY"),
		menuDebugFirstSeriesSetupScreen("BEEP"),
		menuDebugFirstSeriesSetupScreen("START"),
		menuDebugFirstSeriesSetupScreen("TEMP/FANS"),
		menuDebugTestFanScreen("TEMPERATURE SCALE", fanpolicy.PolicyNormal),
		menuDebugTestFanScreen("FAN MANAGEMENT", fanpolicy.PolicyNormal),
		menuDebugTestFanScreen("FAN MANAGEMENT", fanpolicy.PolicyHigh),
		menuDebugTestFanScreen("SAVE", fanpolicy.PolicyHigh),
		menuDebugTestHomeScreen(),
		menuDebugFirstSeriesSetupScreen("ANTENNA"),
		menuDebugFirstSeriesSetupScreen("CAT"),
		menuDebugFirstSeriesSetupScreen("MANUAL TUNE"),
		menuDebugFirstSeriesSetupScreen("DISPLAY"),
		menuDebugFirstSeriesSetupScreen("BEEP"),
		menuDebugFirstSeriesSetupScreen("START"),
		menuDebugFirstSeriesSetupScreen("TEMP/FANS"),
		menuDebugTestFanScreen("TEMPERATURE SCALE", fanpolicy.PolicyHigh),
		menuDebugTestFanScreen("FAN MANAGEMENT", fanpolicy.PolicyHigh),
		menuDebugTestFanScreen("FAN MANAGEMENT", fanpolicy.PolicyNormal),
		menuDebugTestFanScreen("SAVE", fanpolicy.PolicyNormal),
		menuDebugTestHomeScreen(),
	}
	raw.hook = func(_ api.ButtonAction, call int) {
		controller.ObserveDisplay(states[call-1], uint64(call+1), true, &rx, &operate)
	}
	handler := NewHandler(Options{Config: mgr, FanPolicy: fanpolicy.NewController(), MenuDebug: controller, MenuDebugTransport: lease})
	armRec := httptest.NewRecorder()
	handler.ServeHTTP(armRec, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(`{"acknowledgement":"I AM IN STANDBY AND WILL NOT TRANSMIT","firmwareVersion":"1.2.3","capabilities":["fan"]}`)))
	if armRec.Code != http.StatusCreated {
		t.Fatalf("arm status=%d body=%s", armRec.Code, armRec.Body.String())
	}
	var armed struct {
		Data struct {
			Token   string                `json:"token"`
			Session menudebug.SessionView `json:"session"`
		} `json:"data"`
	}
	if err := json.NewDecoder(armRec.Body).Decode(&armed); err != nil {
		t.Fatal(err)
	}
	startRec := httptest.NewRecorder()
	startReq := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session/advance", strings.NewReader(fmt.Sprintf(`{"expectedRevision":%d,"confirmation":"begin-discovery"}`, armed.Data.Session.Revision)))
	startReq.Header.Set(menuDebugTokenHeader, armed.Data.Token)
	handler.ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", startRec.Code, startRec.Body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	var view menudebug.SessionView
	for time.Now().Before(deadline) {
		view, err = controller.Current(armed.Data.Token)
		if err == nil && view.Phase == menudebug.PhaseAwaitingApplyVerify {
			break
		}
		time.Sleep(time.Millisecond)
	}
	calls, _ := raw.snapshot()
	const applyCalls = 12
	if view.Phase != menudebug.PhaseAwaitingApplyVerify || calls != applyCalls {
		t.Fatalf("automatic discovery/apply view=%+v calls=%d want=%d err=%v", view, calls, applyCalls, err)
	}
	verifyRec := httptest.NewRecorder()
	verifyReq := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session/verification", strings.NewReader(fmt.Sprintf(`{"expectedRevision":%d,"phase":"candidate","verified":true}`, view.Revision)))
	verifyReq.Header.Set(menuDebugTokenHeader, armed.Data.Token)
	handler.ServeHTTP(verifyRec, verifyReq)
	if verifyRec.Code != http.StatusOK {
		t.Fatalf("candidate verification status=%d body=%s", verifyRec.Code, verifyRec.Body.String())
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view, err = controller.Current(armed.Data.Token)
		if err == nil && view.Phase == menudebug.PhaseAwaitingRestoreVerify {
			break
		}
		time.Sleep(time.Millisecond)
	}
	calls, _ = raw.snapshot()
	if view.Phase != menudebug.PhaseAwaitingRestoreVerify || calls != len(states) {
		t.Fatalf("automatic restore handoff view=%+v calls=%d want=%d err=%v", view, calls, len(states), err)
	}
}

func TestMenuDebugDiscoveryWriteHonorsBoundedContext(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err = mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	rx, operate := false, false
	lease := transport.NewActuationCoordinator(blockingButtonTransport{}).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{
		DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true,
		ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true,
		DisplayGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	menuAPI := &menuDebugAPI{opts: Options{Config: mgr, MenuDebug: controller, MenuDebugTransport: lease}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	view, err = menuAPI.sendDiscovery(ctx, token, view)
	if err == nil || !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) || view.Phase != menudebug.PhaseFailed {
		t.Fatalf("bounded write view=%+v err=%v", view, err)
	}
	if report := controller.Report("EXPERT 1.3K-FA", "unknown", "test"); report.Complete || len(report.Capabilities) != 1 {
		t.Fatalf("bounded transport failure report=%+v", report)
	}
}

func TestMenuDebugIncompleteReportIsVisibleButNotUploadable(t *testing.T) {
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{
		DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true,
		ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true,
		DisplayGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, "EXPERT 1.3K-FA", menuDebugEvidence(controller.Runtime(), menudebug.CapabilityFan))
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Fail(token, auth.Revision, "operator stopped test")
	if err == nil || view.Phase != menudebug.PhaseFailed {
		t.Fatalf("failed view=%+v err=%v", view, err)
	}
	uploader := &stubMenuDebugUploader{}
	menuAPI := &menuDebugAPI{opts: Options{MenuDebug: controller, MenuDebugUploader: uploader, Version: VersionInfo{Version: "test"}}, firmware: "1.2.3"}
	menuAPI.opts.Config, err = config.NewManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	preview := httptest.NewRecorder()
	previewReq := httptest.NewRequest(http.MethodGet, "/api/v1/menu-debug/report", nil)
	previewReq.Header.Set(menuDebugTokenHeader, token)
	menuAPI.report(preview, previewReq)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"complete":false`) || !strings.Contains(preview.Body.String(), `"incompletePhase":"discovering"`) {
		t.Fatalf("partial preview status=%d body=%s", preview.Code, preview.Body.String())
	}
	upload := httptest.NewRecorder()
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/report/upload", strings.NewReader(fmt.Sprintf(`{"expectedRevision":%d,"consent":true}`, view.Revision)))
	uploadReq.Header.Set(menuDebugTokenHeader, token)
	menuAPI.upload(upload, uploadReq)
	if upload.Code != http.StatusConflict || uploader.calls != 0 {
		t.Fatalf("partial upload status=%d calls=%d body=%s", upload.Code, uploader.calls, upload.Body.String())
	}
}

func TestMenuDebugExpiredReportRemainsTokenReadable(t *testing.T) {
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{
		DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true,
		ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true,
		DisplayGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, "EXPERT 1.3K-FA", menuDebugEvidence(controller.Runtime(), menudebug.CapabilityFan)); err != nil {
		t.Fatal(err)
	}
	view = controller.Tick(time.Now().Add(11 * time.Minute))
	if view.Phase != menudebug.PhaseExpired {
		t.Fatalf("expired view=%+v", view)
	}
	menuAPI := &menuDebugAPI{opts: Options{MenuDebug: controller, Version: VersionInfo{Version: "test"}}, firmware: "1.2.3"}
	preview := httptest.NewRecorder()
	previewReq := httptest.NewRequest(http.MethodGet, "/api/v1/menu-debug/report", nil)
	previewReq.Header.Set(menuDebugTokenHeader, token)
	menuAPI.report(preview, previewReq)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"phase":"expired"`) || !strings.Contains(preview.Body.String(), `"complete":false`) {
		t.Fatalf("expired preview status=%d body=%s", preview.Code, preview.Body.String())
	}
}

func TestMenuDebugRunnerTurnsAnalyzerErrorIntoImmediateFailure(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err = mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{
		DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true,
		ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true,
		DisplayGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, "EXPERT 1.3K-FA", menuDebugEvidence(controller.Runtime(), menudebug.CapabilityFan)); err != nil {
		t.Fatal(err)
	}
	unknown := display.NewState()
	unknown.SetRow(0, "UNRECOGNIZED SCREEN")
	controller.ObserveDisplay(unknown, 2, true, &rx, &operate)
	menuAPI := &menuDebugAPI{opts: Options{Config: mgr, MenuDebug: controller, MenuDebugTransport: lease}, stepTimeout: time.Second}
	menuAPI.runGuardedTest(token)
	view, err = controller.Current(token)
	if err != nil || view.Phase != menudebug.PhaseFailed || !strings.Contains(view.Failure, "not a recognized") {
		t.Fatalf("runner analyzer failure view=%+v err=%v", view, err)
	}
	if report := controller.Report("EXPERT 1.3K-FA", "unknown", "test"); report.Complete || len(report.Capabilities) != 1 {
		t.Fatalf("runner analyzer report=%+v", report)
	}
}

type mockStatusOpener struct {
	port serial.Port
}

func (m *mockStatusOpener) Open(string, int) (serial.Port, error) {
	return m.port, nil
}

type mockStatusPort struct {
	chunks [][]byte
	idx    int
}

func (m *mockStatusPort) Read(buf []byte) (int, error) {
	if m.idx >= len(m.chunks) {
		time.Sleep(10 * time.Millisecond)
		return 0, io.EOF
	}
	chunk := m.chunks[m.idx]
	m.idx++
	copy(buf, chunk)
	return len(chunk), nil
}

func (m *mockStatusPort) Write(buf []byte) (int, error) { return len(buf), nil }
func (m *mockStatusPort) Close() error                  { return nil }
func (m *mockStatusPort) SetReadTimeout(time.Duration) error {
	return nil
}
func (m *mockStatusPort) SetDTR(bool) error { return nil }
func (m *mockStatusPort) SetRTS(bool) error { return nil }

func (s *stubButtonTransport) SendButton(_ context.Context, action api.ButtonAction) (api.ActionResult, error) {
	s.mu.Lock()
	s.action = action
	s.calls++
	call := s.calls
	hook := s.hook
	if s.result.Name == "" {
		s.result.Name = action.Name
	}
	result, err := s.result, s.err
	s.mu.Unlock()
	if hook != nil {
		go hook(action, call)
	}
	return result, err
}

func (s *stubButtonTransport) snapshot() (int, api.ButtonAction) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.action
}

func (s *stubWakeTransport) SendWake(context.Context) (api.ActionResult, error) {
	if s.result.Name == "" {
		s.result.Name = "wake"
	}
	return s.result, s.err
}

func newTestHandler(store *runtime.Store, fixtures runtime.FixtureCatalog) http.Handler {
	return newTestHandlerWithTransport(store, fixtures, nil)
}

func newTestHandlerWithTransport(store *runtime.Store, fixtures runtime.FixtureCatalog, buttonTransport transport.ButtonTransport) http.Handler {
	return newTestHandlerWithOptions(store, fixtures, nil, buttonTransport, nil)
}

func newTestHandlerWithOptions(store *runtime.Store, fixtures runtime.FixtureCatalog, serialSource *runtime.SerialSource, buttonTransport transport.ButtonTransport, wakeTransport transport.WakeTransport) http.Handler {
	var statusState *runtime.StatusState
	if serialSource != nil {
		statusState = serialSource.StatusState()
	}
	if statusState == nil {
		statusState = runtime.NewStatusState(api.Status{})
	}
	return NewHandler(Options{
		IndexHTML:       []byte("ok"),
		DocsHTML:        []byte("<html>docs</html>"),
		OpenAPIJSON:     []byte(`{"openapi":"3.0.3"}`),
		ROM:             font.Builtin(),
		Store:           store,
		StatusState:     statusState,
		SerialSource:    serialSource,
		DemoState:       display.DemoState(),
		AltState:        display.DemoStateAlt(),
		Fixtures:        fixtures,
		ButtonTransport: buttonTransport,
		WakeTransport:   wakeTransport,
	})
}

func TestSnapshotEndpointReturnsCurrentRuntimeSnapshot(t *testing.T) {
	state := display.DemoState()
	store := runtime.NewStore(runtime.Snapshot{
		State:     state,
		Telemetry: api.Telemetry{Band: "20m", Source: "fixture:home", TX: boolPtr(false)},
		Frame:     api.FrameInfo{Source: "fixtures/home.bin", Length: 371},
		FrameKind: "home",
		Source:    "fixture:home",
		Sequence:  3,
	})

	handler := newTestHandler(store, runtime.FixtureCatalog{
		States: map[string]display.State{"home": state},
		Frames: map[string]api.FrameInfo{"home": {Source: "fixtures/home.bin", Length: 371}},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/runtime/snapshot", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var got runtime.Snapshot
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Sequence != 3 {
		t.Fatalf("sequence = %d, want 3", got.Sequence)
	}
	if got.Telemetry.Band != "20m" {
		t.Fatalf("band = %q, want 20m", got.Telemetry.Band)
	}
}

func TestV1SnapshotEndpointReturnsEnvelope(t *testing.T) {
	state := display.DemoState()
	store := runtime.NewStore(runtime.Snapshot{
		State:     state,
		Telemetry: api.Telemetry{Band: "20m", Source: "fixture:home", TX: boolPtr(false)},
		Frame:     api.FrameInfo{Source: "fixtures/home.bin", Length: 371},
		FrameKind: "home",
		Source:    "fixture:home",
		Sequence:  3,
	})

	handler := newTestHandler(store, runtime.FixtureCatalog{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/snapshot", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool             `json:"success"`
		Data    runtime.Snapshot `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Data.Sequence != 3 {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestStateEndpointDefaultsToRuntimeSnapshot(t *testing.T) {
	snapshotState := display.DemoStateAlt()
	store := runtime.NewStore(runtime.Snapshot{State: snapshotState, FrameKind: "home", Sequence: 1})

	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/state", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var got display.State
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got != snapshotState {
		t.Fatal("state endpoint did not return runtime snapshot state")
	}
}

func TestV1DisplayStateEndpointReturnsEnvelope(t *testing.T) {
	snapshotState := display.DemoStateAlt()
	store := runtime.NewStore(runtime.Snapshot{State: snapshotState, FrameKind: "home", Sequence: 7, Source: "fixture:home"})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/display/state", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool                 `json:"success"`
		Data    displayStateResponse `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Data.Sequence != 7 || body.Data.FrameKind != "home" || body.Data.State != snapshotState {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestStateEndpointSupportsFixtureSelectionWithoutTouchingRuntime(t *testing.T) {
	fixtureState := display.DemoState()
	runtimeState := display.DemoStateAlt()
	store := runtime.NewStore(runtime.Snapshot{State: runtimeState, FrameKind: "home", Sequence: 5})

	handler := newTestHandler(store, runtime.FixtureCatalog{
		States: map[string]display.State{"panel": fixtureState},
		Frames: map[string]api.FrameInfo{"panel": {Source: "fixtures/panel.bin"}},
	})

	req := httptest.NewRequest(http.MethodGet, "/state?kind=panel", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var got display.State
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got != fixtureState {
		t.Fatal("fixture state was not returned")
	}
	if store.Current().Sequence != 5 {
		t.Fatal("runtime snapshot should not be mutated by fixture selection")
	}
}

func TestV1DisplayFrameEndpointSupportsFixtureSelection(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Frame: api.FrameInfo{Source: "runtime", Length: 1}, FrameKind: "home", Sequence: 2})
	handler := newTestHandler(store, runtime.FixtureCatalog{
		Frames: map[string]api.FrameInfo{"panel": {Source: "fixtures/panel.bin", Length: 371}},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/display/frame?kind=panel", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool          `json:"success"`
		Data    api.FrameInfo `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Data.Source != "fixtures/panel.bin" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestV1TelemetryEndpointReturnsEnvelope(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Telemetry: api.Telemetry{Band: "20m", Source: "fixture:home", TX: boolPtr(false)}})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/telemetry", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var body struct {
		Success bool          `json:"success"`
		Data    api.Telemetry `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Data.Band != "20m" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestV1StatusEndpointReturnsEnvelope(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Telemetry: api.Telemetry{
		Band:               "20m",
		OperatingState:     "standby",
		Antenna:            "4b",
		AntennaBank:        "A",
		TemperatureDisplay: "22 C",
		Source:             "serial",
		Confidence:         "display-derived",
		Provenance:         "display-frame",
		TX:                 boolPtr(false),
	}})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool       `json:"success"`
		Data    api.Status `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success {
		t.Fatalf("unexpected body: %+v", body)
	}
	if body.Data.Band != "20m" || body.Data.OperatingState != "standby" || body.Data.Source != "serial" {
		t.Fatalf("unexpected status payload: %+v", body.Data)
	}
	if body.Data.ActiveAlarms != nil {
		t.Fatalf("activeAlarms = %v, want nil when unknown", body.Data.ActiveAlarms)
	}
}

func TestV1StatusEndpointPrefersProtocolNativeStatusAfterStatusPoll(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Telemetry: api.Telemetry{
		Band:           "20m",
		Source:         "serial",
		Confidence:     "display-derived",
		Provenance:     "display-frame",
		OperatingState: "standby",
	}})
	statusFrame, err := os.ReadFile("../protocol/testdata/status_response_example.bin")
	if err != nil {
		t.Fatalf("ReadFile status fixture: %v", err)
	}
	serialSource := runtime.NewSerialSource(runtime.SerialSourceConfig{
		Port:        "/dev/ttyTEST0",
		ReadTimeout: 10 * time.Millisecond,
		ReadSize:    512,
		MinFrameLen: 64,
		MaxBuffer:   8192,
	}, &mockStatusOpener{port: &mockStatusPort{chunks: [][]byte{statusFrame}}}, runtime.Update{})

	ctx, cancel := context.WithCancel(context.Background())
	serialSource.Start(ctx)
	time.Sleep(100 * time.Millisecond)
	cancel()

	handler := newTestHandlerWithOptions(store, runtime.FixtureCatalog{}, serialSource, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool       `json:"success"`
		Data    api.Status `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Data.Provenance != "status-poll" || body.Data.ModelName != "EXPERT 2K-FA" || body.Data.BandCode != "00" || body.Data.BandText != "160m" {
		t.Fatalf("unexpected protocol-native status payload: %+v", body.Data)
	}
}

func TestV1StatusEndpointUsesFresherDisplayOnlyFieldsOverStaleProtocolSnapshot(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	statusState := runtime.NewStatusState(api.Status{})
	statusState.UpdateProtocolNative(api.Status{Telemetry: api.Telemetry{
		OperatingState: "standby",
		Mode:           "standby",
		OutputLevel:    "LOW",
		Source:         "serial",
		Confidence:     "protocol-native",
		Provenance:     "status-poll",
	}})
	time.Sleep(10 * time.Millisecond)
	store.Apply(runtime.Update{Telemetry: api.Telemetry{
		OperatingState: "operate",
		Mode:           "operate",
		OutputLevel:    "HIGH",
		Source:         "serial",
		Confidence:     "display-derived",
		Provenance:     "display-frame",
	}})

	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		DocsHTML:    []byte("<html>docs</html>"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: statusState,
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool       `json:"success"`
		Data    api.Status `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Data.Provenance != "status-poll" {
		t.Fatalf("provenance = %q, want status-poll", body.Data.Provenance)
	}
	if body.Data.OperatingState != "operate" || body.Data.Mode != "operate" {
		t.Fatalf("expected status endpoint to favor fresher display-only fields, got %+v", body.Data)
	}
	if body.Data.OutputLevel != "LOW" {
		t.Fatalf("outputLevel = %q, want protocol-native LOW", body.Data.OutputLevel)
	}
}

func TestV1StatusEndpointIgnoresSerialFallbackWithoutStatusPollProvenance(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Telemetry: api.Telemetry{
		Band:           "20m",
		Source:         "serial",
		Confidence:     "display-derived",
		Provenance:     "display-frame",
		OperatingState: "standby",
	}})
	serialSource := runtime.NewSerialSource(runtime.SerialSourceConfig{Port: "/dev/null"}, nil, runtime.Update{Telemetry: api.Telemetry{
		Band:           "6m",
		Source:         "serial",
		Confidence:     "protocol-native",
		Provenance:     "display-frame",
		OperatingState: "operate",
		ModelName:      "EXPERT 2K-FA",
	}})

	handler := newTestHandlerWithOptions(store, runtime.FixtureCatalog{}, serialSource, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var body struct {
		Success bool       `json:"success"`
		Data    api.Status `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Data.Provenance != "display-frame" || body.Data.Band != "20m" {
		t.Fatalf("unexpected fallback status payload: %+v", body.Data)
	}
}

func TestSettingsUpdateMergePrefersCurrentValuesAndLegacyAliases(t *testing.T) {
	current := config.Settings{
		SerialPort:                  "/dev/ttyUSB0",
		ListenAddress:               ":8088",
		PollIntervalMs:              250,
		DisplayPollingEnabled:       true,
		StatusPollingEnabled:        true,
		SerialBaudRate:              115200,
		SerialReadTimeoutMs:         250,
		StatusPollCommandEnabled:    true,
		StatusPollIntervalMs:        500,
		SerialAssertDTR:             true,
		SerialAssertRTS:             true,
		PanelModelLabel:             "OLD",
		InputLabels:                 map[string]string{"1": "Old input"},
		AntennaLabels:               map[string]string{"4": "Old ant"},
		SafetyMonitoringEnabled:     true,
		OvertemperatureStandbyArmed: true,
		TemperatureWarningC:         70,
		TemperatureTripC:            80,
		TemperatureResetC:           65,
		SWRWarning:                  2,
		SWRTrip:                     3,
		AutomaticFanPolicyEnabled:   true,
		FanHighTemperatureC:         65,
		FanNormalTemperatureC:       55,
		FanDisplayProfile:           config.FanDisplayProfileFirstSeries,
		FanPolicyFirmwareVersion:    "Rel.26_03_24_A",
		MenuDebugEnabled:            true,
	}
	falseVal := false
	interval := 900
	pollInterval := 500
	serialPort := "/dev/ttyUSB1"
	listenAddress := ":9090"
	merged := mergeSettingsRequest(current, settingsRequest{
		SerialPort:            &serialPort,
		ListenAddress:         &listenAddress,
		PollIntervalMs:        &pollInterval,
		DisplayPollingEnabled: &falseVal,
		SerialPollEnabled:     &falseVal,
		SerialPollIntervalMs:  &interval,
	})
	if merged.DisplayPollingEnabled {
		t.Fatal("DisplayPollingEnabled = true, want false")
	}
	if merged.StatusPollCommandEnabled {
		t.Fatal("StatusPollCommandEnabled = true, want false from legacy alias")
	}
	if merged.StatusPollIntervalMs != 900 {
		t.Fatalf("legacy alias merge mismatch: %+v", merged)
	}
	if merged.StatusPollingEnabled != current.StatusPollingEnabled || merged.SerialBaudRate != current.SerialBaudRate || merged.SerialReadTimeoutMs != current.SerialReadTimeoutMs {
		t.Fatalf("unrelated current fields were not preserved: %+v", merged)
	}
	if !merged.SafetyMonitoringEnabled || !merged.OvertemperatureStandbyArmed || merged.TemperatureWarningC != 70 || merged.TemperatureTripC != 80 || merged.TemperatureResetC != 65 || merged.SWRWarning != 2 || merged.SWRTrip != 3 {
		t.Fatalf("omitted safety monitoring fields were not preserved: %+v", merged)
	}
	if !merged.AutomaticFanPolicyEnabled || merged.FanHighTemperatureC != 65 || merged.FanNormalTemperatureC != 55 || merged.FanDisplayProfile != config.FanDisplayProfileFirstSeries || merged.FanPolicyFirmwareVersion != "Rel.26_03_24_A" {
		t.Fatalf("omitted fan policy fields were not preserved: %+v", merged)
	}
	if !merged.MenuDebugEnabled {
		t.Fatal("omitted menu debug setting was not preserved")
	}
	if merged.PanelModelLabel != "OLD" || merged.InputLabels["1"] != "Old input" || merged.AntennaLabels["4"] != "Old ant" {
		t.Fatalf("omitted station labels were not preserved, got panel=%q inputs=%+v antennas=%+v", merged.PanelModelLabel, merged.InputLabels, merged.AntennaLabels)
	}

	panelModelLabel := "N0CALL"
	inputLabels := map[string]string{"2": "ANAN G2"}
	antennaLabels := map[string]string{"4": "Hexbeam"}
	merged = mergeSettingsRequest(current, settingsRequest{
		PanelModelLabel: &panelModelLabel,
		InputLabels:     &inputLabels,
		AntennaLabels:   &antennaLabels,
	})
	if merged.PanelModelLabel != "N0CALL" || merged.InputLabels["2"] != "ANAN G2" || merged.AntennaLabels["4"] != "Hexbeam" {
		t.Fatalf("station labels not merged as replacement: %+v", merged)
	}
	firmware := "Rel.26_03_24_B"
	merged = mergeSettingsRequest(current, settingsRequest{FanPolicyFirmwareVersion: &firmware})
	if merged.FanPolicyFirmwareVersion != firmware {
		t.Fatalf("firmware binding replacement not merged: %+v", merged)
	}
}

func TestV1SettingsPersistsMenuDebugEnabled(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := NewHandler(Options{
		Config:      mgr,
		StatusState: runtime.NewStatusState(api.Status{}),
		FanPolicy:   fanpolicy.NewController(),
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"menuDebugEnabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !mgr.Get().Settings.MenuDebugEnabled {
		t.Fatal("menuDebugEnabled was not persisted")
	}

	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), `"menuDebugEnabled":true`) {
		t.Fatalf("GET status = %d body=%s", getRec.Code, getRec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"menuDebugEnabled":false}`)))
	if rec.Code != http.StatusOK || mgr.Get().Settings.MenuDebugEnabled {
		t.Fatalf("disable status = %d settings=%+v body=%s", rec.Code, mgr.Get().Settings, rec.Body.String())
	}
}

func TestV1SettingsUpdateCheckPatchPreservesOptOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	mgr, err := config.NewManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(Options{Config: mgr})
	for _, body := range []string{`{"updateCheckEnabled":false}`, `{"panelModelLabel":"My amp"}`} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(body)))
		if rec.Code != http.StatusOK || mgr.Get().Settings.UpdateCheckEnabled {
			t.Fatalf("patch %s: status=%d body=%s", body, rec.Code, rec.Body.String())
		}
	}
	reloaded, err := config.NewManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Get().Settings.UpdateCheckEnabled {
		t.Fatal("opt-out did not survive reload")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
	if !strings.Contains(rec.Body.String(), `"updateCheckEnabled":false`) {
		t.Fatal(rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"updateCheckEnabled":true}`)))
	if rec.Code != http.StatusOK || !mgr.Get().Settings.UpdateCheckEnabled {
		t.Fatalf("enable: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestV1SettingsUploadPolicyPatchPreservesOptOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	mgr, err := config.NewManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(Options{Config: mgr, StatusState: runtime.NewStatusState(api.Status{})})
	for _, body := range []string{`{"menuReportUploadsEnabled":false}`, `{"panelModelLabel":"My amp"}`} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(body)))
		if rec.Code != http.StatusOK || mgr.Get().Settings.MenuReportUploadsEnabled {
			t.Fatalf("patch %s: status=%d body=%s settings=%+v", body, rec.Code, rec.Body.String(), mgr.Get().Settings)
		}
	}
	reloaded, err := config.NewManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Get().Settings.MenuReportUploadsEnabled {
		t.Fatal("opt-out did not survive reload")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
	if !strings.Contains(rec.Body.String(), `"menuReportUploadsEnabled":false`) {
		t.Fatal(rec.Body.String())
	}
}

func TestV1SettingsPersistsDisabledSerialControlLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "expert-amp-server.json")
	mgr, err := config.NewManager(path, ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := NewHandler(Options{
		Config:      mgr,
		StatusState: runtime.NewStatusState(api.Status{}),
		FanPolicy:   fanpolicy.NewController(),
	})

	initial := httptest.NewRecorder()
	handler.ServeHTTP(initial, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
	if initial.Code != http.StatusOK || !strings.Contains(initial.Body.String(), `"serialAssertDTR":false`) || !strings.Contains(initial.Body.String(), `"serialAssertRTS":false`) {
		t.Fatalf("default serial control lines: status=%d body=%s", initial.Code, initial.Body.String())
	}
	for _, body := range []string{`{"serialAssertDTR":true,"serialAssertRTS":true}`, `{"panelModelLabel":"Test"}`} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(body)))
		if got := mgr.Get().Settings; rec.Code != http.StatusOK || !got.SerialAssertDTR || !got.SerialAssertRTS {
			t.Fatalf("explicit true or partial-save preservation failed: status=%d settings=%+v body=%s", rec.Code, got, rec.Body.String())
		}
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"serialAssertDTR": false,
		"serialAssertRTS": false
	}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"serialAssertDTR":false`) || !strings.Contains(rec.Body.String(), `"serialAssertRTS":false`) {
		t.Fatalf("response omitted explicit false serial settings: %s", rec.Body.String())
	}
	if got := mgr.Get().Settings; got.SerialAssertDTR || got.SerialAssertRTS {
		t.Fatalf("manager did not retain explicit false serial settings: %+v", got)
	}

	reloaded, err := config.NewManager(path, ":8088")
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	if got := reloaded.Get().Settings; got.SerialAssertDTR || got.SerialAssertRTS {
		t.Fatalf("API values did not survive reload: %+v", got)
	}
}

func TestMenuDebugSessionArmsAndRechecksSafetyBeforeEveryWrite(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err := mgr.Update(settings); err != nil {
		t.Fatal(err)
	}

	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	coordinator := transport.NewActuationCoordinator(raw)
	lease := coordinator.Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	home := display.NewState()
	home.SetRow(6, "IN  BAND ANT BNK  CAT   OUT   SWR   TEMP")
	rx, operate := false, false
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(home, 1, true, &rx, &operate)
	handler := NewHandler(Options{Config: mgr, FanPolicy: fanpolicy.NewController(), MenuDebug: controller, MenuDebugTransport: lease, Version: VersionInfo{Version: "v0.3.2"}})

	armRec := httptest.NewRecorder()
	handler.ServeHTTP(armRec, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(`{"acknowledgement":"I AM IN STANDBY AND WILL NOT TRANSMIT","firmwareVersion":"1.2.3","capabilities":["fan","bank"]}`)))
	if armRec.Code != http.StatusCreated {
		t.Fatalf("arm status=%d body=%s", armRec.Code, armRec.Body.String())
	}
	var armed struct {
		Data struct {
			Token   string                `json:"token"`
			Session menudebug.SessionView `json:"session"`
		} `json:"data"`
	}
	if err := json.NewDecoder(armRec.Body).Decode(&armed); err != nil {
		t.Fatal(err)
	}
	if armed.Data.Token == "" {
		t.Fatal("arm response omitted token")
	}

	advance := func(revision uint64) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session/advance", strings.NewReader(fmt.Sprintf(`{"expectedRevision":%d,"confirmation":"begin-discovery"}`, revision)))
		req.Header.Set(menuDebugTokenHeader, armed.Data.Token)
		handler.ServeHTTP(rec, req)
		return rec
	}
	first := advance(armed.Data.Session.Revision)
	deadline := time.Now().Add(time.Second)
	for calls, _ := raw.snapshot(); calls == 0 && time.Now().Before(deadline); calls, _ = raw.snapshot() {
		time.Sleep(time.Millisecond)
	}
	calls, action := raw.snapshot()
	if first.Code != http.StatusAccepted || calls != 1 || action.Name != "set" {
		t.Fatalf("first status=%d calls=%d action=%q body=%s", first.Code, calls, action.Name, first.Body.String())
	}
	var firstBody struct {
		Data menuDebugSessionResponse `json:"data"`
	}
	if err := json.NewDecoder(first.Body).Decode(&firstBody); err != nil {
		t.Fatal(err)
	}

	tx := true
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &tx}, RecentContact: true}, 2)
	setup := display.NewState()
	setup.SetRow(0, "SETUP OPTIONS vs. INPUT 1")
	setup.SetRow(3, "MANUAL TUNE   TEMP/FANS      BANK")
	setup.SetRow(1, "ANTENNA")
	for col := 0; col < len("ANTENNA"); col++ {
		setup.SetAttr(1, col, 1)
	}
	controller.ObserveDisplay(setup, 2, true, &rx, &operate)
	deadline = time.Now().Add(time.Second)
	var stopped menudebug.SessionView
	for time.Now().Before(deadline) {
		stopped, err = controller.Current(armed.Data.Token)
		if err == nil && stopped.Phase == menudebug.PhaseFailed {
			break
		}
		time.Sleep(time.Millisecond)
	}
	calls, _ = raw.snapshot()
	if stopped.Phase != menudebug.PhaseFailed || calls != 1 || !strings.Contains(stopped.Failure, "STANDBY/RX") {
		t.Fatalf("stopped=%+v calls=%d", stopped, calls)
	}
}

func TestMenuDebugAuthorizedWriteRechecksFrozenModel(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err = mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.5K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true, ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true, DisplayGeneration: 1, StatusGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	menuAPI := &menuDebugAPI{opts: Options{Config: mgr, MenuDebug: controller, MenuDebugTransport: lease}}
	err = menuAPI.sendAuthorized(context.Background(), token, menudebug.ActionAuthorization{Action: menudebug.ActionSet, Revision: view.Revision, ExpectedModel: "EXPERT 1.3K-FA"}, true)
	if err == nil || !strings.Contains(err.Error(), "model changed") {
		t.Fatalf("changed-model write error = %v", err)
	}
	if raw.calls != 0 {
		t.Fatalf("model-mismatched write reached transport %d times", raw.calls)
	}
}

func TestMenuDebugDiscoveryWriteRejectsModelChangeBeforeDispatch(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err = mgr.Update(settings); err != nil {
		t.Fatal(err)
	}

	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{
		DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true,
		ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true,
		DisplayGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, controller.Runtime().Status.ModelName, menuDebugEvidence(controller.Runtime(), menudebug.CapabilityFan))
	if err != nil {
		t.Fatal(err)
	}
	if auth.ExpectedModel != "EXPERT 1.3K-FA" || auth.ExpectedSerialSessionGeneration != 1 {
		t.Fatalf("discovery authorization = %+v", auth)
	}

	controller.ObserveStatusFromSerialSession(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.5K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 2, 1)
	menuAPI := &menuDebugAPI{opts: Options{Config: mgr, MenuDebug: controller, MenuDebugTransport: lease}}
	err = menuAPI.sendAuthorized(context.Background(), token, auth, true)
	if err == nil {
		t.Fatalf("changed-model discovery write error = %v", err)
	}
	failed, currentErr := controller.Current(token)
	if currentErr != nil || failed.Phase != menudebug.PhaseFailed || !strings.Contains(failed.Failure, "model changed") {
		t.Fatalf("changed model did not invalidate session: view=%+v err=%v", failed, currentErr)
	}
	if raw.calls != 0 {
		t.Fatalf("model-mismatched discovery write reached transport %d times", raw.calls)
	}
}

func TestMenuDebugArmAutoClearsOnlySafeCompletedNormalOverride(t *testing.T) {
	tests := []struct {
		name          string
		policy        string
		ack           string
		debugEnabled  bool
		overtempArmed bool
		automatic     bool
		homeDisplay   bool
		wantStatus    int
		wantCleared   bool
	}{
		{"safe Normal override", fanpolicy.PolicyNormal, menudebug.Acknowledgement, true, false, false, true, http.StatusCreated, true},
		{"bad acknowledgement", fanpolicy.PolicyNormal, "wrong", true, false, false, true, http.StatusConflict, false},
		{"debug disabled", fanpolicy.PolicyNormal, menudebug.Acknowledgement, false, false, false, true, http.StatusConflict, false},
		{"overtemperature armed", fanpolicy.PolicyNormal, menudebug.Acknowledgement, true, true, false, true, http.StatusConflict, false},
		{"automatic policy enabled", fanpolicy.PolicyNormal, menudebug.Acknowledgement, true, false, true, true, http.StatusConflict, false},
		{"not at home", fanpolicy.PolicyNormal, menudebug.Acknowledgement, true, false, false, false, http.StatusConflict, false},
		{"Contest override", fanpolicy.PolicyHigh, menudebug.Acknowledgement, true, false, false, true, http.StatusConflict, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
			if err != nil {
				t.Fatal(err)
			}
			settings := mgr.Get().Settings
			settings.MenuDebugEnabled = tc.debugEnabled
			settings.AutomaticFanPolicyEnabled = tc.automatic
			settings.SafetyMonitoringEnabled = tc.overtempArmed
			settings.OvertemperatureStandbyArmed = tc.overtempArmed
			if tc.overtempArmed {
				settings.TemperatureWarningC = 70
				settings.TemperatureTripC = 75
				settings.TemperatureResetC = 65
			}
			if _, err := mgr.Update(settings); err != nil {
				t.Fatal(err)
			}

			rx, operate := false, false
			status := api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx, Provenance: "status-poll"}, RecentContact: true}
			menuController := menudebug.NewController(nil)
			menuController.ObserveStatus(status, 1)
			menuDisplay := menuDebugTestHomeScreen()
			if !tc.homeDisplay {
				menuDisplay = menuDebugTestFanScreen("FAN MANAGEMENT", tc.policy)
			}
			menuController.ObserveDisplay(menuDisplay, 1, true, &rx, &operate)

			fanController := completedFanOverrideController(t, status, tc.policy, &rx, &operate)
			handler := NewHandler(Options{Config: mgr, FanPolicy: fanController, MenuDebug: menuController})
			body := fmt.Sprintf(`{"acknowledgement":%q,"firmwareVersion":"1.2.3","capabilities":["fan","bank"]}`, tc.ack)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(body)))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			var response struct {
				Data menuDebugSessionResponse `json:"data"`
			}
			if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
				t.Fatal(err)
			}
			if response.Data.FanOverrideAutoCleared != tc.wantCleared {
				t.Fatalf("fanOverrideAutoCleared=%v want=%v body=%s", response.Data.FanOverrideAutoCleared, tc.wantCleared, rec.Body.String())
			}
			if fanController.Current().ManualOverride.Active == tc.wantCleared {
				t.Fatalf("manual override active=%v after response: %+v", fanController.Current().ManualOverride.Active, fanController.Current())
			}
		})
	}
}

func TestMenuDebugArmDoesNotClearNormalOverrideWhenSessionAlreadyActive(t *testing.T) {
	_, menuController, fanController, handler := menuDebugNormalOverrideFixture(t, nil)
	body := `{"acknowledgement":"I AM IN STANDBY AND WILL NOT TRANSMIT","firmwareVersion":"1.2.3","capabilities":["fan","bank"]}`
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(body)))
	if first.Code != http.StatusCreated {
		t.Fatalf("first arm status=%d body=%s", first.Code, first.Body.String())
	}
	if err := fanController.SetManualOverride(fanpolicy.PolicyNormal, 0); err != nil {
		t.Fatal(err)
	}
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(body)))
	if second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), "already active") {
		t.Fatalf("second arm status=%d body=%s", second.Code, second.Body.String())
	}
	if !fanController.Current().ManualOverride.Active {
		t.Fatal("active-session rejection silently cleared the Normal override")
	}
	view, err := menuController.Current("")
	if err == nil || view.Phase != menudebug.PhaseArmed {
		t.Fatalf("original armed session changed: view=%+v err=%v", view, err)
	}
}

func TestMenuDebugArmCancelsProvisionalSessionWhenOverridePersistenceFails(t *testing.T) {
	_, menuController, fanController, handler := menuDebugNormalOverrideFixture(t, func(fanpolicy.PersistentState) error {
		return errors.New("disk unavailable")
	})
	body := `{"acknowledgement":"I AM IN STANDBY AND WILL NOT TRANSMIT","firmwareVersion":"1.2.3","capabilities":["fan","bank"]}`
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(body)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "persist cleared Normal fan override") {
		t.Fatalf("arm status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !fanController.Current().ManualOverride.Active {
		t.Fatal("persistence failure did not retain the Normal override")
	}
	view, _ := menuController.Current("")
	if view.Phase != menudebug.PhaseAborted {
		t.Fatalf("provisional session was not cancelled: %+v", view)
	}
}

func menuDebugNormalOverrideFixture(t *testing.T, persist fanpolicy.StatePersistence) (*config.Manager, *menudebug.Controller, *fanpolicy.Controller, http.Handler) {
	t.Helper()
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	settings.AutomaticFanPolicyEnabled = false
	if _, err := mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	rx, operate := false, false
	status := api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx, Provenance: "status-poll"}, RecentContact: true}
	menuController := menudebug.NewController(nil)
	menuController.ObserveStatus(status, 1)
	menuController.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	fanController := completedFanOverrideControllerWithPersistence(t, status, fanpolicy.PolicyNormal, &rx, &operate, persist)
	handler := NewHandler(Options{Config: mgr, FanPolicy: fanController, MenuDebug: menuController})
	return mgr, menuController, fanController, handler
}

func completedFanOverrideController(t *testing.T, status api.Status, policy string, rx, operate *bool) *fanpolicy.Controller {
	return completedFanOverrideControllerWithPersistence(t, status, policy, rx, operate, nil)
}

func completedFanOverrideControllerWithPersistence(t *testing.T, status api.Status, policy string, rx, operate *bool, persist fanpolicy.StatePersistence) *fanpolicy.Controller {
	t.Helper()
	controller := fanpolicy.NewController()
	controller.ConfigurePersistence(fanpolicy.PersistentState{ManualOverride: policy}, false, persist)
	settings := fanpolicy.Settings{DisplayProfile: fanpolicy.SupportedDisplayProfile, HighTemperatureC: 50, NormalTemperatureC: 42}
	controller.Observe(status, settings)
	fanScreen := menuDebugTestFanScreen("FAN MANAGEMENT", policy)
	if selected, observedPolicy, ok := fanpolicy.NormalContestFanScreen(fanScreen); !ok {
		t.Fatalf("fan fixture was not recognized: selected=%q policy=%q", selected, observedPolicy)
	}
	controller.ObserveDisplay(fanpolicy.DisplayObservation{State: fanScreen, Generation: 1, TX: rx, Operate: operate})
	controller.ObserveDisplay(fanpolicy.DisplayObservation{State: menuDebugTestFanScreen("SAVE", policy), Generation: 2, TX: rx, Operate: operate})
	controller.ObserveDisplay(fanpolicy.DisplayObservation{State: menuDebugTestStoringScreen(), Generation: 3, TX: rx, Operate: operate})
	controller.ObserveDisplay(fanpolicy.DisplayObservation{State: menuDebugTestHomeScreen(), Generation: 4, TX: rx, Operate: operate})
	view := controller.Current()
	if view.CurrentPolicy != policy || view.CurrentPolicyConfidence != "verified-live" || !view.ManualOverride.Active {
		t.Fatalf("failed to build completed %s override fixture: %+v", policy, view)
	}
	return controller
}

func menuDebugTestHomeScreen() display.State {
	state := menuDebugTestBlankScreen()
	state.SetRow(1, "                       EXPERT 1.3K-FA")
	state.SetRow(2, "                       Solid State")
	state.SetRow(3, "                       Fully Automatic")
	state.SetRow(4, "                Standby")
	state.SetRow(6, "IN  BAND ANT BNK  CAT   OUT   SWR   TEMP")
	return state
}

func menuDebugTestFanScreen(selected, policy string) display.State {
	state := menuDebugTestBlankScreen()
	displayPolicy := strings.ToUpper(strings.TrimSpace(policy))
	if policy == fanpolicy.PolicyHigh {
		displayPolicy = "CONTEST"
	}
	state.SetRow(0, "          TEMPERATURE AND FANS")
	state.SetRow(2, "   TEMPERATURE SCALE   CELSIUS")
	state.SetRow(3, "   FAN MANAGEMENT      "+displayPolicy)
	state.SetRow(4, "                                  SAVE")
	if selected == "TEMPERATURE SCALE" {
		for col := 2; col < 21; col++ {
			state.SetAttr(2, col, 1)
		}
	} else if selected == "FAN MANAGEMENT" {
		for col := 2; col < 18; col++ {
			state.SetAttr(3, col, 1)
		}
	} else {
		for col := 32; col < 39; col++ {
			state.SetAttr(4, col, 1)
		}
	}
	return state
}

func menuDebugFirstSeriesSetupScreen(selected string) display.State {
	state := menuDebugTestBlankScreen()
	state.SetRow(0, "       SETUP OPTIONS vs. INPUT 2")
	state.SetRow(1, " ANTENNA       BEEP    On     TUN ANT")
	state.SetRow(2, " CAT           START   Stby   RX  ANT")
	state.SetRow(3, " MANUAL TUNE   TEMP/FANS      BANK")
	state.SetRow(4, " DISPLAY       ALARMS LOG     EXIT")
	state.SetRow(7, " [  ][  ]:SELECT          [SET]:CONFIRM")
	positions := map[string][3]int{
		"ANTENNA":     {1, 0, 13},
		"CAT":         {2, 0, 13},
		"MANUAL TUNE": {3, 0, 13},
		"DISPLAY":     {4, 0, 13},
		"BEEP":        {1, 14, 28},
		"START":       {2, 14, 28},
		"TEMP/FANS":   {3, 14, 28},
	}
	position := positions[selected]
	for col := position[1]; col < position[2]; col++ {
		state.SetAttr(position[0], col, 1)
	}
	return state
}

func menuDebugTestStoringScreen() display.State {
	state := menuDebugTestBlankScreen()
	state.SetRow(0, "          TEMPERATURE AND FANS")
	state.SetRow(2, "             STORING DATA!")
	state.SetRow(6, "         SAVE SETTINGS AND EXIT")
	return state
}

func menuDebugTestBlankScreen() display.State {
	state := display.NewState()
	for row := 0; row < display.Rows; row++ {
		state.SetRow(row, strings.Repeat(" ", display.Cols))
	}
	return state
}

func TestMenuDebugRejectsHostileFirmwareAndUploadWithoutConfiguredUploader(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err := mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	controller := menudebug.NewController(nil)
	handler := NewHandler(Options{Config: mgr, MenuDebug: controller})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(`{"acknowledgement":"I AM IN STANDBY AND WILL NOT TRANSMIT","firmwareVersion":"http://192.0.2.2/dev/ttyUSB0","capabilities":["fan"]}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("hostile firmware status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, firmware := range []string{"station.local", "www.example.com", "1.station.local", "v1.station.local", "FW1 station.local"} {
		rec = httptest.NewRecorder()
		body := fmt.Sprintf(`{"acknowledgement":%q,"firmwareVersion":%q,"capabilities":["fan"]}`, menudebug.Acknowledgement, firmware)
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("hostname firmware %q status=%d body=%s", firmware, rec.Code, rec.Body.String())
		}
	}

	rx, operate := false, false
	home := display.NewState()
	home.SetRow(6, "IN  BAND ANT BNK  CAT   OUT   SWR   TEMP")
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(home, 1, true, &rx, &operate)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(`{"acknowledgement":"I AM IN STANDBY AND WILL NOT TRANSMIT","firmwareVersion":"Rel.26_03_24_A","capabilities":["fan"]}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("valid arm status=%d body=%s", rec.Code, rec.Body.String())
	}
	var armed struct {
		Data struct {
			Token   string                `json:"token"`
			Session menudebug.SessionView `json:"session"`
		} `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&armed); err != nil {
		t.Fatal(err)
	}

	rec = httptest.NewRecorder()
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/report/upload", strings.NewReader(fmt.Sprintf(`{"expectedRevision":%d,"consent":true}`, armed.Data.Session.Revision)))
	uploadReq.Header.Set(menuDebugTokenHeader, armed.Data.Token)
	handler.ServeHTTP(rec, uploadReq)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestThirdSeriesCandidateEntryRequiresFanNoiseConfirmLegend(t *testing.T) {
	state := display.NewState()
	state.SetRow(0, "       SETUP OPTIONS vs. INPUT 2")
	state.SetRow(1, " CONFIG        DISPLAY      ALARMS LOG")
	state.SetRow(2, " ANTENNA       BEEP    On   TUN ANT")
	state.SetRow(3, " CAT           START   Oprt RX ANT")
	state.SetRow(4, " MANUAL TUNE   TEMP.   F    FAN NOISE")
	state.SetRow(5, "                              EXIT")
	state.SetRow(7, " [  ][  ]:SELECT          [SET]:CONFIRM")
	start := strings.Index(" MANUAL TUNE   TEMP.   F    FAN NOISE", "FAN NOISE")
	for col := start; col < start+len("FAN NOISE"); col++ {
		state.SetAttr(4, col, 1)
	}
	runtime := menudebug.RuntimeSnapshot{Screen: menudebug.Analyze(state)}
	if err := validateMenuDebugCandidateEntry(runtime, menudebug.CapabilityFan); err != nil {
		t.Fatalf("confirmed FAN NOISE entry rejected: %v", err)
	}

	state.SetRow(7, " [  ][  ]:SELECT           [SET]:CHANGE")
	runtime.Screen = menudebug.Analyze(state)
	if err := validateMenuDebugCandidateEntry(runtime, menudebug.CapabilityFan); err == nil || !strings.Contains(err.Error(), "[SET]:CONFIRM") {
		t.Fatalf("unsafe Third Series entry error = %v", err)
	}

	fan := display.NewState()
	fan.SetRow(0, "            POWER-SUPPLY FAN")
	fan.SetRow(2, "   [ ] QUIET  MODE (SSB ONLY)")
	fan.SetRow(3, "   [ ] NORMAL MODE (ALL MODES)   SAVE")
	fan.SetRow(7, " [  ][  ]:SELECT          [SET]:CONFIRM")
	fan.Chars[3][4] = 0xae
	rx, operate := false, false
	runtime = menudebug.RuntimeSnapshot{
		Status:                         api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 2K-FA", TX: &rx}},
		SerialSessionGeneration:        1,
		StatusSerialSessionGeneration:  1,
		DisplaySerialSessionGeneration: 1,
		DisplayState:                   fan,
		ChecksumValid:                  true,
		DisplayTX:                      &rx,
		DisplayOperate:                 &operate,
		Screen:                         menudebug.Analyze(fan),
	}
	if _, ok := reviewedMenuDebugDiscoveryAction(runtime, menudebug.CapabilityFan); ok {
		t.Fatal("Third Series 2K-FA inherited a reviewed selector write")
	}
	if _, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityFan); err == nil || !strings.Contains(err.Error(), "NORMAL-active") {
		t.Fatalf("Third Series 2K-FA plan error = %v", err)
	}
	if reviewedMenuDebugNoSaveExit(runtime, menudebug.CapabilityFan) {
		t.Fatal("Third Series 2K-FA inherited DISPLAY no-save recovery")
	}
}

func TestReviewedThirdSeriesPlanUsesCapturedFixturesAndStaysCandidateOnly(t *testing.T) {
	home := loadThirdSeriesFixture(t, "00_home_splash.state.json")
	setup := loadThirdSeriesFixture(t, "01_setup_grid.state.json")
	normal := loadThirdSeriesFixture(t, "fan_noise_NORMAL_active_0xAE.state.json")
	save := loadThirdSeriesFixture(t, "fan_noise_SAVE_selected.state.json")

	if got := menudebug.Analyze(home); got.Kind != menudebug.ScreenHome || got.ActiveValue != "" {
		t.Fatalf("captured Third Series home = %+v", got)
	}
	if got := menudebug.Analyze(setup); got.Kind != menudebug.ScreenSetup || got.SetupTopology != menudebug.SetupTopologyThirdSeries2K {
		t.Fatalf("captured Third Series setup = %+v", got)
	}
	normalScreen := menudebug.Analyze(normal)
	if !thirdSeriesFanLayout(normal) || normalScreen.ActiveValue != "normal" || normalScreen.SelectedValue != "normal" {
		t.Fatalf("captured NORMAL screen = %+v", normalScreen)
	}
	saveScreen := menudebug.Analyze(save)
	if !thirdSeriesFanLayout(save) || saveScreen.ActiveValue != "normal" || saveScreen.SelectedText != "SAVE" {
		t.Fatalf("captured SAVE screen = %+v", saveScreen)
	}

	rx, operate := false, false
	runtime := menudebug.RuntimeSnapshot{
		Status:                         api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 2K-FA", TX: &rx}},
		SerialSessionGeneration:        7,
		StatusSerialSessionGeneration:  7,
		DisplaySerialSessionGeneration: 7,
		DisplayState:                   normal,
		ChecksumValid:                  true,
		DisplayTX:                      &rx,
		DisplayOperate:                 &operate,
		Screen:                         normalScreen,
	}
	plan, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	evidence := menuDebugEvidence(runtime, menudebug.CapabilityFan)
	if evidence.RawState == nil || evidence.RawState.Chars[3][4] != 0xae || evidence.RawState.Attrs[3][3] != 1 {
		t.Fatalf("exact raw display evidence was not retained: %+v", evidence.RawState)
	}
	if plan.Profile != "expert-2k-fa-third-series-fan-normal-quiet-v1" || plan.ExpectedFirmware != "Rel.26_03_24_A" || plan.OriginalValue != "normal" || plan.CandidateValue != "quiet" {
		t.Fatalf("Third Series plan identity = %+v", plan)
	}
	if len(plan.Apply) != 6 || len(plan.Restore) != 17 || plan.Apply[0].FromFingerprint != normalScreen.Fingerprint {
		t.Fatalf("Third Series plan shape = apply %d restore %d", len(plan.Apply), len(plan.Restore))
	}
	if plan.Apply[0].Action != menudebug.ActionRight || plan.Apply[0].ExpectedSelection != "SAVE" || plan.Apply[2].Purpose != menudebug.PurposeChangeValue || plan.Apply[2].ExpectedValue != "quiet" || plan.Apply[5].Purpose != menudebug.PurposeSave {
		t.Fatalf("unsafe Third Series apply plan: %+v", plan.Apply)
	}
	if plan.Restore[0].Action != menudebug.ActionSet || plan.Restore[0].ExpectedSelection != "CONFIG" || plan.Restore[11].ExpectedSelection != "FAN NOISE" || plan.Restore[14].Purpose != menudebug.PurposeChangeValue || plan.Restore[14].ExpectedValue != "normal" || plan.Restore[16].Purpose != menudebug.PurposeSave {
		t.Fatalf("unsafe Third Series restore plan: %+v", plan.Restore)
	}
	for _, step := range append(append([]menudebug.Step(nil), plan.Apply...), plan.Restore...) {
		if step.Action == menudebug.ActionDisplay {
			t.Fatal("Third Series plan inherited generic DISPLAY recovery")
		}
	}
	if err := validateReviewedPlanFirmware(plan, "Rel.26_03_24_A"); err != nil {
		t.Fatalf("exact firmware rejected: %v", err)
	}
	if err := validateReviewedPlanFirmware(plan, "Rel.26_03_24_B"); err == nil || !strings.Contains(err.Error(), "requires firmware") {
		t.Fatalf("firmware mismatch error = %v", err)
	}
	if err := validateReviewedPlanFirmware(plan, "rel.26_03_24_a"); err == nil || !strings.Contains(err.Error(), "requires firmware") {
		t.Fatalf("case-variant firmware error = %v", err)
	}
}

func loadThirdSeriesFixture(t *testing.T, name string) display.State {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "third_series", name))
	if err != nil {
		t.Fatal(err)
	}
	var state display.State
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestRawMenuEvidenceIsDroppedWhenDecodedRowsNeedPrivacyRedaction(t *testing.T) {
	state := display.NewState()
	state.SetRow(0, "CALL K5ABC")
	screen := menudebug.Analyze(state)
	evidence := menudebug.Evidence{Rows: [8]string(screen.Rows), RawState: &menudebug.RawState{Chars: state.Chars, Attrs: state.Attrs}}
	sanitizeMenuDebugEvidence(&evidence)
	if evidence.RawState != nil {
		t.Fatal("raw LCD bytes survived decoded-row privacy redaction")
	}
	if strings.Contains(evidence.Rows[0], "K5ABC") {
		t.Fatalf("decoded evidence retained callsign: %q", evidence.Rows[0])
	}
}

func TestUnknownTopologyCandidateEntryRequiresConfirmLegend(t *testing.T) {
	state := display.NewState()
	state.SetRow(0, "       SETUP OPTIONS vs. INPUT 1")
	state.SetRow(2, "              COOLING FAN")
	state.SetRow(7, " [  ][  ]:SELECT          [SET]:CONFIRM")
	start := strings.Index("              COOLING FAN", "COOLING FAN")
	for col := start; col < start+len("COOLING FAN"); col++ {
		state.SetAttr(2, col, 1)
	}
	runtime := menudebug.RuntimeSnapshot{Screen: menudebug.Analyze(state)}
	if runtime.Screen.SetupTopology != "" {
		t.Fatalf("synthetic cross-model setup unexpectedly matched %q", runtime.Screen.SetupTopology)
	}
	if err := validateMenuDebugCandidateEntry(runtime, menudebug.CapabilityFan); err != nil {
		t.Fatalf("generic confirmed fan entry rejected: %v", err)
	}

	state.SetRow(7, " [  ][  ]:SELECT           [SET]:CHANGE")
	runtime.Screen = menudebug.Analyze(state)
	if err := validateMenuDebugCandidateEntry(runtime, menudebug.CapabilityFan); err == nil || !strings.Contains(err.Error(), "write immediately") {
		t.Fatalf("generic immediate-write entry error = %v", err)
	}
}

func TestMenuDebugThirdSeriesHomeCanArmWithNativeFirmware(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuDebugEnabled = true
	if _, err := mgr.Update(settings); err != nil {
		t.Fatal(err)
	}

	controller := menudebug.NewController(nil)
	rx, operate := false, false
	home := display.NewState()
	home.SetRow(6, " IN   BAND  ANT  CAT   OUT   SWR   TEMP")
	home.SetRow(7, "  2   80 m   2  FLEX   MID  --.--  81 F")
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 2K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(home, 1, true, &rx, &operate)

	handler := NewHandler(Options{Config: mgr, MenuDebug: controller})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/session", strings.NewReader(`{"acknowledgement":"I AM IN STANDBY AND WILL NOT TRANSMIT","firmwareVersion":"Rel.26_03_24_A","capabilities":["fan"]}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("Third Series arm status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMenuDebugFirmwareVersionValidation(t *testing.T) {
	for _, value := range []string{"unknown", "1.2.3", "v1.2.3", "FW 1.2.3", "firmware 1.2.3", "Firmware v1.2.3", "Rel.26_03_24_A"} {
		if !validFirmwareVersion(value) {
			t.Fatalf("valid firmware version %q was rejected", value)
		}
	}
	for _, value := range []string{"station.local", "1.station.local", "v1.2 station.local", "FW1 station.local"} {
		if validFirmwareVersion(value) {
			t.Fatalf("hostname-bearing firmware version %q was accepted", value)
		}
	}
}

func TestReviewedMenuDebugPlansAreServerOwnedAndExact(t *testing.T) {
	rx, operate := false, false
	state := display.NewState()
	state.SetRow(0, "TEMPERATURE AND FANS")
	state.SetRow(2, "TEMPERATURE SCALE       C")
	state.SetRow(3, "FAN MANAGEMENT     NORMAL")
	state.SetRow(4, "SAVE")
	for col := 0; col < len("FAN MANAGEMENT"); col++ {
		state.SetAttr(3, col, 1)
	}
	screen := menudebug.Analyze(state)
	runtime := menudebug.RuntimeSnapshot{Status: api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", TX: &rx}}, SerialSessionGeneration: 1, StatusSerialSessionGeneration: 1, DisplaySerialSessionGeneration: 1, DisplayState: state, ChecksumValid: true, DisplayTX: &rx, DisplayOperate: &operate, Screen: screen}
	if _, ok := reviewedMenuDebugDiscoveryAction(runtime, menudebug.CapabilityFan); ok {
		t.Fatal("FAN MANAGEMENT must not receive a discovery selector move")
	}
	plan, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Profile == "" || len(plan.Apply) != 3 || len(plan.Restore) < 10 || plan.Apply[0].FromFingerprint != screen.Fingerprint || plan.Apply[len(plan.Apply)-1].Purpose != menudebug.PurposeSave || plan.Restore[len(plan.Restore)-1].Purpose != menudebug.PurposeSave {
		t.Fatalf("unsafe/incomplete reviewed plan: %+v", plan)
	}
	bankState := display.NewState()
	bankState.SetRow(0, "           STORAGE MANAGEMENT")
	bankState.SetRow(2, "        [ ] BNK A")
	bankState.SetRow(3, "        [ ] BNK B           SAVE")
	bankState.SetRow(6, "    SET MEMORY BANK FOR ANTENNAS/ATU")
	bankState.SetRow(7, " [  ][  ]:SELECT           [SET]:CHANGE")
	bankState.Chars[2][9] = 0xae
	for col := 7; col < 19; col++ {
		bankState.SetAttr(2, col, 1)
	}
	runtime.Status.AntennaBank = "A"
	runtime.DisplayState = bankState
	runtime.Screen = menudebug.Analyze(bankState)
	bankPlan, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityBank)
	if err != nil {
		t.Fatal(err)
	}
	if bankPlan.Profile != "expert-1.3k-fa-first-series-bank-ab-v1" || len(bankPlan.Apply) != 4 || len(bankPlan.Restore) != 18 || bankPlan.Apply[3].ExpectedValue != "B" || bankPlan.Restore[17].ExpectedValue != "A" {
		t.Fatalf("unsafe/incomplete bank plan: %+v", bankPlan)
	}
	if bankPlan.Restore[11].ExpectedSelectionContains != "BNK B" || bankPlan.Restore[14].Purpose != menudebug.PurposeChangeValue || bankPlan.Restore[14].ExpectedValue != "A" {
		t.Fatalf("bank restore could mutate before proving the active-B entry screen: %+v", bankPlan.Restore)
	}
	runtime.Status.AntennaBank = "B"
	if _, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityBank); err == nil || !strings.Contains(err.Error(), "exact First Series") {
		t.Fatalf("status/display mismatch error = %v", err)
	}
	runtime.Status.AntennaBank = "A"
	bankState.SetRow(4, "        [ ] BNK C")
	runtime.DisplayState = bankState
	runtime.Screen = menudebug.Analyze(bankState)
	if _, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityBank); err == nil || !strings.Contains(err.Error(), "exact First Series") {
		t.Fatalf("near-match bank layout error = %v", err)
	}
	nearMatch := state
	nearMatch.SetRow(4, "SAVE CHANGES")
	runtime.DisplayState = nearMatch
	runtime.Screen = menudebug.Analyze(nearMatch)
	if _, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityFan); err == nil || !strings.Contains(err.Error(), "reviewed action profile") {
		t.Fatalf("near-match layout error = %v", err)
	}

	temperatureScale := state
	for row := 0; row < display.Rows; row++ {
		for col := 0; col < display.Cols; col++ {
			temperatureScale.SetAttr(row, col, 0)
		}
	}
	for col := 0; col < len("TEMPERATURE SCALE"); col++ {
		temperatureScale.SetAttr(2, col, 1)
	}
	runtime.DisplayState = temperatureScale
	runtime.Screen = menudebug.Analyze(temperatureScale)
	if !reviewedMenuDebugNoSaveExit(runtime, menudebug.CapabilityFan) {
		t.Fatal("exact Expert 1.3K-FA fan screen must permit reviewed DISPLAY no-save exit")
	}
	runtime.Status.ModelName = "EXPERT 1.5K-FA"
	if reviewedMenuDebugNoSaveExit(runtime, menudebug.CapabilityFan) {
		t.Fatal("unconfirmed model inherited DISPLAY no-save exit")
	}
	if action, ok := reviewedMenuDebugDiscoveryAction(runtime, menudebug.CapabilityFan); !ok || action != menudebug.ActionRight {
		t.Fatalf("captured 1.5K temperature-scale discovery action = %q, %v", action, ok)
	}
	secondSeriesFan := state
	runtime.DisplayState = secondSeriesFan
	runtime.Screen = menudebug.Analyze(secondSeriesFan)
	secondSeriesPlan, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	if secondSeriesPlan.Profile != "expert-1.5k-fa-second-series-fan-v1" || len(secondSeriesPlan.Restore) != 13 || secondSeriesPlan.Restore[0].ExpectedSelection != "CONFIG" || secondSeriesPlan.Restore[1].ExpectedSelection != "ANTENNA" {
		t.Fatalf("unsafe/incomplete Second Series plan: %+v", secondSeriesPlan)
	}
	runtime.Status.ModelName = "EXPERT F-KFA"
	if _, ok := reviewedMenuDebugDiscoveryAction(runtime, menudebug.CapabilityFan); ok {
		t.Fatal("F-KFA inherited NORMAL/CONTEST discovery action")
	}
	if _, err := reviewedMenuDebugPlan(runtime, menudebug.CapabilityFan); err == nil || !strings.Contains(err.Error(), "no reviewed action profile") {
		t.Fatalf("F-KFA plan error = %v", err)
	}
	runtime.Status.ModelName = "EXPERT 1.3K-FA"
	runtime.DisplayState = temperatureScale
	runtime.Screen = menudebug.Analyze(temperatureScale)
	if action, ok := reviewedMenuDebugDiscoveryAction(runtime, menudebug.CapabilityFan); !ok || action != menudebug.ActionRight {
		t.Fatalf("temperature-scale discovery action = %q, %v", action, ok)
	}
	if _, ok := reviewedMenuDebugDiscoveryAction(runtime, menudebug.CapabilityBank); ok {
		t.Fatal("bank must not inherit the reviewed fan selector move")
	}
	temperatureScale.SetRow(4, "SAVE CHANGES")
	runtime.DisplayState = temperatureScale
	runtime.Screen = menudebug.Analyze(temperatureScale)
	if _, ok := reviewedMenuDebugDiscoveryAction(runtime, menudebug.CapabilityFan); ok {
		t.Fatal("near-match layout received a reviewed selector move")
	}
}

func TestMenuDebugFirstSeriesDiscoveryInstallsTopologyBoundPlan(t *testing.T) {
	rx, operate := false, false
	buttons := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(buttons).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	status := api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}
	controller.ObserveStatus(status, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{
		DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true,
		ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true,
		DisplayGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	generation := uint64(2)
	discover := func(action menudebug.Action, next display.State) {
		t.Helper()
		runtimeSnapshot := controller.Runtime()
		authorization, authErr := controller.AuthorizeDiscovery(token, view.Revision, action, runtimeSnapshot.Status.ModelName, menuDebugEvidence(runtimeSnapshot, menudebug.CapabilityFan))
		if authErr != nil {
			t.Fatal(authErr)
		}
		controller.ObserveDisplay(next, generation, true, &rx, &operate)
		generation++
		view, authErr = controller.Current(token)
		if authErr != nil {
			t.Fatal(authErr)
		}
		if view.Revision <= authorization.Revision {
			t.Fatalf("display receipt did not advance revision: authorization=%d view=%d", authorization.Revision, view.Revision)
		}
	}

	discover(menudebug.ActionSet, menuDebugFirstSeriesSetupScreen("ANTENNA"))
	for _, selected := range []string{"CAT", "MANUAL TUNE", "DISPLAY", "BEEP", "START", "TEMP/FANS"} {
		discover(menudebug.ActionRight, menuDebugFirstSeriesSetupScreen(selected))
	}
	discover(menudebug.ActionSet, menuDebugTestFanScreen("TEMPERATURE SCALE", fanpolicy.PolicyNormal))
	action, ok := reviewedMenuDebugDiscoveryAction(controller.Runtime(), menudebug.CapabilityFan)
	if !ok || action != menudebug.ActionRight {
		t.Fatalf("reviewed selector action = %q, %v", action, ok)
	}
	discover(action, menuDebugTestFanScreen("FAN MANAGEMENT", fanpolicy.PolicyNormal))
	plan, err := reviewedMenuDebugPlan(controller.Runtime(), menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.InstallPlan(token, view.Revision, plan)
	if err != nil {
		t.Fatal(err)
	}
	if view.Phase != menudebug.PhasePlanReady || view.PlanProfile != "expert-1.3k-fa-first-series-fan-v1" {
		t.Fatalf("reviewed plan was not installed: %+v", view)
	}
}

func TestMenuDebugUploaderFailureDoesNotCrashAndCanRetry(t *testing.T) {
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA"}, RecentContact: true}, 1)
	rx, operate := false, false
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true, ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true, DisplayGeneration: 1, StatusGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityBank)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, controller.Runtime().Status.ModelName, menudebug.Evidence{Generation: 2, Fingerprint: "home", Kind: menudebug.ScreenHome})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.ObserveDiscoveryResult(token, auth.Revision, menudebug.Evidence{Generation: 3, Fingerprint: "bank", Kind: menudebug.ScreenBank, Candidate: menudebug.CapabilityBank, Value: "A"})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.CompleteTopology(token, view.Revision)
	if err != nil {
		t.Fatal(err)
	}
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 4, true, &rx, &operate)
	view, err = controller.Current(token)
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Complete(token, view.Revision)
	if err != nil {
		t.Fatal(err)
	}
	uploader := &stubMenuDebugUploader{err: errors.New("collector unavailable")}
	menuAPI := &menuDebugAPI{opts: Options{MenuDebug: controller, MenuDebugUploader: uploader, Version: VersionInfo{Version: "v0.3.2"}}, firmware: "1.2.3"}
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	menuAPI.opts.Config = mgr
	request := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/report/upload", strings.NewReader(fmt.Sprintf(`{"expectedRevision":%d,"consent":true}`, view.Revision)))
		req.Header.Set(menuDebugTokenHeader, token)
		menuAPI.upload(rec, req)
		return rec
	}
	menuAPI.opts.Config = nil
	if rec := request(); rec.Code != http.StatusForbidden || uploader.calls != 0 {
		t.Fatalf("missing config must fail closed: status=%d calls=%d body=%s", rec.Code, uploader.calls, rec.Body.String())
	}
	menuAPI.opts.Config = mgr
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	inflight := httptest.NewRecorder()
	inflightRequest := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/report/upload", reader)
	inflightRequest.Header.Set(menuDebugTokenHeader, token)
	done := make(chan struct{})
	go func() { defer close(done); menuAPI.upload(inflight, inflightRequest) }()
	if _, err := writer.Write([]byte(fmt.Sprintf(`{"expectedRevision":%d,`, view.Revision))); err != nil {
		t.Fatal(err)
	}
	settings := mgr.Get().Settings
	settings.MenuReportUploadsEnabled = false
	if _, err := mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte(`"consent":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not finish")
	}
	if inflight.Code != http.StatusForbidden || uploader.calls != 0 {
		t.Fatalf("mid-request opt-out: status=%d calls=%d body=%s", inflight.Code, uploader.calls, inflight.Body.String())
	}
	if rec := request(); rec.Code != http.StatusForbidden || uploader.calls != 0 || !strings.Contains(rec.Body.String(), "menuReportUploadsEnabled=false") {
		t.Fatalf("opt-out status=%d calls=%d body=%s", rec.Code, uploader.calls, rec.Body.String())
	}
	if response := menuAPI.response(view, ""); !response.ReportAvailable || !strings.Contains(response.UploadDisabledReason, "menuReportUploadsEnabled=false") {
		t.Fatalf("opt-out must leave local report available and explain disabled uploads: %+v", response)
	}
	settings.MenuReportUploadsEnabled = true
	if _, err := mgr.Update(settings); err != nil {
		t.Fatal(err)
	}
	if rec := request(); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("first upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(); rec.Code != http.StatusServiceUnavailable || uploader.calls != 2 {
		t.Fatalf("retry status=%d calls=%d body=%s", rec.Code, uploader.calls, rec.Body.String())
	}
}

func TestMenuDebugReconnectBlocksCompletedReportAccess(t *testing.T) {
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true, ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true, DisplayGeneration: 1, StatusGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityBank)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, controller.Runtime().Status.ModelName, menudebug.Evidence{Generation: 2, Fingerprint: "home", Kind: menudebug.ScreenHome})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.ObserveDiscoveryResult(token, auth.Revision, menudebug.Evidence{Generation: 3, Fingerprint: "bank", Kind: menudebug.ScreenBank, Candidate: menudebug.CapabilityBank, Value: "A"})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.CompleteTopology(token, view.Revision)
	if err != nil {
		t.Fatal(err)
	}
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 4, true, &rx, &operate)
	view, err = controller.Current(token)
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Complete(token, view.Revision)
	if err != nil {
		t.Fatal(err)
	}

	uploader := &stubMenuDebugUploader{}
	menuAPI := &menuDebugAPI{opts: Options{MenuDebug: controller, MenuDebugUploader: uploader, Version: VersionInfo{Version: "test"}}, firmware: "1.2.3"}
	menuAPI.opts.Config, err = config.NewManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	controller.ObserveSerialSession(2)
	view, err = controller.Current(token)
	if err != nil {
		t.Fatal(err)
	}
	if view.Phase != menudebug.PhaseFailed {
		t.Fatalf("reconnect phase = %s", view.Phase)
	}

	for _, tc := range []struct {
		name string
		path string
		call func(http.ResponseWriter, *http.Request)
	}{
		{name: "preview", path: "/api/v1/menu-debug/report", call: menuAPI.report},
		{name: "download", path: "/api/v1/menu-debug/report.json", call: menuAPI.download},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set(menuDebugTokenHeader, token)
			tc.call(rec, req)
			if rec.Code != http.StatusConflict {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}

	rec := httptest.NewRecorder()
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/menu-debug/report/upload", strings.NewReader(fmt.Sprintf(`{"expectedRevision":%d,"consent":true}`, view.Revision)))
	uploadReq.Header.Set(menuDebugTokenHeader, token)
	menuAPI.upload(rec, uploadReq)
	if rec.Code != http.StatusConflict || uploader.calls != 0 {
		t.Fatalf("upload status=%d calls=%d body=%s", rec.Code, uploader.calls, rec.Body.String())
	}
}

func TestMenuDebugUnknownModelStatusPreservesCompletedReportAttributionAndAccess(t *testing.T) {
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	lease := transport.NewActuationCoordinator(raw).Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.3K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true, ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true, DisplayGeneration: 1, StatusGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityBank)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, "EXPERT 1.3K-FA", menudebug.Evidence{Generation: 2, Fingerprint: "home", Kind: menudebug.ScreenHome})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.ObserveDiscoveryResult(token, auth.Revision, menudebug.Evidence{Generation: 3, Fingerprint: "bank", Kind: menudebug.ScreenBank, Candidate: menudebug.CapabilityBank, Value: "A"})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.CompleteTopology(token, view.Revision)
	if err != nil {
		t.Fatal(err)
	}
	controller.ObserveDisplay(menuDebugTestHomeScreen(), 4, true, &rx, &operate)
	view, err = controller.Current(token)
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Complete(token, view.Revision)
	if err != nil {
		t.Fatal(err)
	}

	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{OperatingState: "standby", TX: &rx}, RecentContact: true}, 2)
	menuAPI := &menuDebugAPI{opts: Options{MenuDebug: controller, Version: VersionInfo{Version: "test"}}, firmware: "1.2.3"}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/menu-debug/report", nil)
	req.Header.Set(menuDebugTokenHeader, token)
	menuAPI.report(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("report status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data menudebug.Report `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Model != "EXPERT 1.3K-FA" || len(body.Data.Capabilities) != 1 {
		t.Fatalf("report attribution after unknown model = %+v", body.Data)
	}
}

func TestTopologyOnlyCaptureEndsSessionBeforeAnotherCapability(t *testing.T) {
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	coordinator := transport.NewActuationCoordinator(raw)
	lease := coordinator.Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	home := display.NewState()
	home.SetRow(6, "IN  BAND ANT BNK  CAT   OUT   SWR   TEMP")
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 1.5K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(home, 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true, ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true, DisplayGeneration: 1, StatusGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityBank)
	if err != nil {
		t.Fatal(err)
	}
	runtimeSnapshot := controller.Runtime()
	auth, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, runtimeSnapshot.Status.ModelName, menuDebugEvidence(runtimeSnapshot, menudebug.CapabilityBank))
	if err != nil {
		t.Fatal(err)
	}
	bank := display.NewState()
	bank.SetRow(0, "STORAGE MANAGEMENT")
	bank.SetRow(2, "[ ] BNK A")
	bank.SetRow(3, "[ ] BNK B                 SAVE")
	bank.SetRow(6, "SET MEMORY BANK FOR ANTENNAS/ATU")
	for col := 0; col < len("[ ] BNK A"); col++ {
		bank.SetAttr(2, col, 1)
	}
	controller.ObserveDisplay(bank, 2, true, &rx, &operate)
	view, err = controller.Current(token)
	if err != nil || view.Revision == auth.Revision {
		t.Fatalf("bank evidence view=%+v err=%v", view, err)
	}
	menuAPI := &menuDebugAPI{opts: Options{MenuDebug: controller, MenuDebugTransport: lease}, capabilities: []menudebug.Capability{menudebug.CapabilityBank, menudebug.CapabilityFan}}
	view, err = menuAPI.sendDiscovery(context.Background(), token, view)
	if err != nil || view.Phase != menudebug.PhaseAwaitingPhysicalHome || !view.MayBeInMenu || view.RecoveryInstructions == "" {
		t.Fatalf("topology home wait view=%+v err=%v", view, err)
	}
	if raw.calls != 0 {
		t.Fatalf("topology completion sent %d unexpected commands", raw.calls)
	}
	if _, err := coordinator.SendButton(context.Background(), api.ButtonAction{Name: "operate"}); err == nil {
		t.Fatal("manual actuation was allowed before physical home verification")
	}
	controller.ObserveDisplay(home, 3, true, &rx, &operate)
	view, err = controller.Current(token)
	if err != nil || view.Phase != menudebug.PhaseArmed || view.MayBeInMenu {
		t.Fatalf("physical home verification view=%+v err=%v", view, err)
	}
	if _, err := coordinator.SendButton(context.Background(), api.ButtonAction{Name: "operate"}); err != nil {
		t.Fatalf("manual actuation remained blocked after verified home: %v", err)
	}
}

func TestTopologyRunnerRetainsLeasePastReceiptTimeoutUntilPhysicalHome(t *testing.T) {
	raw := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	coordinator := transport.NewActuationCoordinator(raw)
	lease := coordinator.Owner(transport.ActuationOwnerMenuDebug, false)
	controller := menudebug.NewController(lease)
	rx, operate := false, false
	home := display.NewState()
	home.SetRow(6, "IN  BAND ANT CAT   OUT   SWR   TEMP")
	controller.ObserveStatus(api.Status{Telemetry: api.Telemetry{ModelName: "EXPERT 2K-FA", OperatingState: "standby", TX: &rx}, RecentContact: true}, 1)
	controller.ObserveDisplay(home, 1, true, &rx, &operate)
	view, token, err := controller.Arm(menudebug.Acknowledgement, menudebug.Prerequisites{DebugEnabled: true, RecentProtocolStatus: true, ProtocolStandby: true, ProtocolRX: true, ChecksumValidDisplay: true, DisplayStandby: true, DisplayRX: true, HomeDisplay: true, DisplayGeneration: 1, StatusGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	view, err = controller.Begin(token, view.Revision, menudebug.CapabilityFan)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := controller.AuthorizeDiscovery(token, view.Revision, menudebug.ActionSet, "EXPERT 2K-FA", menuDebugEvidence(controller.Runtime(), menudebug.CapabilityFan))
	if err != nil {
		t.Fatal(err)
	}
	fan := loadThirdSeriesFixture(t, "fan_noise_NORMAL_active_0xAE.state.json")
	controller.ObserveDisplay(fan, 2, true, &rx, &operate)
	view, err = controller.Current(token)
	if err != nil || view.Revision == auth.Revision {
		t.Fatalf("fan evidence view=%+v err=%v", view, err)
	}

	menuAPI := &menuDebugAPI{opts: Options{MenuDebug: controller, MenuDebugTransport: lease}, capabilities: []menudebug.Capability{menudebug.CapabilityFan}, stepTimeout: 10 * time.Millisecond, firmware: "rel.26_03_24_a"}
	done := make(chan struct{})
	go func() {
		menuAPI.runGuardedTestContext(context.Background(), token)
		close(done)
	}()
	time.Sleep(30 * time.Millisecond)
	view, err = controller.Current(token)
	if err != nil || view.Phase != menudebug.PhaseAwaitingPhysicalHome {
		t.Fatalf("runner applied receipt timeout while awaiting home: view=%+v err=%v", view, err)
	}
	if raw.calls != 0 {
		t.Fatalf("firmware mismatch sent %d commands instead of falling back to topology-only", raw.calls)
	}
	if _, err := coordinator.SendButton(context.Background(), api.ButtonAction{Name: "operate"}); err == nil {
		t.Fatal("manual actuation was allowed while runner awaited physical home")
	}
	controller.ObserveDisplay(home, 3, true, &rx, &operate)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("runner did not complete after physical home verification")
	}
	view, err = controller.Current(token)
	if err != nil || view.Phase != menudebug.PhaseComplete || view.MayBeInMenu {
		t.Fatalf("completed topology runner view=%+v err=%v", view, err)
	}
	report := controller.Report("EXPERT 2K-FA", "Rel.26_03_24_A", "test")
	if len(report.Capabilities) != 1 || len(report.Capabilities[0].Evidence) == 0 || !report.Capabilities[0].Evidence[len(report.Capabilities[0].Evidence)-1].StandbyHome {
		t.Fatalf("topology report omitted physical-home receipt: %+v", report.Capabilities)
	}
}

func TestV1SettingsRejectsExplicitZeroFanThresholdWhileEnabled(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := NewHandler(Options{
		Store:       runtime.NewStore(runtime.Snapshot{}),
		StatusState: runtime.NewStatusState(api.Status{}),
		Config:      mgr,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"automaticFanPolicyEnabled": true,
		"fanHighTemperatureC": 0,
		"fanNormalTemperatureC": 40
	}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "greater than zero") {
		t.Fatalf("explicit zero status = %d body=%s", rec.Code, rec.Body.String())
	}
	if mgr.Get().Settings.AutomaticFanPolicyEnabled {
		t.Fatal("invalid fan-policy update was persisted")
	}
}

func TestV1SettingsRejectsExplicitZeroFanThresholdWhileDisabled(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := NewHandler(Options{
		Store:       runtime.NewStore(runtime.Snapshot{}),
		StatusState: runtime.NewStatusState(api.Status{}),
		Config:      mgr,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"automaticFanPolicyEnabled": false,
		"fanHighTemperatureC": 0
	}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "greater than zero") {
		t.Fatalf("explicit zero status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestV1SettingsRequiresBothPollingAndPersistsFanDuration(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := NewHandler(Options{
		Store:       runtime.NewStore(runtime.Snapshot{}),
		StatusState: runtime.NewStatusState(api.Status{}),
		Config:      mgr,
	})

	invalid := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"pollingMode": "status",
		"automaticFanPolicyEnabled": true,
		"fanHighTemperatureC": 80,
		"fanNormalTemperatureC": 75,
		"fanDisplayProfile": "expert-1.3k-fa-first-series-v1"
	}`))
	invalid.Header.Set("Content-Type", "application/json")
	invalidRec := httptest.NewRecorder()
	handler.ServeHTTP(invalidRec, invalid)
	if invalidRec.Code != http.StatusBadRequest || !strings.Contains(invalidRec.Body.String(), "polling mode both") {
		t.Fatalf("invalid polling status = %d body=%s", invalidRec.Code, invalidRec.Body.String())
	}

	valid := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"pollingMode": "both",
		"automaticFanPolicyEnabled": true,
		"fanHighTemperatureC": 80,
		"fanNormalTemperatureC": 75,
		"fanBoostDurationMinutes": 30
	}`))
	valid.Header.Set("Content-Type", "application/json")
	validRec := httptest.NewRecorder()
	handler.ServeHTTP(validRec, valid)
	if validRec.Code != http.StatusOK {
		t.Fatalf("valid update status = %d body=%s", validRec.Code, validRec.Body.String())
	}
	got := mgr.Get().Settings
	if !got.AutomaticFanPolicyEnabled || got.FanBoostDurationMinutes != 30 || got.PollingMode != string(config.PollingModeBoth) {
		t.Fatalf("fan policy settings not persisted: %+v", got)
	}
}

func TestV1SettingsDisablePreservesFanPolicyFailureUntilVerifiedRecovery(t *testing.T) {
	temp := 81.0
	tx := false
	status := api.Status{Telemetry: api.Telemetry{
		ModelName:      "EXPERT 1.3K-FA",
		OperatingState: "standby",
		TX:             &tx,
		TemperatureC:   &temp,
		Provenance:     "status-poll",
	}, RecentContact: true}
	fanController := fanpolicy.NewController()
	fanController.Observe(status, fanpolicy.Settings{
		Enabled:            true,
		HighTemperatureC:   80,
		NormalTemperatureC: 75,
		DisplayProfile:     fanpolicy.SupportedDisplayProfile,
	})
	home := display.NewState()
	home.SetRow(1, "                       EXPERT 1.3K-FA")
	home.SetRow(2, "                       Solid State")
	home.SetRow(3, "                       Fully Automatic")
	home.SetRow(4, "                Standby")
	home.SetRow(6, "IN  BAND ANT BNK  CAT   OUT   SWR   TEMP")
	fanController.ObserveDisplay(fanpolicy.DisplayObservation{State: home, Generation: 1, TX: &tx, Operate: &tx})
	if fanController.Current().State != fanpolicy.StateFailed {
		t.Fatalf("precondition did not create failed latch: %+v", fanController.Current())
	}

	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{
		PollingMode:               string(config.PollingModeBoth),
		AutomaticFanPolicyEnabled: true,
		FanHighTemperatureC:       80,
		FanNormalTemperatureC:     75,
		FanDisplayProfile:         config.FanDisplayProfileFirstSeries,
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	statusState := runtime.NewStatusState(api.Status{})
	statusState.UpdateProtocolNative(status)
	handler := NewHandler(Options{
		Store:       runtime.NewStore(runtime.Snapshot{}),
		StatusState: statusState,
		Config:      mgr,
		FanPolicy:   fanController,
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"automaticFanPolicyEnabled": false
	}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := fanController.Current(); got.State != fanpolicy.StateFailed || got.Navigation.State != "failed" {
		t.Fatalf("disable cleared the failure before verified recovery: %+v", got)
	}

	fanController.ObserveDisplay(fanpolicy.DisplayObservation{State: home, Generation: 2, TX: &tx, Operate: &tx})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/fan-policy/recover", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("recover status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := fanController.Current(); got.State != fanpolicy.StateDisabled || got.Navigation.State != "idle" {
		t.Fatalf("verified recovery did not clear latch: %+v", got)
	}
}

func TestV1SettingsEndpointValidatesAndPersistsSafetyMonitoring(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		DocsHTML:    []byte("<html>docs</html>"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       runtime.NewStore(runtime.Snapshot{}),
		StatusState: runtime.NewStatusState(api.Status{}),
		Config:      mgr,
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
	})

	invalid := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"safetyMonitoringEnabled": true,
		"temperatureWarningC": 80,
		"temperatureTripC": 70
	}`))
	invalid.Header.Set("Content-Type", "application/json")
	invalidRec := httptest.NewRecorder()
	handler.ServeHTTP(invalidRec, invalid)
	if invalidRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid update status = %d, want %d; body=%s", invalidRec.Code, http.StatusBadRequest, invalidRec.Body.String())
	}

	valid := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"safetyMonitoringEnabled": true,
		"temperatureWarningC": 70,
		"temperatureTripC": 80,
		"swrWarning": 2,
		"swrTrip": 3
	}`))
	valid.Header.Set("Content-Type", "application/json")
	validRec := httptest.NewRecorder()
	handler.ServeHTTP(validRec, valid)
	if validRec.Code != http.StatusOK {
		t.Fatalf("valid update status = %d, want %d; body=%s", validRec.Code, http.StatusOK, validRec.Body.String())
	}

	get := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, get)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d", getRec.Code, http.StatusOK)
	}
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Settings config.Settings `json:"settings"`
		} `json:"data"`
	}
	if err := json.NewDecoder(getRec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	got := body.Data.Settings
	if !body.Success || !got.SafetyMonitoringEnabled || got.TemperatureWarningC != 70 || got.TemperatureTripC != 80 || got.SWRWarning != 2 || got.SWRTrip != 3 {
		t.Fatalf("unexpected persisted settings: %+v", body)
	}
}

func TestV1SettingsEndpointValidatesAndPersistsAmplifierTemperatureUnit(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := NewHandler(Options{
		Store:       runtime.NewStore(runtime.Snapshot{}),
		StatusState: runtime.NewStatusState(api.Status{}),
		Config:      mgr,
	})

	validRec := httptest.NewRecorder()
	valid := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"amplifierTemperatureUnit":"F"}`))
	valid.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(validRec, valid)
	if validRec.Code != http.StatusOK || mgr.Get().Settings.AmplifierTemperatureUnit != "F" {
		t.Fatalf("valid update status=%d settings=%+v body=%s", validRec.Code, mgr.Get().Settings, validRec.Body.String())
	}

	invalidRec := httptest.NewRecorder()
	invalid := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"amplifierTemperatureUnit":"K"}`))
	invalid.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(invalidRec, invalid)
	if invalidRec.Code != http.StatusBadRequest || !strings.Contains(invalidRec.Body.String(), "temperature unit") {
		t.Fatalf("invalid update status=%d body=%s", invalidRec.Code, invalidRec.Body.String())
	}
}

func TestV1SettingsPartialSafetyUpdatePreservesConnectionAndLabels(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{
		SerialPort:               "/dev/serial/by-id/expert",
		ListenAddress:            ":9090",
		PollingMode:              string(config.PollingModeBoth),
		DisplayPollingEnabled:    true,
		StatusPollingEnabled:     true,
		StatusPollCommandEnabled: true,
		PollIntervalMs:           375,
		PanelModelLabel:          "1.3K-FA",
		InputLabels:              map[string]string{"1": "ANAN"},
		AntennaLabels:            map[string]string{"2": "Hexbeam"},
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	handler := NewHandler(Options{Config: mgr})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{
		"safetyMonitoringEnabled": true,
		"temperatureWarningC": 40,
		"temperatureTripC": 45,
		"temperatureResetC": 39
	}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	got := mgr.Get().Settings
	if got.SerialPort != "/dev/serial/by-id/expert" || got.ListenAddress != ":9090" ||
		got.PollIntervalMs != 375 || got.PanelModelLabel != "1.3K-FA" ||
		got.InputLabels["1"] != "ANAN" || got.AntennaLabels["2"] != "Hexbeam" {
		t.Fatalf("partial update erased unrelated settings: %+v", got)
	}
}

func TestLegacyStatusEndpointReturnsBareStatusJSON(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Telemetry: api.Telemetry{Band: "40m", Source: "fixture:home"}})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var got api.Status
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Band != "40m" || got.Source != "fixture:home" {
		t.Fatalf("unexpected status payload: %+v", got)
	}
}

func TestV1StatusWebsocketSendsInitialSnapshotAndUpdates(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Telemetry: api.Telemetry{
		Band:           "20m",
		OperatingState: "standby",
		Source:         "serial",
		Provenance:     "display-frame",
		TX:             boolPtr(false),
	}})
	handler := newTestHandler(store, runtime.FixtureCatalog{})
	server := httptest.NewServer(handler)
	defer server.Close()

	conn := dialWS(t, server.URL, "/api/v1/status/ws")
	defer conn.Close()

	first := readStatusWSMessage(t, conn)
	if first.Band != "20m" || first.OperatingState != "standby" || first.Source != "serial" {
		t.Fatalf("unexpected initial websocket payload: %+v", first)
	}

	store.Apply(runtime.Update{Telemetry: api.Telemetry{
		Band:           "6m",
		OperatingState: "operate",
		Source:         "serial",
		Provenance:     "display-frame",
		TX:             boolPtr(true),
	}})

	second := readStatusWSMessage(t, conn)
	if second.Band != "6m" || second.OperatingState != "operate" || second.TX == nil || !*second.TX {
		t.Fatalf("unexpected updated websocket payload: %+v", second)
	}
}

func TestV1StatusWebsocketUsesSharedProtocolNativeState(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Telemetry: api.Telemetry{
		Band:           "20m",
		OperatingState: "standby",
		Source:         "serial",
		Confidence:     "display-derived",
		Provenance:     "display-frame",
	}})
	statusState := runtime.NewStatusState(api.Status{})
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		DocsHTML:    []byte("<html>docs</html>"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: statusState,
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	conn := dialWS(t, server.URL, "/api/v1/status/ws")
	defer conn.Close()

	first := readStatusWSMessage(t, conn)
	if first.Provenance != "display-frame" || first.Band != "20m" {
		t.Fatalf("unexpected initial fallback payload: %+v", first)
	}

	statusState.UpdateProtocolNative(api.Status{Telemetry: api.Telemetry{
		ModelName:      "EXPERT 2K-FA",
		OperatingState: "standby",
		Mode:           "standby",
		OutputLevel:    "LOW",
		Source:         "serial",
		Confidence:     "protocol-native",
		Provenance:     "status-poll",
	}, BandCode: "00", BandText: "160m"})

	// The override under test only applies while the display snapshot is
	// strictly newer than the protocol frame, and both stamps are taken with
	// time.Now().UTC(), which drops the monotonic reading -- so they are
	// compared on the wall clock, where two calls this close together can land
	// on the same value. Let it advance, or the display never outranks the
	// status frame and this asserts on a path it never took.
	for start := time.Now().UTC(); !time.Now().UTC().After(start); {
		time.Sleep(time.Millisecond)
	}

	store.Apply(runtime.Update{Telemetry: api.Telemetry{
		Band:           "20m",
		OperatingState: "operate",
		Mode:           "operate",
		OutputLevel:    "HIGH",
		Source:         "serial",
		Confidence:     "display-derived",
		Provenance:     "display-frame",
	}})

	// Those are two independent publications -- a status frame and a display
	// snapshot -- and each one wakes this socket in its own right, so the
	// handler may legitimately send a payload for each. Asserting on whichever
	// frame arrives first made this depend on losing a race: if the handler was
	// scheduled between the two, it correctly sent the new status against the
	// display that was current at that instant, and the assertion below read
	// that intermediate frame as a failure. Converge on the state that carries
	// both instead.
	var second api.Status
	deadline := time.Now().Add(6 * time.Second)
	for {
		second = readStatusWSMessage(t, conn)
		if second.OperatingState == "operate" && second.Mode == "operate" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected websocket payload to favor fresher display-only state, got %+v", second)
		}
	}
	if second.Provenance != "status-poll" || second.ModelName != "EXPERT 2K-FA" || second.BandCode != "00" || second.BandText != "160m" {
		t.Fatalf("unexpected shared-state websocket payload: %+v", second)
	}
	if second.OutputLevel != "LOW" {
		t.Fatalf("outputLevel = %q, want protocol-native LOW", second.OutputLevel)
	}
}

func TestV1StatusWebsocketIgnoresLegacyPaceQueryParameter(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Telemetry: api.Telemetry{Band: "20m", Provenance: "display-frame"}})
	handler := newTestHandler(store, runtime.FixtureCatalog{})
	server := httptest.NewServer(handler)
	defer server.Close()

	conn := dialWS(t, server.URL, "/api/v1/status/ws?pace=turbo")
	defer conn.Close()

	first := readStatusWSMessage(t, conn)
	if first.Band != "20m" || first.Provenance != "display-frame" {
		t.Fatalf("unexpected websocket payload: %+v", first)
	}
}

// A tapped frame stops being canonical once it is older than
// RecentContactWindow, and that is decided from the clock inside Resolve.
// Nothing publishes when it happens, so an open status websocket was never
// told: a direct GET moved to display-derived state at the five second mark
// while the socket went on serving the expired passthrough-tap payload for the
// life of the connection.
//
// The conditions here are the measured ones. Expert Controller Plus forwards
// display frames and never polls 0x90, so a lease can produce a single tapped
// frame and then nothing, and a steady amplifier screen does not move -- which
// leaves no subscription wake-up of any kind to carry the correction.
//
// This crosses the real expiry boundary, so it waits out the real window.
// runtime keeps lastProtocolAt unexported and there is no clock seam, so from
// this package the wait is the only honest way to reach the transition.
func TestV1StatusWebsocketExpiresAStaleTapWithAStaticDisplay(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{
		Telemetry: api.Telemetry{
			Band:       "20m",
			Source:     "serial",
			Confidence: "display-derived",
			Provenance: "display-frame",
		},
		UpdatedAt:         time.Now().UTC(),
		DisplayReceivedAt: time.Now().UTC(),
	})

	temperature := 40.0
	tapped := api.Status{
		Telemetry: api.Telemetry{
			OperatingState: "operate",
			TemperatureC:   &temperature,
			Source:         "serial",
			Confidence:     "protocol-native",
			Provenance:     runtime.ProvenancePassthroughTap,
		},
		BandCode: "05",
		BandText: "20m",
	}

	statusState := runtime.NewStatusState(api.Status{})
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		DocsHTML:    []byte("<html>docs</html>"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: statusState,
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	// The one tapped frame this lease will ever produce.
	statusState.UpdateProtocolNative(tapped)

	conn := dialWS(t, server.URL, "/api/v1/status/ws")
	defer conn.Close()

	read := func(phase string, within time.Duration) api.Status {
		t.Helper()
		if err := conn.SetReadDeadline(time.Now().Add(within)); err != nil {
			t.Fatalf("SetReadDeadline before %s: %v", phase, err)
		}
		_, payload, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("no status websocket frame after %s: %v", phase, err)
		}
		var status api.Status
		if err := json.Unmarshal(payload, &status); err != nil {
			t.Fatalf("Unmarshal websocket payload after %s: %v payload=%s", phase, err, string(payload))
		}
		return status
	}

	// 1. The socket opens on the tapped reading, which is still fresh.
	first := read("connecting", 6*time.Second)
	if first.Provenance != runtime.ProvenancePassthroughTap {
		t.Fatalf("initial websocket payload provenance = %q, want %q", first.Provenance, runtime.ProvenancePassthroughTap)
	}
	if first.TemperatureC == nil || *first.TemperatureC != 40 {
		t.Fatalf("initial websocket temperature = %v, want 40", first.TemperatureC)
	}

	// 2. Nothing else is ever published. The tap ages out on its own, and the
	//    socket has to notice. Intermediate frames are fine -- recentContact
	//    ages within the same window -- so read until it converges.
	deadline := time.Now().Add(runtime.RecentContactWindow + 10*time.Second)
	var last api.Status
	for {
		if time.Now().After(deadline) {
			t.Fatalf("the tap expired but the websocket never said so: it is still serving provenance %q with temperature %v. Expiry is decided on the clock and publishes nothing, so a socket waiting only on subscriptions has to re-resolve for itself", last.Provenance, last.TemperatureC)
		}
		last = read("waiting for the tap to expire", time.Until(deadline))
		if last.Provenance == runtime.ProvenancePassthroughTap {
			continue
		}
		break
	}

	if last.Provenance != "display-frame" {
		t.Fatalf("provenance = %q, want display-frame once the tap expired", last.Provenance)
	}
	if last.TemperatureC != nil {
		t.Fatalf("websocket still serves the expired tapped temperature %v", *last.TemperatureC)
	}
	if last.BandText != "" {
		t.Fatalf("bandText = %q, want the protocol-only field to drop out with the tap", last.BandText)
	}
	if last.Band != "20m" {
		t.Fatalf("band = %q, want display-derived state to keep working", last.Band)
	}
}

// End-to-end cover for the seam a direct GET cannot reach. Both transitions below
// leave the retained protocol-native bytes identical and never touch the store,
// so the decoded display is completely static -- which is the measured condition
// of a real lease, because Expert Controller Plus forwards display frames and
// never polls 0x90, and a steady amplifier screen does not move. Nothing but the
// authority transition itself can wake the socket here.
func TestV1StatusWebsocketObservesLeaseAuthorityTransitionsWithAStaticDisplay(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{
		Telemetry: api.Telemetry{
			Band:       "20m",
			Source:     "serial",
			Confidence: "display-derived",
			Provenance: "display-frame",
		},
		UpdatedAt: time.Now().UTC(),
	})

	temperature := 42.0
	polled := api.Status{
		Telemetry: api.Telemetry{
			OperatingState: "operate",
			TemperatureC:   &temperature,
			Source:         "serial",
			Confidence:     "protocol-native",
			Provenance:     "status-poll",
		},
		BandCode: "05",
		BandText: "20m",
	}

	statusState := runtime.NewStatusState(api.Status{})
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		DocsHTML:    []byte("<html>docs</html>"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: statusState,
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	statusState.UpdateProtocolNative(polled)

	conn := dialWS(t, server.URL, "/api/v1/status/ws")
	defer conn.Close()

	// A missing wake-up shows up as a read that never completes, which is also
	// what an unrelated websocket timeout looks like. Name the phase so a failure
	// here can never be read as ambient flakiness.
	read := func(phase string) api.Status {
		t.Helper()
		if err := conn.SetReadDeadline(time.Now().Add(6 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline before %s: %v", phase, err)
		}
		_, payload, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("no status websocket frame after %s: %v", phase, err)
		}
		var status api.Status
		if err := json.Unmarshal(payload, &status); err != nil {
			t.Fatalf("Unmarshal websocket payload after %s: %v payload=%s", phase, err, string(payload))
		}
		return status
	}

	// 1. The socket opens on the polled reading.
	first := read("connecting")
	if first.Provenance != "status-poll" || first.BandText != "20m" {
		t.Fatalf("initial websocket payload did not carry the polled reading: %+v", first)
	}
	if first.TemperatureC == nil || *first.TemperatureC != 42 {
		t.Fatalf("initial websocket temperature = %v, want 42", first.TemperatureC)
	}

	// 2. The lease begins. This is the call BeginRawPassthrough makes.
	statusState.InvalidatePreLeaseStatus()

	invalidated := read("the lease started")
	if invalidated.Provenance == "status-poll" {
		t.Fatalf("lease start never reached the websocket: it is still serving provenance %q. Invalidation changes what Resolve answers, so it has to wake subscribers too -- a client that connected before the lease must not keep the pre-lease reading", invalidated.Provenance)
	}
	if invalidated.TemperatureC != nil {
		t.Fatalf("websocket still serves the pre-lease temperature %v while a lease holds the port", *invalidated.TemperatureC)
	}
	if invalidated.BandText != "" {
		t.Fatalf("bandText = %q, want the protocol-only field to drop out during the lease", invalidated.BandText)
	}
	if invalidated.Band != "20m" {
		t.Fatalf("band = %q, want display-derived state to keep working during the lease", invalidated.Band)
	}

	// 3. The client disconnects and the first poll answers byte-for-byte what the
	// pre-lease poll answered, as a steady-state amplifier's will.
	statusState.UpdateProtocolNative(polled)

	restored := read("an unchanged first poll after the lease")
	if restored.Provenance != "status-poll" {
		t.Fatalf("an unchanged first poll after the lease never reached the websocket: provenance = %q. The frame lifts the invalidation even though its bytes did not change, so publishing only on changed bytes strands the socket on display-derived state", restored.Provenance)
	}
	if restored.TemperatureC == nil || *restored.TemperatureC != 42 {
		t.Fatalf("websocket temperature = %v, want 42 restored by the repeat frame", restored.TemperatureC)
	}
	if restored.BandText != "20m" {
		t.Fatalf("bandText = %q, want 20m restored by the repeat frame", restored.BandText)
	}
}

func TestV1DisplayWebsocketSendsInitialSnapshotAndUpdates(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Source: "fixture:home", FrameKind: "home", Sequence: 3, UpdatedAt: time.Now().UTC()})
	handler := newTestHandler(store, runtime.FixtureCatalog{})
	server := httptest.NewServer(handler)
	defer server.Close()

	conn := dialWS(t, server.URL, "/api/v1/display/ws")
	defer conn.Close()

	var first struct {
		Sequence  uint64    `json:"sequence"`
		Source    string    `json:"source"`
		FrameKind string    `json:"frameKind"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	readWSJSON(t, conn, &first)
	if first.Sequence != 3 || first.Source != "fixture:home" || first.FrameKind != "home" || first.UpdatedAt.IsZero() {
		t.Fatalf("unexpected initial display event: %+v", first)
	}

	updatedAt := time.Now().UTC()
	store.Apply(runtime.Update{State: display.DemoStateAlt(), Telemetry: api.Telemetry{Source: "serial"}, Frame: api.FrameInfo{Source: "serial"}, FrameKind: "serial", Source: "serial"})

	var second struct {
		Sequence  uint64    `json:"sequence"`
		Source    string    `json:"source"`
		FrameKind string    `json:"frameKind"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	readWSJSON(t, conn, &second)
	if second.Sequence <= first.Sequence || second.Source != "serial" || second.FrameKind != "serial" {
		t.Fatalf("unexpected updated display event: %+v", second)
	}
	if second.UpdatedAt.Before(updatedAt.Add(-2 * time.Second)) {
		t.Fatalf("updatedAt looks stale: %+v", second)
	}
}

func TestV1AlarmsEndpointReturnsNonStubDisabledMonitor(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Source: "fixture:home"})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/alarms", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var body struct {
		Success bool           `json:"success"`
		Data    alarmsResponse `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Data.Stub || len(body.Data.Active) != 0 || len(body.Data.Warnings) != 0 {
		t.Fatalf("unexpected body: %+v", body)
	}
	if body.Data.Monitor.State != monitoring.StateDisabled || !body.Data.Monitor.DryRun {
		t.Fatalf("unexpected monitor: %+v", body.Data.Monitor)
	}
}

func TestV1AlarmsEndpointUsesCanonicalStatusAndConfiguredMonitoring(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{Source: "serial"})
	statusState := runtime.NewStatusState(api.Status{})
	temp := 75.0
	tx := false
	statusState.UpdateProtocolNative(api.Status{
		Telemetry: api.Telemetry{
			TemperatureC: &temp,
			TX:           &tx,
			Source:       "serial",
			Confidence:   "protocol-native",
			Provenance:   "status-poll",
		},
		WarningCode:  "W",
		AlarmCode:    "A",
		Warnings:     []string{"vendor warning"},
		ActiveAlarms: []string{"vendor alarm"},
	})
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{
		PollingMode:             string(config.PollingModeBoth),
		SafetyMonitoringEnabled: true,
		TemperatureWarningC:     70,
		TemperatureTripC:        80,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		DocsHTML:    []byte("<html>docs</html>"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: statusState,
		Config:      mgr,
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/alarms", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var body struct {
		Success bool           `json:"success"`
		Data    alarmsResponse `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Data.Stub || body.Data.Source != "serial" || !body.Data.RecentContact {
		t.Fatalf("unexpected body: %+v", body)
	}
	if len(body.Data.Active) != 1 || body.Data.Active[0] != "vendor alarm" || len(body.Data.Warnings) != 1 || body.Data.Warnings[0] != "vendor warning" {
		t.Fatalf("vendor alarm state not preserved: %+v", body.Data)
	}
	if body.Data.Monitor.State != monitoring.StateWarning || len(body.Data.Monitor.ActionsTaken) != 0 {
		t.Fatalf("unexpected monitor: %+v", body.Data.Monitor)
	}
}

// A raw passthrough lease stops the server's own polling, and
// BeginRawPassthrough invalidates the status-poll frame it was holding. These
// are the two endpoints that were serving that frame afterwards: /api/v1/status
// reported pre-lease protocol-only fields as status-poll, and /api/v1/alarms
// went further and evaluated the stale temperature against live thresholds.
// Neither may outlive the lease start.
func TestV1StatusAndAlarmsStopServingPreLeaseReadingDuringPassthrough(t *testing.T) {
	// Display frames keep flowing during a lease, so the snapshot stays current.
	// That makes this the harder case: display contact is genuinely recent, and
	// only the protocol-only fields have gone stale.
	store := runtime.NewStore(runtime.Snapshot{
		Telemetry: api.Telemetry{
			Band:           "20m",
			OperatingState: "operate",
			Source:         "serial",
			Confidence:     "display-derived",
			Provenance:     "display-frame",
		},
		Source:    "serial",
		UpdatedAt: time.Now().UTC(),
	})

	statusState := runtime.NewStatusState(api.Status{})
	temp := 75.0
	tx := false
	statusState.UpdateProtocolNative(api.Status{
		Telemetry: api.Telemetry{
			TemperatureC: &temp,
			TX:           &tx,
			OutputLevel:  "HIGH",
			Source:       "serial",
			Confidence:   "protocol-native",
			Provenance:   "status-poll",
		},
	})

	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{
		PollingMode:             string(config.PollingModeBoth),
		SafetyMonitoringEnabled: true,
		TemperatureWarningC:     70,
		TemperatureTripC:        80,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		DocsHTML:    []byte("<html>docs</html>"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: statusState,
		Config:      mgr,
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
	})

	getStatus := func(t *testing.T) api.Status {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
		}
		var body struct {
			Success bool       `json:"success"`
			Data    api.Status `json:"data"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("decode status response: %v", err)
		}
		return body.Data
	}
	getAlarms := func(t *testing.T) alarmsResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alarms", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("alarms code = %d, want %d", rec.Code, http.StatusOK)
		}
		var body struct {
			Success bool           `json:"success"`
			Data    alarmsResponse `json:"data"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("decode alarms response: %v", err)
		}
		return body.Data
	}

	// Before the lease both endpoints are entitled to the polled reading, and the
	// alarms endpoint really is evaluating it: 75C against a 70C warning.
	if status := getStatus(t); status.TemperatureC == nil || *status.TemperatureC != 75 || status.Provenance != "status-poll" {
		t.Fatalf("pre-lease status did not serve the polled reading: %+v", status)
	}
	if alarms := getAlarms(t); alarms.Monitor.State != monitoring.StateWarning {
		t.Fatalf("pre-lease monitor state = %q, want %q -- the stale reading must be shown to matter before the lease", alarms.Monitor.State, monitoring.StateWarning)
	}

	// The lease begins. This is the call BeginRawPassthrough makes.
	statusState.InvalidatePreLeaseStatus()

	status := getStatus(t)
	if status.Provenance == "status-poll" {
		t.Fatal("/api/v1/status still labels canonical status status-poll while a lease holds the port")
	}
	if status.TemperatureC != nil || status.TX != nil || status.OutputLevel != "" {
		t.Fatalf("/api/v1/status still serves pre-lease protocol-only fields: temp=%v tx=%v outputLevel=%q", status.TemperatureC, status.TX, status.OutputLevel)
	}
	if status.Band != "20m" {
		t.Fatalf("band = %q, want display-derived state to keep working during the lease", status.Band)
	}

	alarms := getAlarms(t)
	if alarms.Monitor.State == monitoring.StateWarning || alarms.Monitor.State == monitoring.StateTrip {
		t.Fatalf("/api/v1/alarms evaluated a pre-lease temperature against live thresholds: %+v", alarms.Monitor)
	}
	if alarms.Monitor.Observations.MaximumTemperatureC != nil {
		t.Fatalf("alarms still observes a pre-lease temperature: %v", *alarms.Monitor.Observations.MaximumTemperatureC)
	}
}

func TestV1AlarmsReportsPreviouslyRequestedStandbyWithoutActuatingFromGET(t *testing.T) {
	temp := 46.0
	tx := false
	status := api.Status{
		Telemetry: api.Telemetry{
			OperatingState: "operate",
			TX:             &tx,
			TemperatureC:   &temp,
			Source:         "serial",
			Provenance:     "status-poll",
		},
		RecentContact: true,
	}
	buttons := &stubButtonTransport{result: api.ActionResult{Sent: true}}
	controller := monitoring.NewController(buttons)
	controlSettings := monitoring.ControlSettings{
		Enabled: true,
		Armed:   true,
		Thresholds: monitoring.Thresholds{
			TemperatureWarningC: 40,
			TemperatureTripC:    45,
			TemperatureResetC:   39,
		},
	}
	controller.Observe(context.Background(), status, controlSettings)

	statusState := runtime.NewStatusState(api.Status{})
	status.RecentContact = false
	statusState.UpdateProtocolNative(status)
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{
		PollingMode:                 string(config.PollingModeBoth),
		SafetyMonitoringEnabled:     true,
		OvertemperatureStandbyArmed: true,
		TemperatureWarningC:         40,
		TemperatureTripC:            45,
		TemperatureResetC:           39,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	handler := NewHandler(Options{
		Store:            runtime.NewStore(runtime.Snapshot{Source: "serial"}),
		StatusState:      statusState,
		Config:           mgr,
		SafetyController: controller,
	})

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alarms", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var body struct {
			Data alarmsResponse `json:"data"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if !body.Data.Monitor.Armed || !body.Data.Monitor.Latched || body.Data.Monitor.Action.State != monitoring.ActionSent {
			t.Fatalf("unexpected monitor action: %+v", body.Data.Monitor)
		}
	}
	if buttons.calls != 1 || buttons.action.Name != "operate" {
		t.Fatalf("controller calls/action = %d/%+v, want one operate toggle", buttons.calls, buttons.action)
	}
}

func TestV1FanPolicyReportsDesiredHighCoolingWithoutActuating(t *testing.T) {
	temp := 81.0
	tx := false
	statusState := runtime.NewStatusState(api.Status{})
	statusState.UpdateProtocolNative(api.Status{Telemetry: api.Telemetry{
		OperatingState: "operate",
		TX:             &tx,
		TemperatureC:   &temp,
		Source:         "serial",
		Provenance:     "status-poll",
	}})
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{
		PollingMode:               string(config.PollingModeBoth),
		AutomaticFanPolicyEnabled: true,
		FanHighTemperatureC:       80,
		FanNormalTemperatureC:     75,
		FanDisplayProfile:         config.FanDisplayProfileFirstSeries,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	buttons := &stubButtonTransport{}
	fanController := fanpolicy.NewController()
	protocolStatus := statusState.CurrentProtocolNative()
	protocolStatus.RecentContact = true
	fanController.Observe(protocolStatus, fanpolicy.Settings{
		Enabled:            true,
		HighTemperatureC:   80,
		NormalTemperatureC: 75,
		DisplayProfile:     fanpolicy.SupportedDisplayProfile,
	})
	handler := NewHandler(Options{
		Store:           runtime.NewStore(runtime.Snapshot{Source: "serial"}),
		StatusState:     statusState,
		Config:          mgr,
		FanPolicy:       fanController,
		ButtonTransport: buttons,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/fan-policy", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Success bool             `json:"success"`
		Data    fanpolicy.Result `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Data.State != fanpolicy.StateBlocked ||
		body.Data.DesiredPolicy != fanpolicy.PolicyHigh ||
		body.Data.ActionAvailable || body.Data.Pending {
		t.Fatalf("unexpected fan-policy result: %+v", body.Data)
	}
	if body.Data.Navigation.WaypointTrace == nil || body.Data.Navigation.RecoveryAttempted ||
		body.Data.Navigation.RecoveryFromScreen != "" {
		t.Fatalf("fan-policy endpoint omitted or overclaimed navigation diagnostics: %+v", body.Data.Navigation)
	}
	if buttons.calls != 0 {
		t.Fatalf("GET actuated button transport %d times", buttons.calls)
	}

	if _, err := mgr.Update(config.Settings{
		PollingMode:               string(config.PollingModeBoth),
		AutomaticFanPolicyEnabled: true,
		FanHighTemperatureC:       90,
		FanNormalTemperatureC:     70,
		FanDisplayProfile:         config.FanDisplayProfileFirstSeries,
	}); err != nil {
		t.Fatalf("Update current fan settings: %v", err)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/fan-policy", nil))
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode updated response: %v", err)
	}
	if body.Data.Thresholds.HighTemperatureC != 90 || body.Data.Thresholds.NormalTemperatureC != 70 {
		t.Fatalf("endpoint returned stale thresholds: %+v", body.Data.Thresholds)
	}
	if buttons.calls != 0 {
		t.Fatalf("updated GET actuated button transport %d times", buttons.calls)
	}
}

func TestV1FanPolicyOverridePersistsAndDefaultsToUntilDisabled(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := mgr.Update(config.Settings{
		PollingMode:           string(config.PollingModeBoth),
		FanHighTemperatureC:   50,
		FanNormalTemperatureC: 42,
		FanDisplayProfile:     config.FanDisplayProfileFirstSeries,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	tx := false
	temp := 30.0
	statusState := runtime.NewStatusState(api.Status{})
	statusState.UpdateProtocolNative(api.Status{Telemetry: api.Telemetry{
		ModelName:      "EXPERT 1.3K-FA",
		OperatingState: "standby",
		TX:             &tx,
		TemperatureC:   &temp,
		Source:         "serial",
		Provenance:     "status-poll",
	}})
	controller := fanpolicy.NewController()
	controller.ConfigurePersistence(fanpolicy.PersistentState{}, false, func(state fanpolicy.PersistentState) error {
		return mgr.UpdateFanPolicyState(config.FanPolicyRuntimeState{
			ManualOverride:                state.ManualOverride,
			ManualOverrideDurationMinutes: state.ManualOverrideDurationMinutes,
			ManualOverrideUntil:           state.ManualOverrideUntil,
			LastVerifiedPolicy:            state.LastVerifiedPolicy,
			LastVerifiedAt:                state.LastVerifiedAt,
			LastVerifiedSource:            state.LastVerifiedSource,
		})
	})
	handler := NewHandler(Options{
		Store:       runtime.NewStore(runtime.Snapshot{Source: "serial"}),
		StatusState: statusState,
		Config:      mgr,
		FanPolicy:   controller,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/fan-policy/override", strings.NewReader(`{"mode":"contest"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Success bool             `json:"success"`
		Data    fanpolicy.Result `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || !body.Data.ManualOverride.Active ||
		body.Data.ManualOverride.Policy != fanpolicy.PolicyHigh ||
		body.Data.ManualOverride.Until != "" ||
		body.Data.DesiredPolicySource != "manual-override" {
		t.Fatalf("unexpected override response: %+v", body.Data)
	}
	if got := mgr.FanPolicyState(); got.ManualOverride != fanpolicy.PolicyHigh || got.ManualOverrideUntil != "" {
		t.Fatalf("override was not persisted until disabled: %+v", got)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/fan-policy/override", strings.NewReader(`{"mode":"automatic"}`))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("clear status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := mgr.FanPolicyState(); got.ManualOverride != "" {
		t.Fatalf("automatic mode did not clear persisted override: %+v", got)
	}
}

func TestV1FanPolicyOverrideAndVerifyValidateRequests(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	controller := fanpolicy.NewController()
	handler := NewHandler(Options{
		Store:       runtime.NewStore(runtime.Snapshot{}),
		StatusState: runtime.NewStatusState(api.Status{}),
		Config:      mgr,
		FanPolicy:   controller,
	})
	for _, body := range []string{
		`{"mode":"turbo"}`,
		`{"mode":"automatic","durationMinutes":15}`,
		`{"mode":"contest","durationMinutes":0}`,
		`{"mode":"contest","durationMinutes":10081}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/fan-policy/override", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d response=%s", body, rec.Code, rec.Body.String())
		}
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/fan-policy/verify", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("verify status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data fanpolicy.Result `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode verify response: %v", err)
	}
	if !body.Data.Verification.Requested || body.Data.DesiredPolicySource != "verification" {
		t.Fatalf("verification was not queued: %+v", body.Data)
	}
}

func TestV1FanPolicyFailureResponsesExposeCauseAndRequireVerifiedRecovery(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	now := time.Now().UTC()
	tx := false
	status := api.Status{
		Telemetry: api.Telemetry{
			ModelName:      "EXPERT 1.3K-FA",
			OperatingState: "standby",
			TX:             &tx,
			Source:         "serial",
			Provenance:     "status-poll",
		},
		RecentContact: true,
		LastContactAt: now.Format(time.RFC3339Nano),
	}
	statusState := runtime.NewStatusState(api.Status{})
	statusState.UpdateProtocolNative(status)
	buttons := &stubButtonTransport{err: errors.New("serial unavailable")}
	controller := fanpolicy.NewController(buttons)
	settings := fanpolicy.Settings{
		DisplayProfile:     fanpolicy.SupportedDisplayProfile,
		HighTemperatureC:   50,
		NormalTemperatureC: 42,
	}
	if err := controller.SetManualOverride(fanpolicy.PolicyHigh, 0); err != nil {
		t.Fatalf("SetManualOverride: %v", err)
	}
	controller.Observe(status, settings)
	home := display.NewState()
	home.SetRow(1, "                       EXPERT 1.3K-FA")
	home.SetRow(2, "                       Solid State")
	home.SetRow(3, "                       Fully Automatic")
	home.SetRow(4, "                Standby")
	home.SetRow(6, "IN  BAND ANT BNK  CAT   OUT   SWR   TEMP")
	home.SetRow(7, " 2   40m  4b  A  KENWD  LOW  --.--  26 C")
	operate := false
	failed := controller.ObserveDisplay(fanpolicy.DisplayObservation{State: home, Generation: 1, TX: &tx, Operate: &operate})
	if failed.State != fanpolicy.StateFailed {
		t.Fatalf("controller did not fail closed: %+v", failed)
	}

	handler := NewHandler(Options{
		Store:       runtime.NewStore(runtime.Snapshot{}),
		StatusState: statusState,
		Config:      mgr,
		FanPolicy:   controller,
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/fan-policy/override", strings.NewReader(`{"mode":"normal"}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("override status = %d body=%s", rec.Code, rec.Body.String())
	}
	var conflict struct {
		Success bool             `json:"success"`
		Error   string           `json:"error"`
		Data    fanpolicy.Result `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&conflict); err != nil {
		t.Fatalf("decode conflict: %v", err)
	}
	if conflict.Success || conflict.Data.Navigation.LastError == "" || conflict.Data.Navigation.RecoveryInstructions == "" {
		t.Fatalf("conflict omitted failed navigation details: %+v", conflict)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/fan-policy/recover", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "newer checksum-valid home") {
		t.Fatalf("stale recovery status = %d body=%s", rec.Code, rec.Body.String())
	}
	controller.ObserveDisplay(fanpolicy.DisplayObservation{State: home, Generation: 2, TX: &tx, Operate: &operate})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/fan-policy/recover", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery status = %d body=%s", rec.Code, rec.Body.String())
	}
	if current := controller.Current(); current.State != fanpolicy.StateDisabled || current.ManualOverride.Active || current.Navigation.MayBeInMenu {
		t.Fatalf("recovery did not clear failure safely: %+v", current)
	}
}

func TestRenderEndpointDefaultsToRuntimeSnapshot(t *testing.T) {
	runtimeState := display.DemoStateAlt()
	fixtureState := display.DemoState()
	store := runtime.NewStore(runtime.Snapshot{State: runtimeState, FrameKind: "home", Sequence: 2})

	handler := newTestHandler(store, runtime.FixtureCatalog{
		States: map[string]display.State{"home": fixtureState},
	})

	runtimeReq := httptest.NewRequest(http.MethodGet, "/render.png", nil)
	runtimeRec := httptest.NewRecorder()
	handler.ServeHTTP(runtimeRec, runtimeReq)
	if runtimeRec.Code != http.StatusOK {
		t.Fatalf("runtime render status = %d, want %d", runtimeRec.Code, http.StatusOK)
	}

	fixtureReq := httptest.NewRequest(http.MethodGet, "/render.png?kind=home", nil)
	fixtureRec := httptest.NewRecorder()
	handler.ServeHTTP(fixtureRec, fixtureReq)
	if fixtureRec.Code != http.StatusOK {
		t.Fatalf("fixture render status = %d, want %d", fixtureRec.Code, http.StatusOK)
	}

	if bytes.Equal(runtimeRec.Body.Bytes(), fixtureRec.Body.Bytes()) {
		t.Fatal("default render unexpectedly matched fixture render; watch UI is not proving runtime path")
	}
}

func TestStateEndpointRejectsUnknownFixtureKind(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{State: display.DemoStateAlt(), FrameKind: "home", Sequence: 1})
	handler := newTestHandler(store, runtime.FixtureCatalog{
		States: map[string]display.State{"home": display.DemoState()},
		Frames: map[string]api.FrameInfo{"home": {Source: "fixtures/home.bin"}},
	})

	req := httptest.NewRequest(http.MethodGet, "/state?kind=nope", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if body := rec.Body.String(); body == "" || !bytes.Contains(rec.Body.Bytes(), []byte("unknown fixture kind: nope")) {
		t.Fatalf("body = %q, want unknown fixture kind error", body)
	}
}

func TestV1DisplayStateRejectsUnknownFixtureKindWithEnvelope(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{State: display.DemoStateAlt(), FrameKind: "home", Sequence: 1})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/display/state?kind=nope", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	var body struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Error != "unknown fixture kind: nope" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestV1ButtonActionUsesEnvelope(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	transport := &stubButtonTransport{result: api.ActionResult{Name: "set", Sent: true, Queued: false, Transport: "serial", FrameHex: "555555011111"}}
	handler := newTestHandlerWithTransport(store, runtime.FixtureCatalog{}, transport)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions/button", bytes.NewBufferString(`{"name":" Set "}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool             `json:"success"`
		Message string           `json:"message"`
		Data    api.ActionResult `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Message != "button sent" || !body.Data.Sent || body.Data.Name != "set" {
		t.Fatalf("unexpected body: %+v", body)
	}
	if transport.action.Name != "set" {
		t.Fatalf("transport action = %+v, want normalized set", transport.action)
	}
}

func TestV1ButtonActionRejectsUnsafeButtonWithEnvelope(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	transport := &stubButtonTransport{result: api.ActionResult{Transport: "serial"}, err: transport.InvalidButtonActionError("back")}
	handler := newTestHandlerWithTransport(store, runtime.FixtureCatalog{}, transport)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions/button", bytes.NewBufferString(`{"name":"back"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	var body struct {
		Success bool             `json:"success"`
		Error   string           `json:"error"`
		Data    api.ActionResult `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Error != "unsupported button action: back" || body.Data.Name != "back" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestLegacyButtonActionCompatibilityRouteUsesSameHandler(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	transport := &stubButtonTransport{result: api.ActionResult{Name: "left", Sent: true, Queued: false, Transport: "serial"}}
	handler := newTestHandlerWithTransport(store, runtime.FixtureCatalog{}, transport)

	req := httptest.NewRequest(http.MethodPost, "/api/actions/button", bytes.NewBufferString(`{"name":"left"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestV1ButtonActionReturnsTransportUnavailableWhenMissing(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := newTestHandlerWithTransport(store, runtime.FixtureCatalog{}, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions/button", bytes.NewBufferString(`{"name":"set"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var body struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Error != "button transport unavailable" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestV1ButtonActionReturnsInternalErrorDetails(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	transport := &stubButtonTransport{result: api.ActionResult{Transport: "serial"}, err: errors.New("write button frame: serial offline")}
	handler := newTestHandlerWithTransport(store, runtime.FixtureCatalog{}, transport)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions/button", bytes.NewBufferString(`{"name":"set"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestV1DisplayStateMethodNotAllowedUsesEnvelope(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/display/state", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	var body struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Error != "method not allowed" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestHealthzIncludesVersionHeader(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: runtime.NewStatusState(api.Status{}),
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
		Fixtures:    runtime.FixtureCatalog{},
		Version:     VersionInfo{Version: "1.2.3", Commit: "abcdef", BuildDate: "2026-04-24T17:00:00Z", Channel: "stable"},
	})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("X-Expert-Amp-Version"); got != "1.2.3" {
		t.Fatalf("X-Expert-Amp-Version = %q, want 1.2.3", got)
	}
	if got := rec.Body.String(); got != "ok\n" {
		t.Fatalf("body = %q, want ok", got)
	}
}

func TestVersionEndpointUsesEnvelope(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: runtime.NewStatusState(api.Status{}),
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
		Fixtures:    runtime.FixtureCatalog{},
		Version:     VersionInfo{Version: "1.2.3", Commit: "abcdef", BuildDate: "2026-04-24T17:00:00Z", Channel: "stable"},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool        `json:"success"`
		Data    VersionInfo `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Data.Version != "1.2.3" || body.Data.Commit != "abcdef" || body.Data.Channel != "stable" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestOpenAPIDocumentEndpointServesJSON(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"openapi":"3.0.3"`) {
		t.Fatalf("unexpected body: %q", body)
	}
}

// The passthrough surface was reachable but undocumented: the served contract
// described neither the endpoint nor the two settings that turn it on, so an
// integrator reading the spec could not find it at all. This asserts against
// the real embedded document, not the stub the other tests serve, and checks
// the handler's own output against the schema that now documents it.
func TestRawPassthroughEndpointIsServedAndDocumented(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		DocsHTML:    []byte("<html>docs</html>"),
		OpenAPIJSON: apidocs.MustOpenAPIJSON(),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: runtime.NewStatusState(api.Status{}),
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
		// RawPassthrough stays nil: the disabled path is the one every install
		// serves by default, and it is the one that reported the server as
		// unable to run its own automatic controls.
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi status = %d, want %d", rec.Code, http.StatusOK)
	}

	var spec struct {
		Paths      map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("decode served openapi document: %v", err)
	}

	if _, ok := spec.Paths["/api/v1/raw-passthrough"]; !ok {
		t.Fatal("the served OpenAPI document does not describe /api/v1/raw-passthrough")
	}
	for _, schema := range []string{"Settings", "SettingsUpdateRequest"} {
		properties := spec.Components.Schemas[schema].Properties
		for _, field := range []string{"rawPassthroughEnabled", "rawPassthroughListenAddress", "rawPassthroughAllowWhileArmed"} {
			if _, ok := properties[field]; !ok {
				t.Fatalf("%s schema does not document %s", schema, field)
			}
		}
	}

	documented := spec.Components.Schemas["RawPassthrough"].Properties
	if len(documented) == 0 {
		t.Fatal("the served OpenAPI document has no RawPassthrough schema")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/raw-passthrough", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("raw-passthrough status = %d, want %d", rec.Code, http.StatusOK)
	}

	payload := rec.Body.Bytes()
	var body struct {
		Success bool                       `json:"success"`
		Data    map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatalf("decode raw-passthrough response: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false, want true: %v", body)
	}

	// Every field the handler actually emits has to be in the schema, or the
	// document is describing something other than what is served.
	for field := range body.Data {
		if _, ok := documented[field]; !ok {
			t.Fatalf("handler returned undocumented field %q", field)
		}
	}
	for _, required := range []string{"enabled", "clientConnected", "tapFresh", "automaticControlsAvailable"} {
		if _, ok := body.Data[required]; !ok {
			t.Fatalf("response omits %q, which the schema marks required", required)
		}
	}

	var disabled rawpassthrough.Status
	if err := json.Unmarshal(payload, &struct {
		Data *rawpassthrough.Status `json:"data"`
	}{Data: &disabled}); err != nil {
		t.Fatalf("decode raw-passthrough data: %v", err)
	}
	if disabled.Enabled {
		t.Fatal("enabled = true with no passthrough controller configured")
	}
	if !disabled.AutomaticControlsAvailable {
		t.Fatal("automaticControlsAvailable = false while passthrough is disabled and the server owns the port")
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/raw-passthrough", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want %d for a read-only endpoint", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestDocsEndpointServesHTML(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := newTestHandler(store, runtime.FixtureCatalog{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/docs", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, "docs") {
		t.Fatalf("unexpected body: %q", body)
	}
}

func dialWS(t *testing.T, serverURL, path string) *websocket.Conn {
	t.Helper()
	base, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("Parse server URL: %v", err)
	}
	rel, err := url.Parse(path)
	if err != nil {
		t.Fatalf("Parse websocket path: %v", err)
	}
	wsURL := base.ResolveReference(rel)
	wsURL.Scheme = strings.Replace(wsURL.Scheme, "http", "ws", 1)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	if err != nil {
		t.Fatalf("Dial websocket: %v", err)
	}
	return conn
}

func readStatusWSMessage(t *testing.T, conn *websocket.Conn) api.Status {
	t.Helper()
	var status api.Status
	readWSJSON(t, conn, &status)
	return status
}

func readWSJSON(t *testing.T, conn *websocket.Conn, dst any) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(6 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if err := json.Unmarshal(payload, dst); err != nil {
		t.Fatalf("Unmarshal websocket payload: %v payload=%s", err, string(payload))
	}
}

func boolPtr(v bool) *bool { return &v }

func TestV1RuntimeRestartReturnsEnvelopeAndInvokesCallback(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	var called bool
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: runtime.NewStatusState(api.Status{}),
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
		Fixtures:    runtime.FixtureCatalog{},
		RestartServer: func(ctx context.Context) error {
			called = true
			return nil
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/restart", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Message == "" {
		t.Fatalf("unexpected body: %+v", body)
	}
	if !called {
		t.Fatal("RestartServer callback was not invoked")
	}
}

func TestV1RuntimeRestartReturnsUnavailableWhenCallbackMissing(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		OpenAPIJSON: []byte(`{"openapi":"3.0.3"}`),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: runtime.NewStatusState(api.Status{}),
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
		Fixtures:    runtime.FixtureCatalog{},
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/restart", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var body struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Error != "server restart unavailable in this runtime" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestV1WakeActionUsesEnvelope(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	wake := &stubWakeTransport{result: api.ActionResult{Name: "wake", Sent: true, Queued: false, Transport: "serial-live-wake"}}
	handler := newTestHandlerWithOptions(store, runtime.FixtureCatalog{}, nil, nil, wake)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions/wake", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Success bool             `json:"success"`
		Message string           `json:"message"`
		Data    api.ActionResult `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Message != "wake sent" || !body.Data.Sent || body.Data.Name != "wake" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestV1WakeActionReturnsUnavailableWhenMissing(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{})
	handler := newTestHandlerWithOptions(store, runtime.FixtureCatalog{}, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions/wake", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// leaseTestPort blocks in Read until closed, so a leased session sits quietly
// instead of spinning the read loop.
type leaseTestPort struct {
	mu        sync.Mutex
	closedCh  chan struct{}
	closeOnce sync.Once
}

func (p *leaseTestPort) closedChan() chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closedCh == nil {
		p.closedCh = make(chan struct{})
	}
	return p.closedCh
}

func (p *leaseTestPort) Read([]byte) (int, error) {
	<-p.closedChan()
	// A transport error, not io.EOF: readFromPort treats EOF as "keep going",
	// which would spin the loop on a closed port instead of unwinding it.
	return 0, errors.New("port has been closed")
}
func (p *leaseTestPort) Write(buf []byte) (int, error) { return len(buf), nil }
func (p *leaseTestPort) Close() error {
	ch := p.closedChan()
	p.closeOnce.Do(func() { close(ch) })
	return nil
}
func (p *leaseTestPort) SetReadTimeout(time.Duration) error { return nil }
func (p *leaseTestPort) SetDTR(bool) error                  { return nil }
func (p *leaseTestPort) SetRTS(bool) error                  { return nil }

type leaseTestOpener struct{}

func (leaseTestOpener) Open(string, int) (serial.Port, error) { return &leaseTestPort{}, nil }

// newSettingsLeaseHarness builds a settings handler wired to a real passthrough
// listener over a stub serial port, and returns the address a test can dial to
// take the lease for real.
func newSettingsLeaseHarness(t *testing.T) (http.Handler, *config.Manager, *rawpassthrough.Controller, string) {
	t.Helper()

	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	src := runtime.NewSerialSource(runtime.SerialSourceConfig{
		Port:             "/dev/ttyTEST0",
		BaudRate:         115200,
		ReadTimeout:      10 * time.Millisecond,
		ReadSize:         512,
		MinFrameLen:      64,
		MaxBuffer:        8192,
		IOTimeout:        2 * time.Second,
		ReconnectBackoff: 50 * time.Millisecond,
	}, leaseTestOpener{}, runtime.Update{})

	srcCtx, stopSrc := context.WithCancel(context.Background())
	t.Cleanup(stopSrc)
	src.Start(srcCtx)

	controller := rawpassthrough.New(rawpassthrough.Config{
		Enabled:         true,
		ListenAddress:   "127.0.0.1:0",
		Source:          src,
		AllowWhileArmed: func() bool { return mgr.Get().Settings.RawPassthroughAllowWhileArmed },
		ArmedAutomaticControls: func() []string {
			s := mgr.Get().Settings
			var armed []string
			if s.AutomaticFanPolicyEnabled {
				armed = append(armed, "automatic fan control")
			}
			if s.SafetyMonitoringEnabled && s.OvertemperatureStandbyArmed {
				armed = append(armed, "overtemperature standby")
			}
			return armed
		},
	})
	if controller == nil {
		t.Fatal("expected a controller for an enabled config")
	}
	listenCtx, stopListener := context.WithCancel(context.Background())
	t.Cleanup(stopListener)
	go func() { _ = controller.Start(listenCtx) }()

	var addr string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if addr = controller.Addr(); addr != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if addr == "" {
		t.Fatal("listener never bound")
	}

	handler := NewHandler(Options{
		Config:         mgr,
		StatusState:    runtime.NewStatusState(api.Status{}),
		FanPolicy:      fanpolicy.NewController(),
		RawPassthrough: controller,
	})
	return handler, mgr, controller, addr
}

// waitForPassthroughLease blocks until the controller reports a connected
// client, from outside the rawpassthrough package.
func waitForPassthroughLease(t *testing.T, controller *rawpassthrough.Controller) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if controller.Status().ClientConnected {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no passthrough lease was established")
}

func TestV1SettingsAllowsArmedPassthroughOnlyWithLiveOptIn(t *testing.T) {
	handler, mgr, controller, addr := newSettingsLeaseHarness(t)
	post := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("settings: status=%d body=%s", rec.Code, rec.Body.String())
		}
		if strings.Contains(strings.ToLower(rec.Body.String()), "restart") {
			t.Fatalf("live setting incorrectly requires restart: %s", rec.Body.String())
		}
		return rec
	}
	post(`{"rawPassthroughAllowWhileArmed":true,"automaticFanPolicyEnabled":true,"safetyMonitoringEnabled":true,"overtemperatureStandbyArmed":true,"temperatureWarningC":55,"temperatureTripC":65}`)
	before := mgr.Get().Settings
	reloaded, err := config.NewManager(mgr.Get().Path, ":8088")
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Get().Settings.RawPassthroughAllowWhileArmed {
		t.Fatal("opt-in was not persisted")
	}
	if s := controller.Status(); len(s.ArmedControls) != 2 || len(s.BlockedByArmedControls) != 0 || len(s.PausedForLease) != 0 {
		t.Fatalf("idle opted-in diagnostics: %+v", s)
	}
	ts := httptest.NewServer(handler)
	defer ts.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/status/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if s := readStatusWSMessage(t, ws); len(s.PausedForLease) != 0 {
		t.Fatalf("idle websocket: %+v", s)
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	waitForPassthroughLease(t, controller)
	for _, path := range []string{"/api/v1/raw-passthrough", "/api/v1/status"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var reply struct {
			Data struct {
				PausedForLease []string `json:"pausedForLease"`
				Blocked        []string `json:"blockedByArmedControls"`
				Note           string   `json:"note"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		if len(reply.Data.PausedForLease) != 2 || len(reply.Data.Blocked) != 0 {
			t.Fatalf("%s: %s", path, rec.Body.String())
		}
		if path == "/api/v1/raw-passthrough" && (!strings.Contains(reply.Data.Note, "Armed controls paused for this lease:") || strings.Contains(reply.Data.Note, "unavailable while these automatic controls are armed")) {
			t.Fatalf("lease note claims refusal instead of pause: %s", reply.Data.Note)
		}
	}
	if s := readStatusWSMessage(t, ws); len(s.PausedForLease) != 2 {
		t.Fatalf("leased websocket: %+v", s)
	}
	if got := mgr.Get().Settings; !reflect.DeepEqual(got, before) {
		t.Fatalf("lease changed settings: %+v", got)
	}
	post(`{"rawPassthroughAllowWhileArmed":false,"automaticFanPolicyEnabled":false,"overtemperatureStandbyArmed":false}`)
	if s := controller.Status(); !s.ClientConnected || len(s.ArmedControls) != 0 || len(s.PausedForLease) != 0 {
		t.Fatalf("disarmed controls still reported paused: %+v", s)
	}
	post(`{"rawPassthroughAllowWhileArmed":true,"automaticFanPolicyEnabled":true,"overtemperatureStandbyArmed":true}`)
	post(`{"rawPassthroughAllowWhileArmed":false}`)
	if s := controller.Status(); !s.ClientConnected || len(s.PausedForLease) != 2 || len(s.BlockedByArmedControls) != 0 {
		t.Fatalf("opt-out killed or misreported existing lease: %+v", s)
	}
	conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for controller.Status().ClientConnected && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if s := controller.Status(); s.ClientConnected || len(s.PausedForLease) != 0 || len(s.BlockedByArmedControls) != 2 {
		t.Fatalf("released diagnostics: %+v", s)
	}
	for {
		if s := readStatusWSMessage(t, ws); len(s.PausedForLease) == 0 {
			break
		}
	}
	loaded, err := config.NewManager(mgr.Get().Path, ":8088")
	if err != nil {
		t.Fatal(err)
	}
	if s := loaded.Get().Settings; !s.AutomaticFanPolicyEnabled || !s.OvertemperatureStandbyArmed || !s.SafetyMonitoringEnabled || s.RawPassthroughAllowWhileArmed {
		t.Fatalf("saved controls did not stay armed: %+v", s)
	}
	refused, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer refused.Close()
	refused.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, err := refused.Read(make([]byte, 1)); n != 0 || err == nil {
		t.Fatalf("next lease was not refused: n=%d err=%v", n, err)
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("refusal timed out")
	}
}

// Without the opt-in, arming during a lease must still return 409 without
// persisting controls that cannot act.
func TestV1SettingsRefusesArmingWhileAPassthroughClientHoldsThePort(t *testing.T) {
	handler, mgr, controller, addr := newSettingsLeaseHarness(t)

	// Arming is allowed while nothing holds the port.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"automaticFanPolicyEnabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("idle arming status = %d body=%s", rec.Code, rec.Body.String())
	}
	// Put it back so the lease can be taken at all.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"automaticFanPolicyEnabled":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("disarm status = %d body=%s", rec.Code, rec.Body.String())
	}

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	waitForPassthroughLease(t, controller)

	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{name: "automatic fan control", body: `{"automaticFanPolicyEnabled":true}`, want: "automatic fan control"},
		{name: "overtemperature standby", body: `{"safetyMonitoringEnabled":true,"overtemperatureStandbyArmed":true}`, want: "overtemperature standby"},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(tc.body)))
		if rec.Code != http.StatusConflict {
			t.Fatalf("%s: status = %d, want 409; body=%s", tc.name, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s: body %q does not name the control", tc.name, rec.Body.String())
		}
	}

	settings := mgr.Get().Settings
	if settings.AutomaticFanPolicyEnabled {
		t.Fatal("automatic fan control was persisted as armed during a lease")
	}
	if settings.SafetyMonitoringEnabled && settings.OvertemperatureStandbyArmed {
		t.Fatal("overtemperature standby was persisted as armed during a lease")
	}

	// Everything that does not arm a control still goes through untouched.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"menuDebugEnabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("unrelated setting during a lease: status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !mgr.Get().Settings.MenuDebugEnabled {
		t.Fatal("unrelated setting was not persisted during a lease")
	}
}

// Holding the setup boundary across the commit is not enough on its own: what
// the update is deciding about has to be read inside it too.
//
// The handler used to snapshot the settings before reading the request body,
// which is network I/O of unbounded duration. An update that stalled there
// could be overtaken -- another update disarms a control, a client takes the
// port -- and would then merge onto the snapshot it took at the start. Both the
// stale value and the merged one read armed, so controlsNewlyArmedBy saw no
// transition, the boundary was skipped entirely, and the armed control was
// written back underneath a live lease that refuses every write it would make.
//
// The body arrives through an io.Pipe so the stall is exact rather than timed:
// a pipe write does not return until the decoder has read it, which is proof
// the request is parked mid-body with its snapshot already taken.
func TestV1SettingsDoesNotDecideArmingFromASnapshotTakenBeforeTheBody(t *testing.T) {
	handler, mgr, controller, addr := newSettingsLeaseHarness(t)

	// Start armed, so a stale snapshot has something to carry forward.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"automaticFanPolicyEnabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("arming status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Request A: an unrelated update that stalls part-way through its body.
	pr, pw := io.Pipe()
	stalled := httptest.NewRecorder()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		handler.ServeHTTP(stalled, httptest.NewRequest(http.MethodPost, "/api/v1/settings", pr))
	}()
	if _, err := pw.Write([]byte(`{"menuDebugEnabled":true`)); err != nil {
		t.Fatalf("write partial body: %v", err)
	}

	// Request B disarms the control while A is parked.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(`{"automaticFanPolicyEnabled":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("disarm status = %d body=%s", rec.Code, rec.Body.String())
	}

	// With it disarmed, a client can now take the port.
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	waitForPassthroughLease(t, controller)

	// A resumes and commits.
	if _, err := pw.Write([]byte(`}`)); err != nil {
		t.Fatalf("write rest of body: %v", err)
	}
	if err := pw.Close(); err != nil {
		t.Fatalf("close body: %v", err)
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the stalled settings update never completed")
	}
	if stalled.Code != http.StatusOK {
		t.Fatalf("stalled update status = %d, want 200; body=%s", stalled.Code, stalled.Body.String())
	}

	settings := mgr.Get().Settings
	if settings.AutomaticFanPolicyEnabled {
		t.Fatal("automatic fan control was rearmed during a live lease by an unrelated update that had merged onto a stale snapshot. The arming decision has to be made from settings read inside the boundary, not from a snapshot taken before the request body")
	}
	if !settings.MenuDebugEnabled {
		t.Fatal("the stalled update reported success without persisting its own change")
	}
}

// Raw passthrough leases the serial source, and no serial source is built while
// pollingMode is off. Saving both left a configuration that asked for
// passthrough and reported it unavailable, with nothing to say the two settings
// had contradicted each other.
func TestV1SettingsRejectsPassthroughWithoutPolling(t *testing.T) {
	mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := NewHandler(Options{
		Config:      mgr,
		StatusState: runtime.NewStatusState(api.Status{}),
		FanPolicy:   fanpolicy.NewController(),
	})

	post := func(t *testing.T, body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(body)))
		return rec
	}

	// Turning polling off while passthrough is enabled is refused, in every
	// spelling that reaches storage as "off". The request is validated before
	// the manager normalizes it, so a check against the raw value lets
	// "OFF" and " off " through and then stores exactly the state it refused.
	for _, mode := range []string{"off", "OFF", "Off", " off ", "\toff\n"} {
		body, err := json.Marshal(map[string]any{"rawPassthroughEnabled": true, "pollingMode": mode})
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		rec := post(t, string(body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("pollingMode %q: status = %d, want 400; body=%s", mode, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "pollingMode") {
			t.Fatalf("pollingMode %q: body %q does not name the setting that has to change", mode, rec.Body.String())
		}
		if settings := mgr.Get().Settings; settings.RawPassthroughEnabled || settings.PollingMode == string(config.PollingModeOff) {
			t.Fatalf("pollingMode %q: the refused combination was persisted anyway: %+v", mode, settings)
		}
	}

	// A value that normalizes to something else is not this conflict at all:
	// unrecognized modes become "both", so they must still be accepted.
	if rec := post(t, `{"rawPassthroughEnabled":true,"pollingMode":"not-a-mode"}`); rec.Code != http.StatusOK {
		t.Fatalf("unrecognized polling mode: status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if settings := mgr.Get().Settings; settings.PollingMode != string(config.PollingModeBoth) {
		t.Fatalf("pollingMode = %q, want it normalized to both", settings.PollingMode)
	}
	if rec := post(t, `{"rawPassthroughEnabled":false}`); rec.Code != http.StatusOK {
		t.Fatalf("disabling passthrough: status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Either setting alone is fine.
	if rec := post(t, `{"pollingMode":"off"}`); rec.Code != http.StatusOK {
		t.Fatalf("polling off without passthrough: status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := post(t, `{"rawPassthroughEnabled":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("enabling passthrough onto polling off: status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	if rec := post(t, `{"rawPassthroughEnabled":true,"pollingMode":"both"}`); rec.Code != http.StatusOK {
		t.Fatalf("passthrough with polling: status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !mgr.Get().Settings.RawPassthroughEnabled {
		t.Fatal("a valid passthrough configuration was not persisted")
	}
}

// Only a disarmed-to-armed transition is a conflict. Re-sending a control that
// is already armed arms nothing, and disarming must never be blocked.
func TestControlsNewlyArmedByNamesOnlyTransitions(t *testing.T) {
	armed := config.Settings{AutomaticFanPolicyEnabled: true, SafetyMonitoringEnabled: true, OvertemperatureStandbyArmed: true}
	disarmed := config.Settings{}

	if got := controlsNewlyArmedBy(disarmed, armed); len(got) != 2 {
		t.Fatalf("arming both = %v, want two controls", got)
	}
	if got := controlsNewlyArmedBy(armed, armed); len(got) != 0 {
		t.Fatalf("re-sending an armed state = %v, want none", got)
	}
	if got := controlsNewlyArmedBy(armed, disarmed); len(got) != 0 {
		t.Fatalf("disarming = %v, want none", got)
	}
	// Safety monitoring off means overtemperature standby is not armed at all.
	halfArmed := config.Settings{OvertemperatureStandbyArmed: true}
	if got := controlsNewlyArmedBy(disarmed, halfArmed); len(got) != 0 {
		t.Fatalf("standby armed without safety monitoring = %v, want none", got)
	}
}

// A status websocket must not be able to miss an authority transition that
// lands while it is connecting.
//
// Before the fix the handler resolved and sent its first payload and only then
// subscribed, so a transition published in that gap -- which spans a JSON
// marshal and a socket write, not a single instruction -- reached nobody. With
// a static display nothing else ever wakes the socket, so it served the wrong
// authority for the life of the connection.
//
// The window is timing-dependent, so this drives it repeatedly with jittered
// offsets rather than claiming to hit it deterministically. Each attempt must
// converge: either the initial payload already reflects the lease, or a
// correction follows it.
func TestV1StatusWebsocketDoesNotLoseATransitionRacingConnectionSetup(t *testing.T) {
	store := runtime.NewStore(runtime.Snapshot{
		Telemetry: api.Telemetry{
			Band:       "20m",
			Source:     "serial",
			Confidence: "display-derived",
			Provenance: "display-frame",
		},
		UpdatedAt: time.Now().UTC(),
	})

	temperature := 42.0
	polled := api.Status{
		Telemetry: api.Telemetry{
			OperatingState: "operate",
			TemperatureC:   &temperature,
			Source:         "serial",
			Confidence:     "protocol-native",
			Provenance:     "status-poll",
		},
		BandCode: "05",
		BandText: "20m",
	}

	statusState := runtime.NewStatusState(api.Status{})
	handler := NewHandler(Options{
		IndexHTML:   []byte("ok"),
		ROM:         font.Builtin(),
		Store:       store,
		StatusState: statusState,
		DemoState:   display.DemoState(),
		AltState:    display.DemoStateAlt(),
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	const attempts = 400
	for attempt := range attempts {
		// Start every attempt authoritative again. The display never moves, so
		// the status subscription is the only thing that can wake the socket.
		statusState.UpdateProtocolNative(polled)

		fired := make(chan struct{})
		go func(offset time.Duration) {
			time.Sleep(offset)
			statusState.InvalidatePreLeaseStatus()
			close(fired)
		}(time.Duration(attempt%200) * 2 * time.Microsecond)

		conn := dialWS(t, server.URL, "/api/v1/status/ws")
		<-fired

		converged := false
		deadline := time.Now().Add(3 * time.Second)
		for !converged && time.Now().Before(deadline) {
			if err := conn.SetReadDeadline(deadline); err != nil {
				t.Fatalf("attempt %d: SetReadDeadline: %v", attempt, err)
			}
			_, payload, err := conn.ReadMessage()
			if err != nil {
				break
			}
			var status api.Status
			if err := json.Unmarshal(payload, &status); err != nil {
				t.Fatalf("attempt %d: Unmarshal: %v payload=%s", attempt, err, string(payload))
			}
			if status.Provenance != "status-poll" {
				converged = true
			}
		}
		conn.Close()

		if !converged {
			t.Fatalf("attempt %d: the websocket never saw the lease. A transition published while the handler was connecting reached nobody, and with a static display nothing else will ever wake it", attempt)
		}
	}
}

// pollingMode off and rawPassthroughEnabled true contradict each other: no
// serial source is built, so passthrough gets nothing to lease. The endpoint
// has to say which setting won rather than reporting a bare "disabled" that
// reads as though the operator had turned passthrough off themselves.
func TestV1RawPassthroughExplainsWhyItIsUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mutate   func(config.Settings) config.Settings
		contains string
	}{
		{
			name: "polling off",
			mutate: func(s config.Settings) config.Settings {
				s.PollingMode = "off"
				s.SerialPort = "/dev/ttyTEST0"
				s.RawPassthroughEnabled = true
				return s
			},
			contains: "pollingMode is off",
		},
		{
			name:     "no serial port",
			mutate:   func(s config.Settings) config.Settings { s.SerialPort = ""; s.RawPassthroughEnabled = true; return s },
			contains: "no serial port is configured",
		},
		{
			name:     "genuinely disabled",
			mutate:   func(s config.Settings) config.Settings { s.RawPassthroughEnabled = false; return s },
			contains: "raw serial passthrough is disabled",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			if _, err := mgr.Update(tc.mutate(mgr.Get().Settings)); err != nil {
				t.Fatalf("Update: %v", err)
			}

			handler := NewHandler(Options{
				Config:      mgr,
				StatusState: runtime.NewStatusState(api.Status{}),
				FanPolicy:   fanpolicy.NewController(),
			})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/raw-passthrough", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.contains) {
				t.Fatalf("body %q does not explain the state (want %q)", rec.Body.String(), tc.contains)
			}
		})
	}
}

// Toggling passthrough or moving its listener changes the persisted settings and
// nothing about the running controller, which is built from the startup
// snapshot. The reply has to say a restart is needed.
func TestV1SettingsReportsRawPassthroughChangesAsRestartRequiring(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "enable", body: `{"rawPassthroughEnabled":true}`},
		{name: "listen address", body: `{"rawPassthroughListenAddress":":7399"}`},
		{name: "idle timeout", body: `{"rawPassthroughClientIdleTimeoutSeconds":3}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, err := config.NewManager(filepath.Join(t.TempDir(), "expert-amp-server.json"), ":8088")
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			handler := NewHandler(Options{
				Config:      mgr,
				StatusState: runtime.NewStatusState(api.Status{}),
				FanPolicy:   fanpolicy.NewController(),
			})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader(tc.body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "restart") {
				t.Fatalf("reply %q does not mention a restart", rec.Body.String())
			}
		})
	}
}
