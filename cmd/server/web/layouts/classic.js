function initClassic() { Dashboard.mount("classic", (root, cfg) => {

    let meterSeq = 0;
    // Backlit VU-style meter. Pivot sits below the visible face, hidden by a shroud.
    function meter(el, { title, sub, ticks, map, warnFrom, redFrom, fmt }) {
      const id = "m" + (meterSeq++);
      const W = 400, H = 260, cx = 200, cy = 330, r = 215, span = 84;
      const ang = (f) => (-span / 2 + f * span) * Math.PI / 180;
      const pt = (f, rr) => [cx + rr * Math.sin(ang(f)), cy - rr * Math.cos(ang(f))];
      const arc = (f0, f1, rr) => {
        const [x0, y0] = pt(f0, rr), [x1, y1] = pt(f1, rr);
        return `M${x0.toFixed(1)},${y0.toFixed(1)} A${rr},${rr} 0 0 1 ${x1.toFixed(1)},${y1.toFixed(1)}`;
      };
      let s = `<svg viewBox="0 0 ${W} ${H}" role="img" aria-label="${title} meter">
        <defs>
          <linearGradient id="${id}-bezel" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stop-color="#4a4a46"/><stop offset="0.08" stop-color="#1e1e1c"/>
            <stop offset="0.92" stop-color="#121211"/><stop offset="1" stop-color="#3a3a36"/>
          </linearGradient>
          <radialGradient id="${id}-face" cx="0.5" cy="0.95" r="0.95">
            <stop offset="0" style="stop-color: var(--face-hi)"/>
            <stop offset="0.55" style="stop-color: var(--face-mid)"/>
            <stop offset="1" style="stop-color: var(--face-lo)"/>
          </radialGradient>
          <linearGradient id="${id}-glass" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0" stop-color="#fff" stop-opacity="0.28"/>
            <stop offset="0.45" stop-color="#fff" stop-opacity="0.06"/>
            <stop offset="0.46" stop-color="#fff" stop-opacity="0"/>
          </linearGradient>
          <clipPath id="${id}-clip"><rect x="16" y="16" width="${W - 32}" height="${H - 32}" rx="6"/></clipPath>
        </defs>
        <rect x="0" y="0" width="${W}" height="${H}" rx="16" fill="url(#${id}-bezel)"/>
        <rect x="9" y="9" width="${W - 18}" height="${H - 18}" rx="10" fill="#0b0b0a"/>
        <g clip-path="url(#${id}-clip)">
          <rect x="16" y="16" width="${W - 32}" height="${H - 32}" fill="url(#${id}-face)"/>
          <path d="${arc(0, 1, r)}" class="m-tick" stroke-width="1.6" fill="none"/>
          <path d="${arc(0, 1, r - 6)}" class="m-tick" stroke-width="0.6" fill="none" opacity="0.6"/>`;
      if (warnFrom != null) {
        for (const [from, to, color] of [[ticks[0], warnFrom, '--ok'], [warnFrom, redFrom, '--warn'], [redFrom, ticks.at(-1), '--alarm']]) {
          s += '<path class="meter-band" d="' + arc(map(from), map(to), r - 3) + '" style="stroke:var(' + color + ')" stroke-width="7" fill="none"/>';
        }
      } else if (redFrom != null) {
        s += `<path d="${arc(map(redFrom), 1, r - 3)}" class="m-red" stroke-width="7" fill="none"/>`;
      }
      // Major ticks with serif labels above the arc, minor ticks between.
      for (let i = 0; i < ticks.length; i++) {
        const t = ticks[i], f = map(t), red = redFrom != null && t >= redFrom;
        const [x0, y0] = pt(f, r + 1), [x1, y1] = pt(f, r - 14), [lx, ly] = pt(f, r + 18);
        s += `<line class="${red ? "m-red" : "m-tick"}" stroke-width="2.2" x1="${x0}" y1="${y0}" x2="${x1}" y2="${y1}"/>`;
        s += `<text class="m-lbl" x="${lx}" y="${ly + 5}" ${red ? 'style="fill: var(--redline)"' : ""}>${t}</text>`;
        if (i < ticks.length - 1) {
          const f2 = map(ticks[i + 1]);
          for (let k = 1; k < 5; k++) {
            const fm = f + (f2 - f) * k / 5;
            const [a0, b0] = pt(fm, r), [a1, b1] = pt(fm, r - 7);
            s += `<line class="m-tick" stroke-width="1" x1="${a0}" y1="${b0}" x2="${a1}" y2="${b1}"/>`;
          }
        }
      }
      s += `<text class="m-title" x="${cx}" y="168">${title}</text>
          <text class="m-sub" x="${cx}" y="186">${sub}</text>
          <line class="peak" x1="${cx}" y1="${cy - r - 9}" x2="${cx}" y2="${cy - r + 3}" style="stroke: var(--redline)" stroke-width="3"/>
          <g class="needle">
            <line x1="${cx}" y1="${cy}" x2="${cx}" y2="${cy - r + 2}" style="stroke: var(--needle)" stroke-width="2.2" stroke-linecap="round"/>
          </g>
          <path d="M16,${H - 16} L16,216 Q${cx},188 ${W - 16},216 L${W - 16},${H - 16} Z" fill="#141312"/>
          <path d="M16,216 Q${cx},188 ${W - 16},216" stroke="#000" stroke-opacity="0.6" stroke-width="2" fill="none"/>
          <text class="m-read" x="${cx}" y="232"></text>
          <rect x="16" y="16" width="${W - 32}" height="${H - 32}" class="glass" fill="url(#${id}-glass)" pointer-events="none"/>
        </g>
        <rect x="16" y="16" width="${W - 32}" height="${H - 32}" rx="6" fill="none" stroke="#000" stroke-opacity="0.5" stroke-width="3"/>
      </svg>`;
      el.innerHTML = s;
      const needle = el.querySelector(".needle"), peak = el.querySelector(".peak"), out = el.querySelector(".m-read");
      const hold = Dashboard.peakHolder(1500);
      let shown = 0;
      return (v, now) => {
        const target = Math.min(1.03, Math.max(-0.02, map(v ?? ticks[0])));
        shown += (target - shown) * 0.22; // meter ballistics
        needle.setAttribute("transform", `rotate(${(-span / 2 + shown * span).toFixed(2)} ${cx} ${cy})`);
        const p = hold(Math.max(0, target), now);
        peak.setAttribute("transform", `rotate(${(-span / 2 + p * span).toFixed(2)} ${cx} ${cy})`);
        out.textContent = v == null ? "--" : fmt(v);
      };
    }

    const lin = (max) => (v) => v / max;
    // SWR scale is compressed toward the top like a real cross-needle meter.
    const swrMap = (v) => Math.min(1, (1 - 1 / Math.max(1, v)) / (1 - 1 / cfg.swrMax));

    const power = meter(root.querySelector("#classic-m-power"), {
      title: "WATTS", sub: "FORWARD POWER", fmt: (v) => Math.round(v) + " W",
      ticks: cfg.powerTicks, map: lin(cfg.powerMax), warnFrom: cfg.powerWarn, redFrom: cfg.powerAlarm,
    });
    const swr = meter(root.querySelector("#classic-m-swr"), {
      title: "SWR", sub: "STANDING WAVE RATIO", fmt: (v) => v.toFixed(2) + " : 1",
      ticks: cfg.swrTicks, map: swrMap, warnFrom: cfg.swrWarn, redFrom: cfg.swrAlarm,
    });
    const id = meter(root.querySelector("#classic-m-id"), {
      title: "AMPERES", sub: "PA DRAIN CURRENT", fmt: (v) => v.toFixed(1) + " A",
      ticks: cfg.currentTicks, map: lin(cfg.currentMax), warnFrom: cfg.currentWarn, redFrom: cfg.currentAlarm,
    });
    const vpa = meter(root.querySelector("#classic-m-vpa"), {
      title: "VOLTS", sub: "PA SUPPLY", fmt: (v) => v.toFixed(1) + " V",
      ticks: cfg.voltageTicks, map: (v) => (v - cfg.voltageMin) / (cfg.voltageMax - cfg.voltageMin),
      warnFrom: cfg.voltageWarn, redFrom: cfg.voltageAlarm,
    });

    const $ = (id) => root.querySelector("#classic-" + id);
    const jewel = (id, on) => $(id).classList.toggle("on", !!on);
    const nixie = (id, text, lvl) => { const e = $(id); e.textContent = text; e.className = "lvl-" + lvl; };
    const temp = (id, v) => nixie(id, v == null ? "--" : Math.round(v) + "°", Dashboard.level(v, cfg.tempWarn, cfg.tempAlarm));

    return (s, now) => {
      power(s.powerWatts, now);
      swr(s.swr, now);
      id(s.paCurrent, now);
      vpa(s.paSupplyVoltage, now);
      $("model").textContent = s.modelName;
      $("band").textContent = s.band;
      $("freq").textContent = s.frequency;
      $("ant").textContent = s.antenna;
      $("input").textContent = s.input;
      $("level").textContent = s.outputLevel;
      jewel("warn", s.warningsText.length > 0);
      jewel("operate", s.operatingState.toLowerCase() === "operate");
      jewel("tx", s.tx);
      temp("t1", s.temperatureC);
      temp("t2", s.temperatureLowerC);
      temp("t3", s.temperatureCombinerC);
      nixie("aswr", Dashboard.number(s.antennaSwr, 2), Dashboard.level(s.antennaSwr, cfg.swrWarn, cfg.swrAlarm));
    };
}); }
