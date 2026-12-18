function initStrip() { Dashboard.mount("strip", (root, cfg) => {

    const $ = (id) => root.querySelector("#strip-" + id);
    const lamp = (id, on, text) => { const e = $(id); e.classList.toggle("on", !!on); if (text) e.textContent = text; };
    const hold = Dashboard.peakHolder(1500);
    const colorVar = { ok: "var(--ok)", warn: "var(--warn)", alarm: "var(--alarm)", off: "var(--muted)" };

    return (s, now) => {
      root.classList.toggle("tx", !!s.tx);
      lamp("operate", s.operatingState.toLowerCase() === "operate");
      lamp("tx", s.tx);
      lamp("warn", s.warningsText.length > 0, s.warningsText[0] || "WARN");
      $("band").textContent = s.band;
      const w = s.powerWatts, f = Math.max(0, Math.min(1, (w ?? 0) / cfg.powerMax));
      $("pwr").textContent = Dashboard.number(w, 0);
      $("pwr-fill").style.width = (f * 100) + "%";
      $("pwr-fill").style.background = colorVar[Dashboard.level(w, cfg.powerWarn, cfg.powerAlarm)];
      $("pwr-peak").style.left = `calc(${hold(f, now) * 100}% - 1.5px)`;
      $("swr").textContent = Dashboard.number(s.swr, 2);
      $("swr").className = s.tx ? "lvl-" + Dashboard.level(s.swr, cfg.swrWarn, cfg.swrAlarm) : "lvl-off";
      $("id").textContent = Dashboard.number(s.paCurrent, 1);
      $("id").className = "lvl-" + Dashboard.level(s.paCurrent, cfg.currentWarn, cfg.currentAlarm);
      $("vpa").textContent = Dashboard.number(s.paSupplyVoltage, 1);
      $("vpa").className = "lvl-" + Dashboard.level(s.paSupplyVoltage, cfg.voltageWarn, cfg.voltageAlarm);
      $("temp").textContent = Dashboard.number(s.temperatureC, 0, "°");
      $("temp").className = "lvl-" + Dashboard.level(s.temperatureC, cfg.tempWarn, cfg.tempAlarm);
      $("ant").textContent = s.antenna + " / " + s.input;
    };
}); }
