const Dashboard = (() => {
  const defaults = Object.freeze({
    powerMax:1500, powerWarn:600, powerAlarm:1200, powerTicks:[0,300,600,900,1200,1500],
    swrMax:3, swrWarn:1.5, swrAlarm:2, swrTicks:[1,1.5,2,2.5,3],
    currentMax:60, currentWarn:20, currentAlarm:35, currentTicks:[0,10,20,35,45,60],
    voltageMin:0, voltageMax:60, voltageWarn:44, voltageAlarm:52, voltageTicks:[0,15,30,44,52,60],
    tempMax:120, tempWarn:60, tempAlarm:85,
  });
  // Display thresholds only: these never configure or actuate amp protection.
  const models = Object.freeze({
    default: defaults,
    'EXPERT 1.3K-FA': {...defaults, powerMax:1300, powerWarn:520, powerAlarm:1040, powerTicks:[0,260,520,780,1040,1300]},
    'EXPERT 1.5K-FA': defaults,
    'EXPERT 2K-FA': {...defaults, powerMax:2000, powerWarn:800, powerAlarm:1600, powerTicks:[0,400,800,1200,1600,2000]},
  });
  function modelConfig(modelName) {
    return models[typeof modelName === 'string' ? modelName.trim().toUpperCase() : ''] || defaults;
  }
  const numericFields = ['powerWatts','swr','antennaSwr','paSupplyVoltage','paCurrent','temperatureC','temperatureLowerC','temperatureCombinerC'];
  const textFields = ['modelName','operatingState','band','frequency','antenna','input','outputLevel'];
  function normalize(status) {
    const s = {...(status || {})};
    numericFields.forEach(key => {if (typeof s[key] !== 'number' || !Number.isFinite(s[key])) s[key] = null;});
    textFields.forEach(key => {if (typeof s[key] !== 'string' || !s[key].trim()) s[key] = '--';});
    s.band = s.bandText || s.band;
    s.warningsText = (Array.isArray(s.warningsText) ? s.warningsText : Array.isArray(s.warnings) ? s.warnings : []).filter(x => typeof x === 'string' && x);
    s.alarmsText = (Array.isArray(s.alarmsText) ? s.alarmsText : Array.isArray(s.activeAlarms) ? s.activeAlarms : []).filter(x => typeof x === 'string' && x);
    return s;
  }
  function number(value, places, unit = '') { return value == null ? '--' : value.toFixed(places) + unit; }
  function level(value, warn, alarm) { return value == null ? 'off' : value >= alarm ? 'alarm' : value >= warn ? 'warn' : 'ok'; }
  function peakHolder(holdMs) {
    let peak = 0, at = 0;
    return (v, now) => {if (v >= peak || now - at > holdMs) {peak = v; at = now;} return peak;};
  }
  const mounted = new Map();
  let animationStarted = false;
  function animate(now) {
    const tick = mounted.get(currentLayout());
    if (tick) tick(now);
    requestAnimationFrame(animate);
  }
  function mount(name, factory) {
    const root = document.querySelector('#layout-' + name + ' .dashboard-skin');
    let status = normalize(null), config, render;
    subscribeStatus(value => {status = normalize(value);});
    function tick(now) {
      if (currentLayout() !== name || !document.getElementById('view-watch').classList.contains('active')) return;
      const next = modelConfig(status.modelName);
      if (config !== next) {
        config = next; render = factory(root, config);
        if (name === 'glance') {
          const scale = root.querySelector('.power .scale');
          scale.innerHTML = [0,config.powerMax/3,config.powerMax*2/3,config.powerMax].map(x => '<span>'+Math.round(x)+'</span>').join('');
          root.querySelector('.redzone').style.left = (config.powerAlarm/config.powerMax*100)+'%';
          const swrScale = root.querySelector('.swr .scale');
          swrScale.innerHTML = config.swrTicks.map(x => '<span style="left:' + ((1-1/x)/(1-1/config.swrMax)*100) + '%">' + x.toFixed(1) + '</span>').join('');
        }
      }
      render(status, now);
      const stale = status.recentContact !== true || performance.now() - lastStatusReceivedAt > 5000;
      root.classList.toggle('stale', stale);
      root.querySelector('.contact').textContent = (stale ? 'STALE / no recent amp contact' : 'LIVE') + ' · ' + (typeof status.tx === 'boolean' ? status.tx ? 'TX' : 'RX' : 'TX --');
      root.querySelector('.faults').textContent = [...status.warningsText.map(x => 'Warning: ' + x), ...status.alarmsText.map(x => 'Alarm: ' + x)].join(' · ');
      const warning = root.querySelector('#' + name + '-warn');
      if (warning) warning.classList.toggle('on', status.warningsText.length + status.alarmsText.length > 0);

    }
    mounted.set(name, tick);
    if (!animationStarted) {animationStarted = true; requestAnimationFrame(animate);}
  }
  return {models, modelConfig, normalize, number, level, peakHolder, mount};
})();
