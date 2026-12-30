
    // ─── Tab management ───────────────────────────────────────────────────────
    function switchTab(tab) {
      ['watch', 'settings'].forEach(t => {
        document.getElementById('view-' + t).classList.toggle('active', t === tab);
        const button = document.getElementById('tab-' + t);
        button.classList.toggle('active', t === tab);
        if (t === tab) button.setAttribute('aria-current', 'page');
        else button.removeAttribute('aria-current');
      });
      // When switching to settings, refresh the fields from current config
      if (tab === 'settings') {
        loadSettingsPage();
      }
      updateFanPolicyPolling();
    }
    window.switchTab = switchTab;

    // ─── Layout management ────────────────────────────────────────────────────
    const PAGE_PARAMS = new URLSearchParams(location.search);
    const NIGHT_KEY = 'expertAmpNight';
    const kiosk = PAGE_PARAMS.get('kiosk') === '1';
    document.body.classList.toggle('kiosk', kiosk);
    function applyNight() { document.documentElement.classList.toggle('night', PAGE_PARAMS.has('night') ? PAGE_PARAMS.get('night') === '1' : localStorage.getItem(NIGHT_KEY) === 'true'); }
    applyNight();
    const LAYOUT_KEY   = 'expertAmpLayout';
    const SCALE_KEY    = 'expertAmpScale';
    const POLARITY_KEY = 'expertAmpLcdPolarity';
    const OPERATOR_DISPLAY_KEY = 'expertAmpOperatorShowDisplay';
    const OPERATOR_HELP_KEY = 'expertAmpOperatorHelpMode';
    const OPERATOR_MENU_CONTROLS_KEY = 'expertAmpOperatorShowMenuControls';
    const OPERATOR_FAULT_PREVIEW_KEY = 'expertAmpOperatorFaultPreview';
    const DEFAULT_LAYOUT = 'panel';
    const DEFAULT_SCALE    = '4';
    const DEFAULT_POLARITY = 'normal';
    const DEFAULT_OPERATOR_SHOW_DISPLAY = true;
    const DEFAULT_OPERATOR_HELP_MODE = false;
    const DEFAULT_OPERATOR_SHOW_MENU_CONTROLS = true;
    const DEFAULT_OPERATOR_FAULT_PREVIEW = 'off';
    let fanPolicyPollTimer = null;
    let fanPolicyPollInFlight = false;
    let lastFanPolicyRenderJSON = '';
    const WATCH_LAYOUTS = {
      classic: {rootId:'layout-classic',templateId:'watch-layout-classic-template',init:initClassic},
      glance: {rootId:'layout-glance',templateId:'watch-layout-glance-template',init:initGlance},
      strip: {rootId:'layout-strip',templateId:'watch-layout-strip-template',init:initStrip},
      panel: {
        rootId: 'layout-panel',
        templateId: 'watch-layout-panel-template',
        screenId: 'screen-panel',
        feedbackId: 'panel-action-feedback',
      },
      operator: {
        rootId: 'layout-operator',
        templateId: 'watch-layout-operator-template',
        screenId: 'screen-operator',
        feedbackId: 'action-feedback-operator',
      },
    };

    function normalizeLayout(layout) {
      const requested = layout || DEFAULT_LAYOUT;
      if (WATCH_LAYOUTS[requested] && !WATCH_LAYOUTS[requested].disabled) {
        return requested;
      }
      return DEFAULT_LAYOUT;
    }

    function renderWatchLayouts() {
      Object.values(WATCH_LAYOUTS).forEach(cfg => {
        const root = document.getElementById(cfg.rootId);
        const template = document.getElementById(cfg.templateId);
        if (!root || !template) return;
        root.innerHTML = template.innerHTML;
      });
    }

    function currentLayout() {
      return normalizeLayout(PAGE_PARAMS.get('layout') || localStorage.getItem(LAYOUT_KEY));
    }

    function currentScale() {
      return localStorage.getItem(SCALE_KEY) || DEFAULT_SCALE;
    }

    function currentPolarity() {
      return localStorage.getItem(POLARITY_KEY) || DEFAULT_POLARITY;
    }

    function currentOperatorShowDisplay() {
      const raw = localStorage.getItem(OPERATOR_DISPLAY_KEY);
      if (raw === null) return DEFAULT_OPERATOR_SHOW_DISPLAY;
      return raw !== 'false';
    }

    function currentOperatorHelpMode() {
      const raw = localStorage.getItem(OPERATOR_HELP_KEY);
      if (raw === null) return DEFAULT_OPERATOR_HELP_MODE;
      return raw === 'true';
    }

    function currentOperatorShowMenuControls() {
      const raw = localStorage.getItem(OPERATOR_MENU_CONTROLS_KEY);
      if (raw === null) return DEFAULT_OPERATOR_SHOW_MENU_CONTROLS;
      return raw !== 'false';
    }

    function currentOperatorFaultPreview() {
      const raw = localStorage.getItem(OPERATOR_FAULT_PREVIEW_KEY);
      if (raw === null) return DEFAULT_OPERATOR_FAULT_PREVIEW;
      return raw;
    }

    function applyLayout(layout) {
      const activeLayout = normalizeLayout(layout);
      Object.entries(WATCH_LAYOUTS).forEach(([name, cfg]) => {
        const root = document.getElementById(cfg.rootId);
        if (!root) return;
        root.classList.toggle('hidden', name !== activeLayout);
      });
      document.body.classList.toggle('skin-watch', ['classic','glance','strip'].includes(activeLayout));
      updateFanPolicyPolling();
    }

    function applyPolarity(polarity) {
      Object.values(WATCH_LAYOUTS).forEach(cfg => {
        if (!cfg.screenId) return;
        const el = document.getElementById(cfg.screenId);
        if (!el) return;
        el.style.filter = polarity === 'inverted' ? 'invert(1)' : '';
      });
    }

    renderWatchLayouts();

    // ─── Shared DOM refs ──────────────────────────────────────────────────────
    const setupCard             = document.getElementById('setup');
    const setupStatus           = document.getElementById('setup-status');
    const screenPanel           = document.getElementById('screen-panel');
    const feedbackPanel         = document.getElementById('panel-action-feedback');
    const feedbackOperator      = document.getElementById('action-feedback-operator');
    const operatorDisplayToggle = document.getElementById('operator-show-display');
    const operatorHelpToggle    = document.getElementById('operator-help-mode');
    const operatorMenuControlsToggle = document.getElementById('operator-show-menu-controls');
    const operatorFaultPreviewToggle = document.getElementById('operator-fault-preview-toggle');
    const layoutFeedbackEls = Object.fromEntries(
      Object.entries(WATCH_LAYOUTS)
        .filter(([, cfg]) => cfg.feedbackId)
        .map(([name, cfg]) => [name, document.getElementById(cfg.feedbackId)])
    );
    const sourceBadge       = document.getElementById('source-badge');
    const seqBadge          = document.getElementById('seq-badge');
    const sourceBadgePanel  = document.getElementById('source-badge-panel');
    const seqBadgePanel     = document.getElementById('seq-badge-panel');
    const panelModelLabel   = document.getElementById('panel-model-label');

    let tick = 0;
    let latestStatus = null;
    let statusSocket = null;
    let statusSocketRetryTimer = null;
    let displaySocket = null;
    let displaySocketRetryTimer = null;
    let displayPollingEnabled = true;
    let lastDisplaySequence = 0;
    let stationLabels = { panelModelLabel: '', inputLabels: {}, antennaLabels: {} };
    let latestFanPolicy = null;
    let fanNoticeTimer = null;
    let lastFanNoticeKey = '';
    let dismissedFanNoticeKey = '';

    function cleanLabel(value) {
      if (value === null || value === undefined) return '';
      return String(value).trim();
    }

    function normalizeLabelMap(value) {
      const out = {};
      if (!value || typeof value !== 'object') return out;
      Object.keys(value).forEach(key => {
        const cleaned = cleanLabel(value[key]);
        if (cleaned) out[String(key)] = cleaned;
      });
      return out;
    }

    function applyStationLabels(settings) {
      const s = settings || {};
      stationLabels = {
        panelModelLabel: cleanLabel(s.panelModelLabel),
        inputLabels: normalizeLabelMap(s.inputLabels),
        antennaLabels: normalizeLabelMap(s.antennaLabels),
      };
    }

    function shortModelLabel(modelName) {
      const text = cleanLabel(modelName).replace(/^EXPERT\s+/i, '').replace(/\s+/g, ' ');
      if (!text) return '';
      return text
        .replace(/^1\.3K\s*-?\s*FA$/i, '1.3K-FA')
        .replace(/^1\.5K\s*-?\s*FA$/i, '1.5K-FA')
        .replace(/^2\.0K\s*-?\s*FA$/i, '2K-FA')
        .replace(/^2K\s*-?\s*FA$/i, '2K-FA');
    }

    function panelModelDisplay(status) {
      return stationLabels.panelModelLabel || shortModelLabel(status && status.modelName) || 'SPE';
    }

    function labelFor(mapName, value, fallbackPrefix) {
      let key = cleanLabel(value);
      const match = key.match(/[0-9]+/);
      key = match ? match[0] : '';
      const map = stationLabels[mapName] || {};
      return (key && map[key]) ? map[key] : (key ? fallbackPrefix + ' ' + key : fallbackPrefix + ' –');
    }

    function labelsFromSettingsForm() {
      const inputLabels = {};
      for (let i = 1; i <= 2; i++) {
        const value = cleanLabel(document.getElementById(`s-input-${i}-label`).value);
        if (value) inputLabels[String(i)] = value;
      }
      const antennaLabels = {};
      for (let i = 1; i <= 6; i++) {
        const value = cleanLabel(document.getElementById(`s-antenna-${i}-label`).value);
        if (value) antennaLabels[String(i)] = value;
      }
      return {
        panelModelLabel: cleanLabel(document.getElementById('s-panel-model-label').value),
        inputLabels,
        antennaLabels,
      };
    }

    function populateStationLabelFields(settings) {
      const s = settings || {};
      document.getElementById('s-panel-model-label').value = s.panelModelLabel || '';
      const inputLabels = s.inputLabels || {};
      for (let i = 1; i <= 2; i++) {
        document.getElementById(`s-input-${i}-label`).value = inputLabels[String(i)] || '';
      }
      const antennaLabels = s.antennaLabels || {};
      for (let i = 1; i <= 6; i++) {
        document.getElementById(`s-antenna-${i}-label`).value = antennaLabels[String(i)] || '';
      }
    }

    function applySettingsFromResponse(data) {
      if (!data || !data.settings) return;
      applyStationLabels(data.settings);
      populateSafetyMonitoringFields(data.settings);
      populateFanPolicyFields(data.settings);
      populateMenuDebugSetting(data.settings);
      if (panelModelLabel) panelModelLabel.textContent = panelModelDisplay(latestStatus);
      renderOperatorStatus(latestStatus);
    }

    // Apply persisted display prefs on load
    applyLayout(currentLayout());
    applyPolarity(currentPolarity());
    applyOperatorDisplayVisibility(currentOperatorShowDisplay());
    applyOperatorHelpMode(currentOperatorHelpMode());
    applyOperatorMenuControlsVisibility(currentOperatorShowMenuControls());
    updateOperatorFaultPreviewToggle();

    if (operatorDisplayToggle) {
      operatorDisplayToggle.addEventListener('change', () => {
        localStorage.setItem(OPERATOR_DISPLAY_KEY, operatorDisplayToggle.checked ? 'true' : 'false');
        applyOperatorDisplayVisibility(operatorDisplayToggle.checked);
      });
    }
    if (operatorHelpToggle) {
      operatorHelpToggle.addEventListener('change', () => {
        localStorage.setItem(OPERATOR_HELP_KEY, operatorHelpToggle.checked ? 'true' : 'false');
        applyOperatorHelpMode(operatorHelpToggle.checked);
      });
    }
    if (operatorMenuControlsToggle) {
      operatorMenuControlsToggle.addEventListener('change', () => {
        localStorage.setItem(OPERATOR_MENU_CONTROLS_KEY, operatorMenuControlsToggle.checked ? 'true' : 'false');
        applyOperatorMenuControlsVisibility(operatorMenuControlsToggle.checked);
      });
    }
    if (operatorFaultPreviewToggle) {
      operatorFaultPreviewToggle.addEventListener('click', () => {
        localStorage.setItem(OPERATOR_FAULT_PREVIEW_KEY, nextOperatorFaultPreview(currentOperatorFaultPreview()));
        updateOperatorFaultPreviewToggle();
        pollStatus();
      });
    }

    // ─── Advanced serial toggle ────────────────────────────────────────────────
    function toggleAdvancedSerial() {
      const body   = document.getElementById('advanced-serial-body');
      const toggle = document.getElementById('advanced-serial-toggle');
      const open   = body.classList.toggle('open');
      toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
      toggle.textContent = open ? 'Hide Advanced Serial settings' : 'Show Advanced Serial settings';
    }
    window.toggleAdvancedSerial = toggleAdvancedSerial;

    function toggleMenuDebug() {
      const body = document.getElementById('menu-debug-body');
      const toggle = document.getElementById('menu-debug-toggle');
      const open = body.classList.toggle('open');
      toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
      toggle.textContent = open ? 'Hide Menu Debug & Reporting' : 'Show Menu Debug & Reporting';
      if (open) loadMenuDebugSession();
      updateMenuDebugPolling();
    }
    window.toggleMenuDebug = toggleMenuDebug;

    // ─── Shared status helpers ───────────────────────────────────────────────
    function setTextIfChanged(element, value) {
      if (element && element.textContent !== value) element.textContent = value;
    }

    function setHTMLIfChanged(element, value) {
      if (element && element.innerHTML !== value) element.innerHTML = value;
    }

    function setTelemValue(id, value) {
      const el = document.getElementById(id);
      if (!el) return;
      if (value !== null && value !== undefined && value !== '') {
        setTextIfChanged(el, value);
        el.classList.remove('dim');
      } else {
        setTextIfChanged(el, '–');
        el.classList.add('dim');
      }
    }

    function setLed(id, cssClass) {
      const el = document.getElementById(id);
      if (!el) return;
      const className = 'led ' + cssClass;
      if (el.className !== className) el.className = className;
    }

    let latestDisplayLEDs = null;

    function displayLEDsFromFrame(frame) {
      const flags = frame && frame.lcdFlags;
      if (!flags || flags.checksumValid !== true || !flags.leds) return null;
      return flags.leds;
    }

    function setOperatorLCDIndicator(id, label, active) {
      const el = document.getElementById(id);
      if (!el) return;
      el.classList.toggle('active', !!active);
      el.setAttribute('aria-pressed', active ? 'true' : 'false');
      el.setAttribute('aria-label', `LCD ${label} indicator ${active ? 'active' : 'inactive'}`);
    }

    function applyOperatorLCDIndicators() {
      const leds = latestDisplayLEDs;
      setOperatorLCDIndicator('op-set-lcd-indicator', 'SET', !!(leds && leds.set));
      setOperatorLCDIndicator('op-tune-lcd-indicator', 'TUNE', !!(leds && leds.tune));
    }

    function refreshDisplayRender(force = false) {
      if (!force && !displayPollingEnabled) {
        return;
      }
      tick += 1;
      const scale = currentScale();
      const src = `/api/v1/display/render.png?scale=${scale}&tick=${tick}`;
      const layout = currentLayout();
      const activeScreenId = (WATCH_LAYOUTS[layout] && WATCH_LAYOUTS[layout].screenId) || WATCH_LAYOUTS[DEFAULT_LAYOUT].screenId;
      const activeScreen = document.getElementById(activeScreenId);
      if (activeScreen) {
        activeScreen.src = src;
      }
    }

    function applyDisplaySnapshotMeta(snap) {
      if (!snap) return;

      const cls = sourceClass(snap.source);
      const lbl = sourceLabel(snap.source);
      sourceBadge.className = 'source-tag ' + cls;
      sourceBadge.textContent = lbl;
      sourceBadgePanel.className = 'source-tag ' + cls;
      sourceBadgePanel.textContent = lbl;

      const seq = Number(snap.sequence || 0);
      lastDisplaySequence = seq;
      const seqText = seq > 0 ? '#' + seq : '';
      seqBadge.textContent = seqText;
      seqBadgePanel.textContent = seqText;
    }

    function handleDisplayRefreshEvent(event, force = false) {
      if (!event) return;
      const previousSequence = lastDisplaySequence;
      latestDisplayLEDs = displayLEDsFromFrame(event.frame);
      applyDisplaySnapshotMeta(event);
      applyFrontPanelLEDs(latestStatus);
      if (force || Number(event.sequence || 0) !== previousSequence) {
        refreshDisplayRender(force);
      }
    }

    function resetStatusIndicators() {
      setLed('led-tx', 'led-off');
      setLed('led-op', 'led-off');
      setLed('led-al', 'led-off');
      setLed('led-on', 'led-off');
      setLed('led-tune', 'led-off');
      setLed('led-set', 'led-off');
      if (panelModelLabel) panelModelLabel.textContent = panelModelDisplay(null);
      applyOperatorLCDIndicators();
    }

    let lastStatusReceivedAt = -Infinity;
    const statusSubscribers = new Set();
    function subscribeStatus(render) { statusSubscribers.add(render); return () => statusSubscribers.delete(render); }
    subscribeStatus(applyFrontPanelLEDs);
    subscribeStatus(renderOperatorStatus);
    Object.values(WATCH_LAYOUTS).forEach(cfg => {if (cfg.init) cfg.init();});

    function updateStatusIndicators(status) {
      lastStatusReceivedAt = performance.now();
      latestStatus = status || null;
      statusSubscribers.forEach(render => {
        try { render(status); }
        catch (error) { console.error('Status subscriber failed', error); }
      });
      if (!status) {
        resetStatusIndicators();
        return;
      }

      if (panelModelLabel) {
        panelModelLabel.textContent = panelModelDisplay(status);
      }

      const headerModel = document.getElementById('header-model');
      if (headerModel) {
        headerModel.textContent = status.modelName || 'SPE Expert';
      }


    }

    function sourceClass(src) {
      if (!src) return 'source-unknown';
      if (src.startsWith('fixture') || src.startsWith('demo')) return 'source-fixture';
      if (src === 'stub') return 'source-stub';
      return 'source-live';
    }

    function sourceLabel(src) {
      if (!src) return '–';
      if (src.startsWith('fixture')) return 'fixture';
      if (src === 'stub') return 'stub';
      return 'live';
    }

    function escapeHtml(value) {
      return String(value)
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;')
        .replace(/'/g, '&#39;');
    }

    async function pollSnapshot() {
      try {
        const res = await fetch('/api/v1/runtime/snapshot');
        if (!res.ok) return;
        const body = await res.json();
        const snap = body.data;
        if (!snap) return;

        const nextSequence = Number(snap.sequence || 0);
        const changed = nextSequence > 0 && nextSequence !== lastDisplaySequence;
        applyDisplaySnapshotMeta(snap);
        if (changed) {
          refreshDisplayRender();
        }
      } catch (_) {
        // network error during snapshot poll — ignore
      }
    }

    // ─── Button dispatch ──────────────────────────────────────────────────────
    async function sendButton(name) {
      const layout = currentLayout();
      const feedback = layoutFeedbackEls[layout] || layoutFeedbackEls[DEFAULT_LAYOUT] || feedbackPanel;
      feedback.textContent = 'Sending ' + name + '…';
      feedback.className = 'action-feedback info';
      try {
        const res = await fetch('/api/v1/actions/button', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name }),
        });
        const body = await res.json();
        if (body.success) {
          feedback.textContent = '✓ ' + name + ' sent';
          feedback.className = 'action-feedback ok';
        } else {
          feedback.textContent = '✗ ' + (body.error || 'send failed');
          feedback.className = 'action-feedback err';
        }
      } catch (err) {
        feedback.textContent = '✗ ' + err.message;
        feedback.className = 'action-feedback err';
      } finally {
        setTimeout(() => {
          feedback.textContent = '';
          feedback.className = 'action-feedback info';
        }, 4000);
      }
    }
    window.sendButton = sendButton;

    async function sendWake() {
      const layout = currentLayout();
      const feedback = layoutFeedbackEls[layout] || layoutFeedbackEls[DEFAULT_LAYOUT] || feedbackPanel;
      feedback.textContent = 'Sending wake…';
      feedback.className = 'action-feedback info';
      try {
        const res = await fetch('/api/v1/actions/wake', { method: 'POST' });
        const body = await res.json();
        if (body.success) {
          feedback.textContent = '✓ wake sent';
          feedback.className = 'action-feedback ok';
        } else {
          feedback.textContent = '✗ ' + (body.error || 'wake failed');
          feedback.className = 'action-feedback err';
        }
      } catch (err) {
        feedback.textContent = '✗ ' + err.message;
        feedback.className = 'action-feedback err';
      } finally {
        setTimeout(() => {
          feedback.textContent = '';
          feedback.className = 'action-feedback info';
        }, 4000);
      }
    }
    window.sendWake = sendWake;

    function fanPolicyFailureMessage(body) {
      const envelope = body || {};
      const nav = (envelope.data && envelope.data.navigation) || {};
      const parts = [];
      if (nav.lastError) parts.push(nav.lastError);
      else if (envelope.error) parts.push(envelope.error);
      else parts.push('fan-policy request failed');
      if (nav.recoveryInstructions) parts.push('Recovery: ' + nav.recoveryInstructions);
      return parts.join(' ');
    }

    async function setFanOverride(mode) {
      const layout = currentLayout();
      const feedback = layoutFeedbackEls[layout] || layoutFeedbackEls[DEFAULT_LAYOUT] || feedbackPanel;
      const payload = { mode };
      if (mode === 'contest') {
        const duration = document.getElementById('s-fan-boost-duration');
        if (duration && Number(duration.value) > 0) payload.durationMinutes = Number(duration.value);
      }
      feedback.textContent = 'Requesting ' + (mode === 'contest' ? 'Fan Boost' : mode === 'normal' ? 'Normal fans' : 'automatic fan control') + '…';
      feedback.className = 'action-feedback info';
      try {
        const res = await fetch('/api/v1/fan-policy/override', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
        const body = await res.json();
        if (!body.success) {
          if (body.data) {
            renderFanPolicyRuntime(body.data);
            renderOperatorFanPolicy(body.data);
          }
          throw new Error(fanPolicyFailureMessage(body));
        }
        feedback.textContent = '✓ Fan request accepted; waiting for verified RX navigation';
        feedback.className = 'action-feedback ok';
        if (body.data) {
          renderFanPolicyRuntime(body.data);
          renderOperatorFanPolicy(body.data);
        }
      } catch (err) {
        feedback.textContent = '✗ ' + err.message;
        feedback.className = 'action-feedback err';
      } finally {
        setTimeout(() => {
          feedback.textContent = '';
          feedback.className = 'action-feedback info';
        }, 6000);
      }
    }
    window.setFanOverride = setFanOverride;

    async function verifyFanMode() {
      const layout = currentLayout();
      const feedback = layoutFeedbackEls[layout] || layoutFeedbackEls[DEFAULT_LAYOUT] || feedbackPanel;
      feedback.textContent = 'Requesting fan-mode verification…';
      feedback.className = 'action-feedback info';
      try {
        const res = await fetch('/api/v1/fan-policy/verify', { method: 'POST' });
        const body = await res.json();
        if (!body.success) {
          if (body.data) {
            renderFanPolicyRuntime(body.data);
            renderOperatorFanPolicy(body.data);
          }
          throw new Error(fanPolicyFailureMessage(body));
        }
        feedback.textContent = '✓ Verification accepted; waiting for verified RX navigation';
        feedback.className = 'action-feedback ok';
        if (body.data) {
          renderFanPolicyRuntime(body.data);
          renderOperatorFanPolicy(body.data);
        }
      } catch (err) {
        feedback.textContent = '✗ ' + err.message;
        feedback.className = 'action-feedback err';
      } finally {
        setTimeout(() => {
          feedback.textContent = '';
          feedback.className = 'action-feedback info';
        }, 6000);
      }
    }
    window.verifyFanMode = verifyFanMode;

    // ─── Menu Debug & Reporting wizard ───────────────────────────────────────
    // The token is deliberately memory-only. Reloading the page cannot replay
    // an armed session, and the browser never derives permission from the DOM.
    const MENU_DEBUG_ACKNOWLEDGEMENT = 'I AM IN STANDBY AND WILL NOT TRANSMIT';
    const MENU_DEBUG_TERMINAL_STATES = new Set(['complete', 'aborted', 'failed', 'expired']);
    let menuDebugToken = '';
    let menuDebugSession = {};
    let menuDebugReport = null;
    let menuDebugPollTimer = null;
    let menuDebugPollInFlight = false;
    let menuDebugRequestActive = false;
    let menuDebugAnnouncementKey = '';
    let menuDebugReportLoadKey = '';
    let menuDebugReportLoadInFlight = '';
    let menuDebugUploadDisabledReason = '';

    function updateMenuDebugUploadControls() {
      const disabled = !!menuDebugUploadDisabledReason;
      const consent = document.getElementById('menu-debug-upload-consent');
      if (disabled) consent.checked = false;
      consent.disabled = disabled || !menuDebugReport || menuDebugReport.complete !== true;
      document.getElementById('menu-debug-upload-report').disabled = disabled || menuDebugRequestActive || !consent.checked || !menuDebugReport || menuDebugReport.complete !== true;
      const notice = document.getElementById('menu-debug-upload-disabled');
      notice.hidden = !disabled;
      setTextIfChanged(notice, menuDebugUploadDisabledReason);
    }

    function menuDebugHeaders(json) {
      const headers = {};
      if (json) headers['Content-Type'] = 'application/json';
      if (menuDebugToken) headers['X-Menu-Debug-Token'] = menuDebugToken;
      return headers;
    }

    function menuDebugState(data) {
      const d = data || {};
      return String(d.state || d.phase || d.status || 'ready-to-arm').toLowerCase();
    }

    function menuDebugRevision() {
      const revision = Number(menuDebugSession.revision);
      return Number.isFinite(revision) ? revision : null;
    }

    function menuDebugConfirmation() {
      const proposal = menuDebugSession.proposal || menuDebugSession.nextAction || {};
      return proposal.confirmation || menuDebugSession.confirmation || '';
    }

    function menuDebugError(body, fallback) {
      const d = (body && body.data) || {};
      return d.recoveryInstructions || d.reason || (body && body.error) || fallback;
    }

    function setMenuDebugBusy(active) {
      menuDebugRequestActive = active;
      document.querySelectorAll('#menu-debug-body button').forEach(button => {
        if (button.id === 'menu-debug-upload-report') {
          updateMenuDebugUploadControls();
          return;
        }
        if (button.id === 'menu-debug-advance') {
          button.disabled = active || !menuDebugConfirmation();
          return;
        }
        button.disabled = active;
      });
    }

    function renderMenuDebugPrerequisites(data) {
      const el = document.getElementById('menu-debug-prerequisites');
      const p = data.prerequisites || data.safetyPrerequisites || {};
      const rows = [
        ['STANDBY', p.standby],
        ['RX / not transmitting', p.rx],
        ['Recent protocol contact', p.recentContact],
        ['Checksum-valid STANDBY home display', p.standbyHome || p.validStandbyHome],
        ['Automatic fan policy disabled', p.automaticFanPolicyDisabled],
        ['Overtemperature standby disarmed', p.overtemperatureStandbyDisarmed],
        ['Actuation lease available', p.actuationLeaseAvailable],
      ];
      const known = rows.some(([, value]) => typeof value === 'boolean');
      if (!known) {
        setTextIfChanged(el, data.reason || 'Safety prerequisites have not been checked by the server.');
        return;
      }
      setTextIfChanged(el, rows.map(([label, value]) => (value ? 'PASS  ' : 'BLOCK ') + label).join('\n'));
    }

    function announceMenuDebug(key, message) {
      if (!key || key === menuDebugAnnouncementKey) return;
      menuDebugAnnouncementKey = key;
      setTextIfChanged(document.getElementById('menu-debug-announcer'), message);
    }

    function renderMenuDebugSession(data) {
      const envelope = data || {};
      menuDebugUploadDisabledReason = envelope.uploadDisabledReason || '';
      updateMenuDebugUploadControls();
      const session = envelope.session || envelope;
      menuDebugSession = {
        ...session,
        prerequisites: envelope.prerequisites || session.prerequisites,
        proposal: envelope.proposal || session.proposal,
        reportAvailable: envelope.reportAvailable ?? session.reportAvailable,
      };
      const state = menuDebugState(menuDebugSession);
      const active = !!menuDebugToken && !MENU_DEBUG_TERMINAL_STATES.has(state);
      const proposal = menuDebugSession.proposal || menuDebugSession.nextAction || {};
      const capability = menuDebugSession.capability || menuDebugSession.currentCapability || 'not selected';
      const step = menuDebugSession.stepNumber || menuDebugSession.step || '–';
      const total = menuDebugSession.totalSteps || '–';
      const original = menuDebugSession.originalValue || (proposal.originalValue) || 'not observed';
      const candidate = menuDebugSession.candidateValue || (proposal.candidateValue) || 'not proposed';
      const announcementSessionKey = menuDebugSession.id || menuDebugSession.expiresAt || 'current';

      document.getElementById('menu-debug-arm').hidden = active;
      document.getElementById('menu-debug-step').hidden = !active;
      setTextIfChanged(document.getElementById('menu-debug-step-title'),
        'Step ' + step + ' of ' + total + ' — ' + capability + ' — ' + state);
      setTextIfChanged(document.getElementById('menu-debug-step-detail'),
        (menuDebugSession.reason || menuDebugSession.instructions || 'Waiting for the server to propose the next bounded action.') +
        ' Original: ' + original + '. Candidate: ' + candidate + '.');
      setTextIfChanged(document.getElementById('menu-debug-proposal'), [
        'Exact next action: ' + (proposal.description || proposal.action || 'none'),
        ...(menuDebugSession.currentStep ? [
          'Current transaction: ' + menuDebugSession.currentStep.transaction,
          'Current command: ' + String(menuDebugSession.currentStep.action || '').toUpperCase() + ' — ' + menuDebugSession.currentStep.purpose,
          'Expected screen: ' + menuDebugSession.currentStep.expected,
          'Waiting for display evidence: ' + (menuDebugSession.waitingForEvidence ? 'yes' : 'no'),
        ] : []),
        'Required confirmation: ' + (menuDebugConfirmation() || 'none'),
        'Verified screen: ' + (menuDebugSession.lastVerifiedScreen || 'not reported'),
        'Action budget: ' + (menuDebugSession.actionsAttempted ?? '–') + ' / ' + (menuDebugSession.actionBudget ?? menuDebugSession.maxActions ?? '–'),
        'Expires: ' + (menuDebugSession.expiresAt || 'not armed'),
        ...(Array.isArray(menuDebugSession.planSummary) ? menuDebugSession.planSummary.map(step =>
          step.transaction + ' ' + step.number + ': ' + String(step.action || '').toUpperCase() +
          ' — ' + step.purpose + ' — expect ' + step.expected
        ) : []),
      ].join('\n'));
      document.getElementById('menu-debug-advance').disabled = menuDebugRequestActive || !menuDebugConfirmation();
      document.getElementById('menu-debug-advance-actions').hidden = !menuDebugConfirmation();
      document.getElementById('menu-debug-advance').textContent =
        menuDebugConfirmation() === 'begin-discovery' ? 'Start Guarded Test' : 'Start Automatic Transaction';

      const verificationPhase = String(menuDebugSession.verificationPhase || '').toLowerCase();
      const awaitingCandidateVerification = state === 'awaiting-apply-verification' ||
        (state.includes('candidate') && state.includes('verif')) || verificationPhase === 'candidate';
      const awaitingRestoredVerification = state === 'awaiting-restore-verification' ||
        (state.includes('restor') && state.includes('verif')) || verificationPhase === 'restored';
      document.getElementById('menu-debug-candidate-verification').hidden =
        !awaitingCandidateVerification;
      document.getElementById('menu-debug-restored-verification').hidden =
        !awaitingRestoredVerification;

      if (state === 'awaiting-physical-home') {
        announceMenuDebug(announcementSessionKey + ':physical-home', menuDebugSession.recoveryInstructions ||
          'Physical return home required. Press the physical DISPLAY key on the amplifier.');
      } else if (awaitingCandidateVerification) {
        announceMenuDebug(announcementSessionKey + ':candidate-verification', 'Menu Debug needs confirmation: did the temporary setting change work as described?');
      } else if (awaitingRestoredVerification) {
        announceMenuDebug(announcementSessionKey + ':restored-verification', 'Menu Debug needs confirmation: is the exact original setting restored?');
      } else if (MENU_DEBUG_TERMINAL_STATES.has(state)) {
        announceMenuDebug(announcementSessionKey + ':terminal-' + state, 'Menu Debug session ' + state + '. ' +
          (menuDebugSession.recoveryInstructions || menuDebugSession.reason || 'Review the report and recovery instructions.'));
      }

      renderMenuDebugPrerequisites(menuDebugSession);
      const recovery = document.getElementById('menu-debug-recovery');
      recovery.hidden = !MENU_DEBUG_TERMINAL_STATES.has(state) || (state === 'complete' && !menuDebugSession.recoveryInstructions);
      setTextIfChanged(recovery, menuDebugSession.recoveryInstructions ||
        'Abort sends no recovery commands. If the amplifier is not on its STANDBY home screen, use the physical panel to return there. OPERATE will not be restored automatically.');

      const reportAvailable = !!menuDebugSession.reportAvailable || state === 'complete';
      document.getElementById('menu-debug-report-section').hidden = !reportAvailable;
      const reportLoadKey = reportAvailable ? announcementSessionKey + ':' + state : '';
      if (reportAvailable && reportLoadKey !== menuDebugReportLoadKey && reportLoadKey !== menuDebugReportLoadInFlight) {
        loadMenuDebugReport(reportLoadKey);
      }
      updateMenuDebugPolling();
    }

    async function menuDebugRequest(path, options) {
      setMenuDebugBusy(true);
      try {
        const res = await fetch(path, options || { headers: menuDebugHeaders(false) });
        const body = await res.json();
        if (body && body.data && body.data.token) menuDebugToken = body.data.token;
        if (!res.ok || !body.success) {
          if (body.data) renderMenuDebugSession(body.data);
          throw new Error(menuDebugError(body, 'Menu Debug request failed'));
        }
        if (body.data) renderMenuDebugSession(body.data);
        return body;
      } finally {
        setMenuDebugBusy(false);
      }
    }

    async function loadMenuDebugSession() {
      if (!document.getElementById('menu-debug-body').classList.contains('open')) return;
      try {
        await menuDebugRequest('/api/v1/menu-debug/session', { headers: menuDebugHeaders(false) });
        setStatus('menu-debug-action-status', '', '');
      } catch (err) {
        setStatus('menu-debug-action-status', err.message, 'err');
      }
    }

    function updateMenuDebugPolling() {
      const bodyOpen = document.getElementById('menu-debug-body').classList.contains('open');
      const active = !!menuDebugToken && !MENU_DEBUG_TERMINAL_STATES.has(menuDebugState(menuDebugSession));
      const shouldPoll = bodyOpen && active && !document.hidden;
      if (shouldPoll && !menuDebugPollTimer && !menuDebugPollInFlight) {
        menuDebugPollTimer = setTimeout(async () => {
          menuDebugPollTimer = null;
          menuDebugPollInFlight = true;
          try {
            await loadMenuDebugSession();
          } finally {
            menuDebugPollInFlight = false;
            updateMenuDebugPolling();
          }
        }, 1000);
      } else if (!shouldPoll && menuDebugPollTimer) {
        clearTimeout(menuDebugPollTimer);
        menuDebugPollTimer = null;
      }
    }

    async function loadMenuDebugReport(reportLoadKey = '') {
      if (!menuDebugToken) return;
      menuDebugReportLoadInFlight = reportLoadKey;
      try {
        const res = await fetch('/api/v1/menu-debug/report', { headers: menuDebugHeaders(false) });
        const body = await res.json();
        if (!res.ok || !body.success) throw new Error(menuDebugError(body, 'Report unavailable'));
        menuDebugReport = body.data;
        menuDebugReportLoadKey = reportLoadKey;
        setTextIfChanged(document.getElementById('menu-debug-report-preview'), JSON.stringify(menuDebugReport, null, 2));
        const complete = menuDebugReport.complete === true;
        document.getElementById('menu-debug-report-label').textContent = complete
          ? 'Completed sanitized report — promotion evidence'
          : 'INCOMPLETE sanitized diagnostic report — not promotion evidence';
        updateMenuDebugUploadControls();
      } catch (err) {
        setStatus('menu-debug-report-status', err.message, 'err');
      } finally {
        if (menuDebugReportLoadInFlight === reportLoadKey) menuDebugReportLoadInFlight = '';
      }
    }

    document.getElementById('menu-debug-arm-session').addEventListener('click', async () => {
      const acknowledgement = document.getElementById('menu-debug-acknowledgement').value.trim();
      const firmwareVersion = document.getElementById('menu-debug-firmware').value.trim();
      if (acknowledgement !== MENU_DEBUG_ACKNOWLEDGEMENT) {
        setStatus('menu-debug-arm-status', 'Type the acknowledgement exactly as shown.', 'err');
        return;
      }
      setStatus('menu-debug-arm-status', 'Checking fresh STANDBY/RX and home-display evidence…');
      try {
        const body = await menuDebugRequest('/api/v1/menu-debug/session', {
          method: 'POST',
          headers: menuDebugHeaders(true),
          body: JSON.stringify({ acknowledgement, firmwareVersion, capabilities: ['fan'] }),
        });
        const clearedNormalOverride = !!(body.data && body.data.fanOverrideAutoCleared);
        setStatus('menu-debug-arm-status', clearedNormalOverride
          ? 'Session armed; the completed Normal fan override was cleared without touching the amplifier.'
          : 'Session armed; the guarded fan transaction is ready.', 'ok');
      } catch (err) {
        setStatus('menu-debug-arm-status', err.message, 'err');
      }
    });

    document.getElementById('menu-debug-advance').addEventListener('click', async () => {
      const revision = menuDebugRevision();
      const confirmation = menuDebugConfirmation();
      const confirmations = ['begin-discovery'];
      if (revision === null || !confirmations.includes(confirmation)) {
        setStatus('menu-debug-action-status', 'The server has not supplied a valid current proposal.', 'err');
        return;
      }
      setStatus('menu-debug-action-status', 'Starting guarded discovery and automatic apply…');
      try {
        await menuDebugRequest('/api/v1/menu-debug/session/advance', {
          method: 'POST',
          headers: menuDebugHeaders(true),
          body: JSON.stringify({ expectedRevision: revision, confirmation }),
        });
        setStatus('menu-debug-action-status', 'Guarded test running; each command waits for newer verified display evidence.', 'ok');
      } catch (err) {
        setStatus('menu-debug-action-status', err.message, 'err');
      }
    });

    document.querySelectorAll('[data-menu-debug-phase]').forEach(button => {
      button.addEventListener('click', async () => {
        const revision = menuDebugRevision();
        if (revision === null) return;
        const phase = button.dataset.menuDebugPhase;
        const verified = button.dataset.menuDebugVerified === 'true';
        const note = button.dataset.menuDebugNote || undefined;
        setStatus('menu-debug-action-status', verified ? 'Recording operator verification…' : 'Stopping safely and recording the failed verification…');
        try {
          await menuDebugRequest('/api/v1/menu-debug/session/verification', {
            method: 'POST',
            headers: menuDebugHeaders(true),
            body: JSON.stringify({ expectedRevision: revision, phase, verified, ...(note ? { note } : {}) }),
          });
          setStatus('menu-debug-action-status', verified ? 'Verification recorded.' : 'Verification recorded; no further commands will be sent.', verified ? 'ok' : 'err');
        } catch (err) {
          setStatus('menu-debug-action-status', err.message, 'err');
        }
      });
    });

    document.getElementById('menu-debug-abort').addEventListener('click', async () => {
      const revision = menuDebugRevision();
      if (revision === null) return;
      setStatus('menu-debug-action-status', 'Aborting without recovery commands…');
      try {
        await menuDebugRequest('/api/v1/menu-debug/session/abort', {
          method: 'POST',
          headers: menuDebugHeaders(true),
          body: JSON.stringify({ expectedRevision: revision }),
        });
        setStatus('menu-debug-action-status', 'Aborted. No recovery commands or OPERATE restoration were sent.', 'ok');
      } catch (err) {
        setStatus('menu-debug-action-status', err.message, 'err');
      }
    });

    document.getElementById('menu-debug-download-report').addEventListener('click', async () => {
      try {
        const res = await fetch('/api/v1/menu-debug/report.json', { headers: menuDebugHeaders(false) });
        if (!res.ok) throw new Error('Report download failed');
        const blob = await res.blob();
        const url = URL.createObjectURL(blob);
        const link = document.createElement('a');
        link.href = url;
        link.download = 'expert-amp-menu-report.json';
        link.click();
        setTimeout(() => URL.revokeObjectURL(url), 0);
      } catch (err) {
        setStatus('menu-debug-report-status', err.message, 'err');
      }
    });

    document.getElementById('menu-debug-upload-consent').addEventListener('change', () => {
      updateMenuDebugUploadControls();
    });

    document.getElementById('menu-debug-upload-report').addEventListener('click', async () => {
      if (menuDebugUploadDisabledReason || !document.getElementById('menu-debug-upload-consent').checked) return;
      const revision = menuDebugRevision();
      if (revision === null) return;
      setStatus('menu-debug-report-status', 'Uploading sanitized report…');
      try {
        await menuDebugRequest('/api/v1/menu-debug/report/upload', {
          method: 'POST',
          headers: menuDebugHeaders(true),
          body: JSON.stringify({ expectedRevision: revision, consent: true }),
        });
        setStatus('menu-debug-report-status', 'Sanitized report uploaded.', 'ok');
      } catch (err) {
        setStatus('menu-debug-report-status', err.message, 'err');
      }
    });

    // ─── Settings page ────────────────────────────────────────────────────────
    //
    // Sections:
    //   1. Display Preferences — browser-local only (layout, scale, LCD polarity)
    //   2. Connection Settings — server config (serial port, listen addr, polling)
    //   3. Safety Monitoring   — server config (thresholds and optional one-shot standby)
    //   4. Advanced Serial     — server config (baud, timeout, poll frame, DTR/RTS)
    //

    function setStatus(id, msg, cls) {
      const el = document.getElementById(id);
      if (!el) return;
      el.textContent = msg;
      el.className = 'settings-status' + (cls ? ' ' + cls : '');
      if (msg && cls !== 'err') {
        setTimeout(() => { el.textContent = ''; el.className = 'settings-status'; }, 4000);
      }
    }

    // Populate serial port picker from /api/v1/serial-ports
    async function loadSerialPorts() {
      const picker = document.getElementById('s-serial-port-picker');
      if (!picker) return;
      try {
        const res = await fetch('/api/v1/serial-ports');
        if (!res.ok) return;
        const body = await res.json();
        const ports = (body.data && body.data.ports) ? body.data.ports : [];
        // Clear existing options except the placeholder
        while (picker.options.length > 1) picker.remove(1);
        ports.forEach(p => {
          const opt = document.createElement('option');
          opt.value = p.name || p;
          opt.textContent = p.name || p;
          if (p.description) opt.textContent += ' — ' + p.description;
          picker.appendChild(opt);
        });
      } catch (_) {}
    }

    const serialPicker = document.getElementById('s-serial-port-picker');
    if (serialPicker) {
      serialPicker.addEventListener('change', (e) => {
        if (e.target.value) {
          document.getElementById('s-serial-port').value = e.target.value;
          e.target.value = '';
        }
      });
    }

    function derivePollingMode(s) {
      if (s.displayPollingEnabled && s.statusPollingEnabled && s.statusPollCommandEnabled) return 'both';
      if (s.displayPollingEnabled && !s.statusPollingEnabled) return 'display';
      if (!s.displayPollingEnabled && s.statusPollingEnabled && s.statusPollCommandEnabled) return 'status';
      return 'off';
    }

    function pollingLegacyFlags() {
      const mode = document.getElementById('s-polling-mode').value || 'both';
      return {
        display: mode === 'both' || mode === 'display',
        status:  mode === 'both' || mode === 'status',
        command: mode === 'both' || mode === 'status',
      };
    }

    function setHiddenBool(id, value) {
      const el = document.getElementById(id);
      if (el) el.value = value ? 'true' : 'false';
    }

    function populateSafetyMonitoringFields(settings) {
      const s = settings || {};
      document.getElementById('s-safety-monitoring-enabled').checked = !!s.safetyMonitoringEnabled;
      document.getElementById('s-overtemperature-standby-armed').checked = !!s.overtemperatureStandbyArmed;
      document.getElementById('s-amplifier-temperature-unit').value = s.amplifierTemperatureUnit || 'C';
      document.getElementById('s-temperature-warning').value = s.temperatureWarningC || '';
      document.getElementById('s-temperature-trip').value = s.temperatureTripC || '';
      document.getElementById('s-temperature-reset').value = s.temperatureResetC || '';
      document.getElementById('s-swr-warning').value = s.swrWarning || '';
      document.getElementById('s-swr-trip').value = s.swrTrip || '';
    }

    function populateFanPolicyFields(settings) {
      const s = settings || {};
      document.getElementById('s-automatic-fan-policy-enabled').checked = !!s.automaticFanPolicyEnabled;
      document.getElementById('s-verify-fan-mode-on-startup').checked = !!s.verifyFanModeOnStartup;
      document.getElementById('s-fan-high-temperature').value = s.fanHighTemperatureC || 50;
      document.getElementById('s-fan-normal-temperature').value = s.fanNormalTemperatureC || 42;
      document.getElementById('s-fan-boost-duration').value = String(s.fanBoostDurationMinutes || 0);
      document.getElementById('s-fan-policy-firmware').value = s.fanPolicyFirmwareVersion || '';
    }

    function populateMenuDebugSetting(settings) {
      document.getElementById('s-update-check-enabled').checked = !!settings && settings.updateCheckEnabled !== false;
      UpdateCheck.refresh(settings, !kiosk && !['classic', 'glance', 'strip'].includes(currentLayout()));
      const enabled = !!(settings && settings.menuDebugEnabled);
      document.getElementById('s-menu-report-uploads-enabled').checked = !!settings && settings.menuReportUploadsEnabled === true;
      if (settings && settings.menuReportUploadsEnabled === false) {
        menuDebugUploadDisabledReason = 'Diagnostic report uploads are disabled by the operator (menuReportUploadsEnabled=false). Local downloads remain available.';
      } else if (menuDebugUploadDisabledReason.includes('menuReportUploadsEnabled=false')) {
        menuDebugUploadDisabledReason = '';
      }
      updateMenuDebugUploadControls();
      document.getElementById('s-menu-debug-enabled').checked = enabled;
      const card = document.getElementById('menu-debug-card');
      card.hidden = !enabled;
      if (!enabled) {
        document.getElementById('menu-debug-body').classList.remove('open');
        const toggle = document.getElementById('menu-debug-toggle');
        toggle.setAttribute('aria-expanded', 'false');
        toggle.textContent = 'Show Menu Debug & Reporting';
        updateMenuDebugPolling();
      }
    }

    function dismissFanNotice() {
      const notice = document.getElementById('operator-fan-notice');
      if (notice) notice.hidden = true;
      dismissedFanNoticeKey = lastFanNoticeKey;
      if (fanNoticeTimer) {
        clearTimeout(fanNoticeTimer);
        fanNoticeTimer = null;
      }
    }
    window.dismissFanNotice = dismissFanNotice;

    function fanPolicyLabel(policy) {
      if (policy === 'high-cooling') return 'CONTEST fans';
      if (policy === 'normal') return 'Normal fans';
      return 'Fan mode unknown';
    }

    function renderOperatorFanPolicy(data) {
      latestFanPolicy = data || {};
      const d = latestFanPolicy;
      const mode = document.getElementById('op-fan-mode');
      if (mode) {
        const isHigh = d.currentPolicy === 'high-cooling';
        const stale = d.currentPolicyConfidence === 'persisted-stale';
        mode.hidden = !isHigh;
        mode.classList.toggle('stale', stale);
        mode.textContent = isHigh
          ? (stale ? 'CONTEST fans — last verified before restart' : 'CONTEST fans active')
          : '';
      }

      const key = d.currentPolicy === 'high-cooling' &&
        d.currentPolicyConfidence === 'verified-live' &&
        d.currentPolicyVerifiedAt
        ? d.currentPolicy + ':' + d.currentPolicyVerifiedAt
        : '';
      if (!key) {
        const notice = document.getElementById('operator-fan-notice');
        if (notice) notice.hidden = true;
        if (fanNoticeTimer) {
          clearTimeout(fanNoticeTimer);
          fanNoticeTimer = null;
        }
        return;
      }
      if (key === lastFanNoticeKey || key === dismissedFanNoticeKey) return;
      lastFanNoticeKey = key;
      const verifiedAt = Date.parse(d.currentPolicyVerifiedAt);
      const age = Number.isFinite(verifiedAt) ? Date.now() - verifiedAt : 0;
      const remaining = 180000 - Math.max(0, age);
      if (remaining <= 0) return;

      const notice = document.getElementById('operator-fan-notice');
      const text = document.getElementById('operator-fan-notice-text');
      if (!notice || !text) return;
      const temp = d.observations && typeof d.observations.maximumTemperatureC === 'number'
        ? d.observations.maximumTemperatureC.toFixed(0) + ' °C'
        : '';
      const manual = d.currentPolicySource === 'manual-override';
      setTextIfChanged(text, manual
        ? 'High-speed CONTEST fan mode enabled by manual override.'
        : 'High-speed CONTEST fan mode enabled' + (temp ? ' at ' + temp : '') + ' to improve cooling.');
      notice.hidden = false;
      if (fanNoticeTimer) clearTimeout(fanNoticeTimer);
      fanNoticeTimer = setTimeout(dismissFanNotice, remaining);
    }

    function renderFanPolicyRuntime(data) {
      const el = document.getElementById('fan-policy-runtime');
      if (!el) return;
      const d = data || {};
      const nav = d.navigation || {};
      const lines = [
        'State: ' + (d.state || 'unknown') + (d.reason ? ' — ' + d.reason : ''),
        'Desired / verified current: ' + (d.desiredPolicy || 'unknown') + ' / ' + (d.currentPolicy || 'unknown'),
        'Current confidence / source: ' + (d.currentPolicyConfidence || 'unknown') + ' / ' + (d.currentPolicySource || 'unknown'),
        'Current verified at: ' + (d.currentPolicyVerifiedAt || 'not verified'),
        'Manual override: ' + (d.manualOverride && d.manualOverride.active
          ? fanPolicyLabel(d.manualOverride.policy) +
            (d.manualOverride.until
              ? ' until ' + d.manualOverride.until
              : d.manualOverride.durationMinutes
                ? ' for ' + d.manualOverride.durationMinutes + ' minutes after verification'
                : ' until disabled')
          : 'automatic'),
        'Verification requested: ' + (d.verification && d.verification.requested ? 'yes — ' + (d.verification.reason || 'requested') : 'no'),
        'Blocked by: ' + ((d.blockedBy || []).join(', ') || 'none'),
        'Cooldown until: ' + (d.cooldownUntil || 'not active'),
        'Navigation: ' + (nav.state || 'idle') + (nav.lastError ? ' — ' + nav.lastError : ''),
        'Operating state changed / restore pending: ' + (nav.changedOperatingState ? 'yes' : 'no') + ' / ' + (nav.restoreOperatePending ? 'yes' : 'no'),
        'TX pause: ' + (nav.paused ? 'active — ' + (nav.pauseReason || 'waiting for fresh RX evidence') : 'not active'),
        'Recovery: ' + (nav.recoveryState || 'not-needed') + (nav.recoveryInstructions ? ' — ' + nav.recoveryInstructions : ''),
      ];
      setTextIfChanged(el, lines.join('\n'));
    }

    async function loadFanPolicyStatus() {
      try {
        const res = await fetch('/api/v1/fan-policy');
        const body = await res.json();
        if (!body.success) throw new Error(body.error || 'fan-policy status unavailable');
        const renderJSON = JSON.stringify(body.data || {});
        if (renderJSON !== lastFanPolicyRenderJSON) {
          lastFanPolicyRenderJSON = renderJSON;
          renderFanPolicyRuntime(body.data);
          renderOperatorFanPolicy(body.data);
        }
      } catch (err) {
        lastFanPolicyRenderJSON = '';
        renderFanPolicyRuntime({ state: 'unavailable', reason: err.message });
      }
    }

    function fanPolicyPollingRelevant() {
      const settingsVisible = document.getElementById('view-settings').classList.contains('active');
      const operatorVisible = document.getElementById('view-watch').classList.contains('active') && currentLayout() === 'operator';
      return !document.hidden && (settingsVisible || operatorVisible);
    }

    function updateFanPolicyPolling() {
      const shouldPoll = fanPolicyPollingRelevant();
      if (shouldPoll && !fanPolicyPollTimer && !fanPolicyPollInFlight) {
        fanPolicyPollTimer = setTimeout(async () => {
          fanPolicyPollTimer = null;
          fanPolicyPollInFlight = true;
          try {
            await loadFanPolicyStatus();
          } finally {
            fanPolicyPollInFlight = false;
            updateFanPolicyPolling();
          }
        }, 1000);
      } else if (!shouldPoll && fanPolicyPollTimer) {
        clearTimeout(fanPolicyPollTimer);
        fanPolicyPollTimer = null;
      }
    }

    document.addEventListener('visibilitychange', () => {
      updateMenuDebugPolling();
      updateFanPolicyPolling();
    });

    function numberOrZero(id) {
      const value = document.getElementById(id).value.trim();
      return value === '' ? 0 : Number(value);
    }

    // Load settings from server and populate all settings fields
    async function loadSettingsPage() {
      try {
        const res = await fetch('/api/v1/settings');
        const payload = await res.json();
        const snap = payload.data;
        if (!snap) return;
        const s = snap.settings;

        // Connection fields
        document.getElementById('s-serial-port').value    = s.serialPort    || '';
        document.getElementById('s-listen-address').value = s.listenAddress || '';
        document.getElementById('s-polling-mode').value = s.pollingMode || derivePollingMode(s);
        document.getElementById('s-poll-interval').value  = s.pollIntervalMs || 125;
        setHiddenBool('s-display-polling', !!s.displayPollingEnabled);
        setHiddenBool('s-status-polling', !!s.statusPollingEnabled);
        displayPollingEnabled = !!s.displayPollingEnabled;
        populateStationLabelFields(s);
        applyStationLabels(s);
        if (panelModelLabel) panelModelLabel.textContent = panelModelDisplay(latestStatus);
        renderOperatorStatus(latestStatus);

        // Advanced serial fields
        document.getElementById('s-baud').value                = s.serialBaudRate      || 115200;
        document.getElementById('s-read-timeout').value        = s.serialReadTimeoutMs || 250;
        setHiddenBool('s-status-poll-command-enabled', !!s.statusPollCommandEnabled);
        document.getElementById('s-status-poll-interval').value = s.statusPollIntervalMs || s.pollIntervalMs || 125;
        document.getElementById('s-assert-dtr').checked = !!s.serialAssertDTR;
        document.getElementById('s-assert-rts').checked = !!s.serialAssertRTS;
        populateSafetyMonitoringFields(s);
        populateFanPolicyFields(s);
        populateMenuDebugSetting(s);

        // First-run banner in Watch tab
        setupCard.classList.toggle('hidden', !snap.needsSetup);

      } catch (err) {
        setStatus('connection-status', 'Failed to load: ' + err.message, 'err');
      }

      // Also populate display prefs from localStorage
      document.getElementById('s-night').checked = localStorage.getItem(NIGHT_KEY) === 'true';
      const sLayout   = document.getElementById('s-layout');
      const sScale    = document.getElementById('s-scale');
      const sPolarity = document.getElementById('s-lcd-polarity');
      if (sLayout)   sLayout.value   = currentLayout();
      if (sScale)    sScale.value    = currentScale();
      if (sPolarity) sPolarity.value = currentPolarity();

      // Refresh serial port picker
      loadSerialPorts();
      loadFanPolicyStatus();
    }

    // Save display preferences (browser-local)
    document.getElementById('save-display-prefs').addEventListener('click', () => {
      const layout   = document.getElementById('s-layout').value;
      const scale    = document.getElementById('s-scale').value;
      const polarity = document.getElementById('s-lcd-polarity').value;

      localStorage.setItem(LAYOUT_KEY,   layout);
      localStorage.setItem(SCALE_KEY,    scale);
      localStorage.setItem(POLARITY_KEY, polarity);

      localStorage.setItem(NIGHT_KEY, document.getElementById('s-night').checked ? 'true' : 'false');
      applyNight();
      applyLayout(currentLayout());
      applyPolarity(polarity);

      setStatus('display-prefs-status', 'Saved', 'ok');
    });

    // Save connection settings (server config)
    document.getElementById('save-connection').addEventListener('click', async () => {
      setStatus('connection-status', 'Saving…');
      const payload = {
        serialPort:            document.getElementById('s-serial-port').value.trim(),
        listenAddress:         document.getElementById('s-listen-address').value.trim(),
        pollingMode:           document.getElementById('s-polling-mode').value || 'both',
        pollIntervalMs:        Number(document.getElementById('s-poll-interval').value || '125'),
        displayPollingEnabled: pollingLegacyFlags().display,
        statusPollingEnabled:  pollingLegacyFlags().status,
        ...labelsFromSettingsForm(),
      };
      try {
        const res  = await fetch('/api/v1/settings', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
        const body = await res.json();
        if (!body.success) {
          setStatus('connection-status', body.error || 'Save failed', 'err');
          return;
        }
        setStatus('connection-status', body.message || 'Saved', 'ok');
        if (body.data) {
          setupCard.classList.toggle('hidden', !body.data.needsSetup);
          displayPollingEnabled = !!(body.data.settings && body.data.settings.displayPollingEnabled);
          applySettingsFromResponse(body.data);
        }
      } catch (err) {
        setStatus('connection-status', err.message, 'err');
      }
    });

    document.getElementById('restart-server').addEventListener('click', async () => {
      setStatus('connection-status', 'Requesting restart…');
      try {
        const res = await fetch('/api/v1/runtime/restart', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
        });
        const body = await res.json();
        if (!body.success) {
          setStatus('connection-status', body.error || 'Restart failed', 'err');
          return;
        }
        setStatus('connection-status', body.message || 'Restart requested', 'ok');
      } catch (err) {
        setStatus('connection-status', err.message, 'err');
      }
    });

    document.getElementById('save-safety-monitoring').addEventListener('click', async () => {
      setStatus('safety-monitoring-status', 'Saving…');
      const payload = {
        safetyMonitoringEnabled: document.getElementById('s-safety-monitoring-enabled').checked,
        overtemperatureStandbyArmed: document.getElementById('s-overtemperature-standby-armed').checked,
        amplifierTemperatureUnit: document.getElementById('s-amplifier-temperature-unit').value,
        temperatureWarningC: numberOrZero('s-temperature-warning'),
        temperatureTripC: numberOrZero('s-temperature-trip'),
        temperatureResetC: numberOrZero('s-temperature-reset'),
        swrWarning: numberOrZero('s-swr-warning'),
        swrTrip: numberOrZero('s-swr-trip'),
      };
      try {
        const res = await fetch('/api/v1/settings', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
        const body = await res.json();
        if (!body.success) {
          setStatus('safety-monitoring-status', body.error || 'Save failed', 'err');
          return;
        }
        setStatus('safety-monitoring-status', payload.overtemperatureStandbyArmed ? 'Saved; overtemperature standby armed' : 'Saved; monitoring is observational', 'ok');
        if (body.data) applySettingsFromResponse(body.data);
      } catch (err) {
        setStatus('safety-monitoring-status', err.message, 'err');
      }
    });

    document.getElementById('save-fan-policy').addEventListener('click', async () => {
      setStatus('fan-policy-status', 'Saving…');
      const payload = {
        automaticFanPolicyEnabled: document.getElementById('s-automatic-fan-policy-enabled').checked,
        verifyFanModeOnStartup: document.getElementById('s-verify-fan-mode-on-startup').checked,
        fanHighTemperatureC: numberOrZero('s-fan-high-temperature'),
        fanNormalTemperatureC: numberOrZero('s-fan-normal-temperature'),
        fanBoostDurationMinutes: Number(document.getElementById('s-fan-boost-duration').value || 0),
        fanPolicyFirmwareVersion: document.getElementById('s-fan-policy-firmware').value.trim(),
      };
      try {
        const res = await fetch('/api/v1/settings', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
        const body = await res.json();
        if (!body.success) {
          setStatus('fan-policy-status', body.error || 'Save failed', 'err');
          return;
        }
        setStatus('fan-policy-status', payload.automaticFanPolicyEnabled ? 'Saved; automatic fan policy enabled with model, firmware, topology, and STANDBY gates' : 'Saved; automatic fan policy disabled', 'ok');
        if (body.data) applySettingsFromResponse(body.data);
        loadFanPolicyStatus();
      } catch (err) {
        setStatus('fan-policy-status', err.message, 'err');
      }
    });

    document.getElementById('recover-fan-policy').addEventListener('click', async () => {
      if (!window.confirm('Clear the failed fan transaction only after stopping TX, putting the amplifier in STANDBY, returning to its home screen, and disabling automatic fan policy. Continue?')) return;
      setStatus('fan-policy-status', 'Checking fresh STANDBY/RX home evidence…');
      try {
        const res = await fetch('/api/v1/fan-policy/recover', { method: 'POST' });
        const body = await res.json();
        if (!body.success) {
          if (body.data) renderFanPolicyRuntime(body.data);
          setStatus('fan-policy-status', fanPolicyFailureMessage(body), 'err');
          return;
        }
        setStatus('fan-policy-status', 'Failed transaction cleared; manual override removed and OPERATE unchanged', 'ok');
        if (body.data) {
          renderFanPolicyRuntime(body.data);
          renderOperatorFanPolicy(body.data);
        }
      } catch (err) {
        setStatus('fan-policy-status', err.message, 'err');
      }
    });

    // Save advanced serial settings (server config)
    document.getElementById('save-advanced').addEventListener('click', async () => {
      const menuDebugEnabled = document.getElementById('s-menu-debug-enabled').checked;
      const menuDebugActive = !!menuDebugToken && !MENU_DEBUG_TERMINAL_STATES.has(menuDebugState(menuDebugSession));
      if (!menuDebugEnabled && menuDebugActive) {
        setStatus('advanced-status', 'Abort or complete the active Menu Debug session before disabling the wizard.', 'err');
        return;
      }
      setStatus('advanced-status', 'Saving…');
      // Read all current connection fields too so we do a complete merge
      const payload = {
        serialPort:            document.getElementById('s-serial-port').value.trim(),
        listenAddress:         document.getElementById('s-listen-address').value.trim(),
        pollingMode:           document.getElementById('s-polling-mode').value || 'both',
        pollIntervalMs:        Number(document.getElementById('s-poll-interval').value || '125'),
        displayPollingEnabled: pollingLegacyFlags().display,
        statusPollingEnabled:  pollingLegacyFlags().status,
        serialBaudRate:        Number(document.getElementById('s-baud').value || '115200'),
        serialReadTimeoutMs:   Number(document.getElementById('s-read-timeout').value || '250'),
        statusPollCommandEnabled:  pollingLegacyFlags().command,
        statusPollIntervalMs:      Number(document.getElementById('s-poll-interval').value || '125'),
        serialAssertDTR:       document.getElementById('s-assert-dtr').checked,
        serialAssertRTS:       document.getElementById('s-assert-rts').checked,
        menuDebugEnabled,
        menuReportUploadsEnabled: document.getElementById('s-menu-report-uploads-enabled').checked,
        updateCheckEnabled: document.getElementById('s-update-check-enabled').checked,
        ...labelsFromSettingsForm(),
      };
      try {
        const res = await fetch('/api/v1/settings', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
        const body = await res.json();
        if (!body.success) {
          setStatus('advanced-status', body.error || 'Save failed', 'err');
          return;
        }
        setStatus('advanced-status', body.message || 'Saved', 'ok');
        if (body.data) {
          displayPollingEnabled = !!(body.data.settings && body.data.settings.displayPollingEnabled);
          applySettingsFromResponse(body.data);
        }
      } catch (err) {
        setStatus('advanced-status', err.message, 'err');
      }
    });

    async function pollStatus() {
      try {
        const res = await fetch('/api/v1/status');
        if (!res.ok) return;
        const body = await res.json();
        if (body && body.data) {
          updateStatusIndicators(body.data);
        }
      } catch (_) {
        // network error during status poll, keep last indicators
      }
    }

    function scheduleStatusSocketRetry(delayMs) {
      if (statusSocketRetryTimer) return;
      statusSocketRetryTimer = setTimeout(() => {
        statusSocketRetryTimer = null;
        connectStatusWebsocket();
      }, delayMs);
    }

    function scheduleDisplaySocketRetry(delayMs) {
      if (displaySocketRetryTimer) return;
      displaySocketRetryTimer = setTimeout(() => {
        displaySocketRetryTimer = null;
        connectDisplayWebsocket();
      }, delayMs);
    }

    function connectStatusWebsocket() {
      if (statusSocket && (statusSocket.readyState === WebSocket.OPEN || statusSocket.readyState === WebSocket.CONNECTING)) {
        return;
      }

      const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = `${protocol}//${window.location.host}/api/v1/status/ws`;

      try {
        const ws = new WebSocket(url);
        statusSocket = ws;

        ws.onmessage = (event) => {
          try {
            const status = JSON.parse(event.data);
            updateStatusIndicators(status);
          } catch (_) {
            // ignore malformed payloads, fallback polling still exists
          }
        };

        ws.onopen = () => {
          pollStatus();
        };

        ws.onerror = () => {
          pollStatus();
        };

        ws.onclose = () => {
          if (statusSocket === ws) {
            statusSocket = null;
          }
          pollStatus();
          scheduleStatusSocketRetry(3000);
        };
      } catch (_) {
        pollStatus();
        scheduleStatusSocketRetry(3000);
      }
    }

    function connectDisplayWebsocket() {
      if (displaySocket && (displaySocket.readyState === WebSocket.OPEN || displaySocket.readyState === WebSocket.CONNECTING)) {
        return;
      }

      const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = `${protocol}//${window.location.host}/api/v1/display/ws`;

      try {
        const ws = new WebSocket(url);
        displaySocket = ws;

        ws.onmessage = (event) => {
          try {
            const refresh = JSON.parse(event.data);
            handleDisplayRefreshEvent(refresh);
          } catch (_) {
            // ignore malformed payloads, snapshot fallback still exists
          }
        };

        ws.onopen = () => {
          pollSnapshot();
        };

        ws.onerror = () => {
          pollSnapshot();
        };

        ws.onclose = () => {
          if (displaySocket === ws) {
            displaySocket = null;
          }
          pollSnapshot();
          scheduleDisplaySocketRetry(3000);
        };
      } catch (_) {
        pollSnapshot();
        scheduleDisplaySocketRetry(3000);
      }
    }

    // ─── Display refresh ──────────────────────────────────────────────────────
    // Preferred path: display websocket emits when the authoritative runtime
    // snapshot advances. Fallback path: poll the snapshot and refresh only when
    // the sequence changes.
    setInterval(() => {
      if (displayPollingEnabled && (!displaySocket || displaySocket.readyState !== WebSocket.OPEN)) {
        pollSnapshot();
      }
    }, 2000);

    // Changed-only streams can be quiet on a healthy amp; display-only views also probe contact.
    setInterval(() => {
      const displayOnly = ['classic', 'glance', 'strip'].includes(currentLayout());
      const needsContactCheck = displayOnly && performance.now() - lastStatusReceivedAt >= 2000;
      if (!statusSocket || statusSocket.readyState !== WebSocket.OPEN || needsContactCheck) {
        pollStatus();
      }
    }, 2000);

    // ─── Initial load ─────────────────────────────────────────────────────────
    // Load settings to check first-run state and populate watch badge
    (async () => {
      try {
        const res     = await fetch('/api/v1/settings');
        const payload = await res.json();
        const snap    = payload.data;
        if (!snap) return;
        setupCard.classList.toggle('hidden', !snap.needsSetup);
        if (snap.settings) {
          UpdateCheck.refresh(snap.settings, !kiosk && !['classic', 'glance', 'strip'].includes(currentLayout()));
          displayPollingEnabled = !!snap.settings.displayPollingEnabled;
          applyStationLabels(snap.settings);
          if (panelModelLabel) panelModelLabel.textContent = panelModelDisplay(latestStatus);
          renderOperatorStatus(latestStatus);
        }
        // Apply persisted layout in case it changed since page load
        applyLayout(currentLayout());
        if (displayPollingEnabled) {
          refreshDisplayRender(true);
          pollSnapshot();
        }
      } catch (_) {
        setupCard.classList.remove('hidden');
      }
    })();
    resetStatusIndicators();
    pollStatus();
    connectStatusWebsocket();
    connectDisplayWebsocket();
