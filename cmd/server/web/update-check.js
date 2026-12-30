const UpdateCheck = (() => {
  const endpoint = 'https://api.github.com/repos/FtlC-ian/expert-amp-server/releases/latest';
  const releasePrefix = 'https://github.com/FtlC-ian/expert-amp-server/releases/';
  const cacheKey = 'expertAmpUpdateCheck';
  const dismissedKey = 'expertAmpUpdateDismissed';
  const day = 24 * 60 * 60 * 1000;
  let generation = 0;
  let pending = null;

  function parse(version) {
    if (typeof version !== 'string') return null;
    const match = /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/.exec(version);
    if (!match || match[0] !== version) return null;
    return version.slice(1).split('.').map(BigInt);
  }

  function compare(a, b) {
    const left = parse(a), right = parse(b);
    if (!left || !right) return null;
    for (let i = 0; i < 3; i++) {
      if (left[i] !== right[i]) return left[i] > right[i] ? 1 : -1;
    }
    return 0;
  }

  function release(data) {
    if (!data || !parse(data.tag_name) || data.draft === true || data.prerelease === true ||
        typeof data.html_url !== 'string' || !data.html_url.startsWith(releasePrefix)) return null;
    return {tag_name: data.tag_name, html_url: data.html_url};
  }

  async function getJSON(url) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 4000);
    try {
      const response = await fetch(url, {signal: controller.signal, credentials: 'omit', referrerPolicy: 'no-referrer', redirect: 'error'});
      return response.status === 200 ? await response.json() : null;
    } finally {
      clearTimeout(timer);
    }
  }

  async function latest() {
    const now = Date.now();
    let cached;
    try { cached = JSON.parse(localStorage.getItem(cacheKey)); } catch (_) { /* Ignore corrupt cache. */ }
    if (cached && Number.isFinite(cached.checkedAt) && now >= cached.checkedAt && now - cached.checkedAt < day) {
      return release(cached.release);
    }
    // Persist the attempt before fetching, so failures also respect the daily limit.
    localStorage.setItem(cacheKey, JSON.stringify({checkedAt: now, release: null}));
    const result = release(await getJSON(endpoint));
    localStorage.setItem(cacheKey, JSON.stringify({checkedAt: now, release: result}));
    return result;
  }

  async function refresh(settings, visible = true) {
    const run = ++generation;
    const banner = document.getElementById('update-notice');
    banner.hidden = true;
    if (!settings || settings.updateCheckEnabled === false || !visible) return;
    try {
      const payload = await getJSON('/api/v1/version');
      const running = payload && payload.success && payload.data;
      if (run !== generation || !running || !parse(running.version) ||
          ('channel' in running && running.channel !== 'release')) return;
      if (!pending) pending = latest().finally(() => { pending = null; });
      const result = await pending;
      if (run !== generation || !result || compare(result.tag_name, running.version) !== 1 ||
          [0, -1].includes(compare(result.tag_name, localStorage.getItem(dismissedKey)))) return;
      const link = document.getElementById('update-release');
      link.textContent = 'Expert Amp Server ' + result.tag_name + ' is available';
      link.href = result.html_url;
      document.getElementById('update-dismiss').onclick = () => {
        banner.hidden = true;
        try { localStorage.setItem(dismissedKey, result.tag_name); } catch (_) { /* Keep dismissal for this page. */ }
      };
      banner.hidden = false;
    } catch (_) {
      // Update checks must never interrupt local amplifier monitoring or control.
    }
  }

  return {compare, refresh};
})();
