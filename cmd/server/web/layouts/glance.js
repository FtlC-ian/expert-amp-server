function initGlance() { Dashboard.mount("glance", (root, cfg) => {

    const $ = (id) => root.querySelector("#glance-" + id);
    const lamp = (id, on, text) => { const e = $(id); e.classList.toggle("on", !!on); if (text) e.textContent = text; };
    const colorVar = { ok: "var(--ok)", warn: "var(--warn)", alarm: "var(--alarm)", off: "var(--muted)" };
    const hold = Dashboard.peakHolder(2000);
    // Same compressed SWR scale as the classic skin's meter.
    const swrFrac = (v) => Math.min(1, (1 - 1 / Math.max(1, v)) / (1 - 1 / cfg.swrMax));

    return (s, now) => {
      root.classList.toggle("tx", !!s.tx);
      $("band").textContent = s.band;
      $("freq").textContent = (s.frequency === "--" ? "--" : s.frequency + " MHz");
      lamp("ant", true, "ANT " + s.antenna);
      lamp("level", true, s.outputLevel);
      lamp("warn", s.warningsText.length > 0, s.warningsText[0] || "WARN");
      lamp("operate", s.operatingState.toLowerCase() === "operate");
      lamp("tx", s.tx);

      const w = s.powerWatts;
      $("pwr").textContent = Dashboard.number(w, 0);
      $("pwr").className = s.tx ? "" : "lvl-off";
      $("pwr").parentElement.classList.toggle("missing", w == null);
      const f = Math.max(0, Math.min(1, (w ?? 0) / cfg.powerMax));
      $("pwr-fill").style.width = (f * 100) + "%";
      $("pwr-fill").style.background = colorVar[Dashboard.level(w, cfg.powerWarn, cfg.powerAlarm)];
      $("pwr-peak").style.left = `calc(${hold(f, now) * 100}% - 2px)`;

      const swrLvl = Dashboard.level(s.swr, cfg.swrWarn, cfg.swrAlarm);
      $("swr").textContent = Dashboard.number(s.swr, 2);
      $("swr").className = "big " + (s.tx ? "lvl-" + swrLvl : "lvl-off") + (s.swr == null ? " missing" : "");
      $("swr-fill").style.width = (s.tx ? swrFrac(s.swr) * 100 : 0) + "%";
      $("swr-fill").style.background = colorVar[swrLvl];

      $("temp").textContent = Dashboard.number(s.temperatureC, 0, "°C");
      $("temp").className = "lvl-" + Dashboard.level(s.temperatureC, cfg.tempWarn, cfg.tempAlarm);
      $("id").textContent = Dashboard.number(s.paCurrent, 1) + " A";
      $("id").className = "lvl-" + Dashboard.level(s.paCurrent, cfg.currentWarn, cfg.currentAlarm);
      $("vpa").textContent = Dashboard.number(s.paSupplyVoltage, 1) + " V";
      $("vpa").className = "lvl-" + Dashboard.level(s.paSupplyVoltage, cfg.voltageWarn, cfg.voltageAlarm);
      $("aswr").textContent = Dashboard.number(s.antennaSwr, 2);
      $("aswr").className = "lvl-" + Dashboard.level(s.antennaSwr, cfg.swrWarn, cfg.swrAlarm);
    };
}); }
