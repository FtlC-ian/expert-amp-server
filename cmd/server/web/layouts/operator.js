    function applyOperatorDisplayVisibility(showDisplay) {
      const card = document.getElementById('operator-display-card');
      const menuToggleLabel = document.querySelector('label[for="operator-show-menu-controls"]');
      const toggle = document.getElementById('operator-show-display');
      if (card) card.classList.toggle('display-hidden', !showDisplay);
      if (menuToggleLabel) menuToggleLabel.classList.toggle('display-hidden', !showDisplay);
      applyOperatorMenuControlsVisibility(showDisplay && currentOperatorShowMenuControls());
      if (toggle) toggle.checked = !!showDisplay;
    }

    function applyOperatorHelpMode(helpMode) {
      const layout = document.getElementById('operator-layout');
      const toggle = document.getElementById('operator-help-mode');
      if (layout) layout.classList.toggle('operator-help-mode', !!helpMode);
      if (toggle) toggle.checked = !!helpMode;
    }

    function applyOperatorMenuControlsVisibility(showMenuControls) {
      const tier = document.getElementById('operator-nav-tier');
      const displayTier = document.getElementById('operator-display-tier');
      const toggle = document.getElementById('operator-show-menu-controls');
      if (tier) {
        tier.classList.toggle('display-hidden', !showMenuControls);
        tier.hidden = !showMenuControls;
        tier.setAttribute('aria-hidden', showMenuControls ? 'false' : 'true');
      }
      if (displayTier) {
        displayTier.classList.toggle('menu-hidden', !showMenuControls);
      }
      if (toggle) toggle.checked = !!showMenuControls;
    }

    function nextOperatorFaultPreview(state) {
      if (state === 'warning') return 'alarm';
      if (state === 'alarm') return 'off';
      return 'warning';
    }

    function previewOperatorStatus(status) {
      const state = currentOperatorFaultPreview();
      if (state === 'warning') {
        return Object.assign({}, status || {}, {
          warningsText: ['No valid band'],
          warnings: ['B'],
          activeAlarms: [],
          alarmsText: [],
        });
      }
      if (state === 'alarm') {
        return Object.assign({}, status || {}, {
          warningsText: ['Amplifier alarm active'],
          warnings: ['M'],
          alarmsText: ['Amplifier protection'],
          activeAlarms: ['A'],
        });
      }
      return status;
    }

    function updateOperatorFaultPreviewToggle() {
      const btn = document.getElementById('operator-fault-preview-toggle');
      if (!btn) return;
      const state = currentOperatorFaultPreview();
      btn.textContent = state === 'warning' ? 'Preview alarm' : state === 'alarm' ? 'Preview off' : 'Preview warnings';
    }

    function renderOperatorLane(rootId, listId, stateId, items, label) {
      const root = document.getElementById(rootId);
      const list = document.getElementById(listId);
      const state = document.getElementById(stateId);
      if (!root || !list || !state) return false;
      const values = Array.isArray(items) ? items.filter(Boolean) : [];
      const active = values.length > 0;
      root.classList.toggle('display-hidden', !active);
      root.hidden = !active;
      root.setAttribute('aria-hidden', active ? 'false' : 'true');
      setTextIfChanged(state, label);
      if (!active) {
        setHTMLIfChanged(list, '');
        return false;
      }
      setHTMLIfChanged(list, values.map(item => `<li>${escapeHtml(item)}</li>`).join(''));
      return true;
    }

    function renderOperatorStatus(status) {
      const data = previewOperatorStatus(status) || {};
      const cfg = Dashboard.modelConfig(data.modelName);
      const opState = typeof data.operatingState === 'string' && data.operatingState
        ? data.operatingState
        : (typeof data.mode === 'string' ? data.mode : null);
      const opStateLower = typeof opState === 'string' ? opState.toLowerCase() : '';
      const isOperate = opStateLower.includes('operat');
      const hasTx = typeof data.tx === 'boolean';
      const isTx = data.tx === true;
      const txState = hasTx ? (isTx ? 'TX active' : 'RX / standby') : null;
      const band = data.bandText || data.band;
      const powerWatts = typeof data.powerWatts === 'number' ? data.powerWatts.toFixed(1) + ' W' : null;
      const swrText = typeof data.swr === 'number' ? data.swr.toFixed(2) : data.swrDisplay;
      const atuSwrText = typeof data.antennaSwr === 'number' ? data.antennaSwr.toFixed(2) : data.antennaSwrDisplay;
      const paVoltsText = typeof data.paSupplyVoltage === 'number' ? data.paSupplyVoltage.toFixed(1) + ' V' : data.paSupplyVoltageDisplay;
      const paCurrentText = typeof data.paCurrent === 'number' ? data.paCurrent.toFixed(1) + ' A' : data.paCurrentDisplay;
      const lowerTempText = typeof data.temperatureLowerC === 'number' ? data.temperatureLowerC.toFixed(0) + ' °C' : data.temperatureLowerDisplay;
      const combinerTempText = typeof data.temperatureCombinerC === 'number' ? data.temperatureCombinerC.toFixed(0) + ' °C' : data.temperatureCombinerDisplay;
      const antennaRaw = typeof data.antenna === 'string' ? data.antenna.trim() : '';
      const antennaText = labelFor('antennaLabels', antennaRaw, 'ANT');
      const inputText = labelFor('inputLabels', data.input, 'Input');
      const outputLevel = typeof data.outputLevel === 'string' ? data.outputLevel.trim().toUpperCase() : '';
      const powerText = outputLevel || '–';
      const atuStatus = typeof data.atuStatusCode === 'string' ? data.atuStatusCode.trim() : '';
      const atuBypass = /b$/i.test(antennaRaw) || atuStatus.toLowerCase() === 'b';
      const antennaMeta = [];
      if (atuBypass) antennaMeta.push('ATU Off');
      else if (atuStatus) antennaMeta.push('ATU ' + atuStatus.toUpperCase());
      else if (atuSwrText) antennaMeta.push('ATU SWR ' + atuSwrText);
      if (data.antennaBank) antennaMeta.push('BANK ' + data.antennaBank);
      const operateDisplay = isOperate ? 'Operate' : 'Standby';
      const operateButtonText = operateDisplay;
      const antennaButtonText = antennaText;
      const inputButtonText = inputText;
      const powerButtonText = powerText;

      const mainTempText = data.temperatureDisplay || (typeof data.temperatureC === 'number' ? data.temperatureC.toFixed(0) + ' °C' : null);
      setTelemValue('op-temp-main', mainTempText);
      setTelemValue('op-band', band ? 'Band ' + band : null);
      setTelemValue('op-power-out', powerWatts || data.outputLevel);
      setTelemValue('op-swr', swrText);
      setTelemValue('op-atu-swr', atuSwrText);
      setTelemValue('op-volts', paVoltsText);
      setTelemValue('op-amps', paCurrentText);
      setTelemValue('op-temp-lower', data.temperatureLowerDisplay || lowerTempText || data.temperatureDisplay);
      setTelemValue('op-temp-combiner', data.temperatureCombinerDisplay || combinerTempText || data.temperatureDisplay);
      setTelemValue('op-tx', txState || opState ? (txState || opState) : 'Receive / transmit state unavailable');

      const bank = document.getElementById('op-antenna-bank');
      if (bank) {
        setTextIfChanged(bank, antennaMeta.length ? antennaMeta.join(' • ') : 'ATU unknown');
      }
      const powerNote = document.getElementById('op-power-note');
      setTextIfChanged(powerNote, powerWatts || 'Output reference unavailable');
      const operateState = document.getElementById('op-operate-state');
      setTextIfChanged(operateState, operateDisplay);
      const operateButton = document.getElementById('op-operate-button');
      if (operateButton) {
        operateButton.classList.toggle('operator-operate-active', isOperate && !isTx);
        operateButton.classList.toggle('operator-operate-standby', !isOperate && !isTx);
        operateButton.classList.toggle('operator-operate-tx-live', isOperate && isTx);
        operateButton.classList.toggle('operator-operate-tx-standby', !isOperate && isTx);
      }
      const operateActionLabel = document.getElementById('op-operate-action');
      setTextIfChanged(operateActionLabel, operateButtonText);
      const tuneState = document.getElementById('op-tune-state');
      setTextIfChanged(tuneState, atuSwrText ? 'ATU SWR ' + atuSwrText : (swrText ? 'SWR ' + swrText : 'Ready'));
      const powerState = document.getElementById('op-power-state');
      setTextIfChanged(powerState, powerText);
      const powerActionLabel = document.getElementById('op-power-action');
      setTextIfChanged(powerActionLabel, powerButtonText);
      const antennaState = document.getElementById('op-antenna-state');
      setTextIfChanged(antennaState, antennaText);
      const antennaActionLabel = document.getElementById('op-antenna-action');
      setTextIfChanged(antennaActionLabel, antennaButtonText);
      const inputState = document.getElementById('op-input-state');
      setTextIfChanged(inputState, inputText);
      const inputActionLabel = document.getElementById('op-input-action');
      setTextIfChanged(inputActionLabel, inputButtonText);
      const statusSummary = document.getElementById('op-status-summary');
      if (statusSummary) {
        const parts = [
          operateDisplay,
          txState || null,
          band ? 'Band ' + band : null,
          antennaMeta[0] || null,
          data.recentContact === true ? 'Link recent' : (data.lastContactAt ? 'Link stale' : null),
        ].filter(Boolean);
        setTextIfChanged(statusSummary, parts.length ? parts.join(' • ') : 'Waiting for status telemetry.');
      }

      const powerFill = document.getElementById('op-power-fill');
      if (powerFill) {
        const watts = typeof data.powerWatts === 'number' && Number.isFinite(data.powerWatts) ? data.powerWatts : 0;
        const pct = Math.max(6, Math.min(100, (watts / cfg.powerMax) * 100));
        powerFill.style.setProperty('--meter-fill', pct.toFixed(0) + '%');
      }
      const swrFill = document.getElementById('op-swr-fill');
      if (swrFill) {
        const swr = typeof data.swr === 'number' && Number.isFinite(data.swr) ? data.swr : 1;
        const pct = Math.max(8, Math.min(100, ((swr - 1) / (cfg.swrMax - 1)) * 100));
        swrFill.style.setProperty('--meter-fill', pct.toFixed(0) + '%');
      }
      const voltsFill = document.getElementById('op-volts-fill');
      if (voltsFill) {
        const volts = typeof data.paSupplyVoltage === 'number' && Number.isFinite(data.paSupplyVoltage) ? data.paSupplyVoltage : 0;
        const pct = Math.max(8, Math.min(100, ((volts - cfg.voltageMin) / (cfg.voltageMax - cfg.voltageMin)) * 100));
        voltsFill.style.setProperty('--meter-fill', pct.toFixed(0) + '%');
      }
      const ampsFill = document.getElementById('op-amps-fill');
      if (ampsFill) {
        const amps = typeof data.paCurrent === 'number' && Number.isFinite(data.paCurrent) ? data.paCurrent : 0;
        const pct = Math.max(8, Math.min(100, (amps / cfg.currentMax) * 100));
        ampsFill.style.setProperty('--meter-fill', pct.toFixed(0) + '%');
      }
      const mainTempFill = document.getElementById('op-temp-main-fill');
      if (mainTempFill) {
        const temp = typeof data.temperatureC === 'number' && Number.isFinite(data.temperatureC) ? data.temperatureC : 0;
        const pct = Math.max(8, Math.min(100, (temp / cfg.tempMax) * 100));
        mainTempFill.style.setProperty('--meter-fill', pct.toFixed(0) + '%');
      }
      const lowerTempFill = document.getElementById('op-temp-lower-fill');
      if (lowerTempFill) {
        const temp = typeof data.temperatureLowerC === 'number' && Number.isFinite(data.temperatureLowerC) ? data.temperatureLowerC : 0;
        const pct = Math.max(8, Math.min(100, (temp / cfg.tempMax) * 100));
        lowerTempFill.style.setProperty('--meter-fill', pct.toFixed(0) + '%');
      }
      const combinerTempFill = document.getElementById('op-temp-combiner-fill');
      if (combinerTempFill) {
        const temp = typeof data.temperatureCombinerC === 'number' && Number.isFinite(data.temperatureCombinerC) ? data.temperatureCombinerC : 0;
        const pct = Math.max(8, Math.min(100, (temp / cfg.tempMax) * 100));
        combinerTempFill.style.setProperty('--meter-fill', pct.toFixed(0) + '%');
      }

      const hasWarning = renderOperatorLane(
        'op-warning-lane',
        'op-warning-list',
        'op-warning-state',
        Array.isArray(data.warningsText) && data.warningsText.length ? data.warningsText : data.warnings,
        'Warning'
      );
      const hasAlarm = renderOperatorLane(
        'op-alarm-lane',
        'op-alarm-list',
        'op-alarm-state',
        Array.isArray(data.alarmsText) && data.alarmsText.length ? data.alarmsText : data.activeAlarms,
        'Alarm'
      );
      const faultRegion = document.getElementById('operator-fault-region');
      if (faultRegion) {
        const active = hasWarning || hasAlarm;
        faultRegion.classList.toggle('display-hidden', !active);
        faultRegion.hidden = !active;
        faultRegion.setAttribute('aria-hidden', active ? 'false' : 'true');
      }
    }
