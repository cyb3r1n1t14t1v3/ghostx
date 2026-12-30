'use strict';

// ---------- i18n ----------
const I18N = {
  en: {
    stopped: 'stopped', running: 'running', start: 'Start', stop: 'Stop',
    traffic: 'Traffic', session: 'session', month: 'month',
    connections: 'Connections', live: 'live', recent: 'recent',
    process: 'process', target: 'target', up: 'up', down: 'down', startedAt: 'started',
    profiles: 'Profiles', add: 'add', subUrlPh: 'subscription URL',
    active: 'active', setActive: 'make active', refresh: 'refresh', servers: 'servers',
    connect: 'connect', noServers: 'no servers; refresh first',
    rules: 'Routing rules', profile: 'profile', routingMode: 'routing mode',
    killSwitch: 'kill switch', searchApps: 'search apps', save: 'save',
    saved: 'saved', saveErr: 'save failed', noApps: 'no apps found',
    settings: 'Settings', webAddr: 'web address', token: 'token',
    reconnect: 'save & reconnect', tokenSet: 'token saved',
    logs: 'Logs', noData: 'no data', wsErr: 'websocket connection lost',
    started: 'session started', stoppedMsg: 'session stopped',
    confirmAdd: 'adding subscription…', refreshing: 'refreshing…',
    upload: 'up', download: 'down', total: 'total', expire: 'expires', remaining: 'remaining',
    none: 'none',
  },
  ru: {
    stopped: 'остановлено', running: 'работает', start: 'Запуск', stop: 'Стоп',
    traffic: 'Трафик', session: 'сессия', month: 'месяц',
    connections: 'Соединения', live: 'активные', recent: 'недавние',
    process: 'процесс', target: 'цель', up: 'исх.', down: 'вх.', startedAt: 'начало',
    profiles: 'Профили', add: 'добавить', subUrlPh: 'URL подписки',
    active: 'активный', setActive: 'сделать активным', refresh: 'обновить', servers: 'серверы',
    connect: 'подключить', noServers: 'нет серверов; сначала обновите',
    rules: 'Правила маршрутизации', profile: 'профиль', routingMode: 'режим',
    killSwitch: 'убийца переключателя', searchApps: 'поиск приложений', save: 'сохранить',
    saved: 'сохранено', saveErr: 'ошибка сохранения', noApps: 'приложения не найдены',
    settings: 'Настройки', webAddr: 'адрес веб-интерфейса', token: 'токен',
    reconnect: 'сохранить и переподключить', tokenSet: 'токен сохранён',
    logs: 'Логи', noData: 'нет данных', wsErr: 'соединение websocket потеряно',
    started: 'сессия запущена', stoppedMsg: 'сессия остановлена',
    confirmAdd: 'добавление подписки…', refreshing: 'обновление…',
    upload: 'исх.', download: 'вх.', total: 'всего', expire: 'истекает', remaining: 'осталось',
    none: 'нет',
  },
};

const LS = { theme: 'ghx_theme', lang: 'ghx_lang', token: 'ghx_token', window: 'ghx_window' };

const state = {
  theme: localStorage.getItem(LS.theme) || 'dark',
  lang: localStorage.getItem(LS.lang) || 'en',
  token: localStorage.getItem(LS.token) || '',
  window: localStorage.getItem(LS.window) || '5m',
  running: false,
  profiles: [],
  servers: {},          // profile -> [serverInfo]
  expanded: null,       // profile with servers shown
  apps: [],
  selectedApps: [],     // AppRule[]
  rulesLoaded: false,
  connTab: 'live',
  liveConns: [],
  recentConns: [],
  samples: [],          // {t, up, down}
  ws: null,
};

const $ = (id) => document.getElementById(id);
const t = (k) => (I18N[state.lang] && I18N[state.lang][k]) || I18N.en[k] || k;

function toast(msg, isErr) {
  const el = $('toast');
  el.textContent = msg;
  el.className = 'toast show' + (isErr ? ' err' : '');
  clearTimeout(toast._t);
  toast._t = setTimeout(() => { el.className = 'toast'; }, 3500);
}

// ---------- api ----------
async function api(path, opts) {
  opts = opts || {};
  const headers = Object.assign({}, opts.headers || {});
  if (state.token) headers['Authorization'] = 'Bearer ' + state.token;
  if (opts.body !== undefined && !headers['Content-Type']) headers['Content-Type'] = 'application/json';
  const res = await fetch(path, { method: opts.method || 'GET', headers, body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined });
  if (res.status === 401) throw new Error('401 unauthorized');
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new Error((data && data.error) || ('HTTP ' + res.status));
  return data;
}

// ---------- formatting ----------
function fmtBytes(n) {
  n = Number(n) || 0;
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i === 0 ? n : n.toFixed(n >= 100 ? 0 : 1)) + ' ' + u[i];
}
function fmtRate(n) { return fmtBytes(n) + '/s'; }
function fmtTime(v) {
  if (!v) return '';
  const d = new Date(v);
  return isNaN(d) ? '' : d.toLocaleTimeString(state.lang === 'ru' ? 'ru-RU' : 'en-GB');
}

// ---------- theme / language ----------
function applyTheme() {
  document.documentElement.setAttribute('data-theme', state.theme);
  $('themeBtn').innerHTML = state.theme === 'dark' ? '&#9788;' : '&#9790;';
}
function applyLang() {
  document.documentElement.lang = state.lang;
  $('langBtn').textContent = state.lang === 'en' ? 'EN' : 'RU';
  document.querySelectorAll('[data-i18n]').forEach((el) => { el.textContent = t(el.getAttribute('data-i18n')); });
  document.querySelectorAll('[data-i18n-ph]').forEach((el) => { el.placeholder = t(el.getAttribute('data-i18n-ph')); });
  renderStartStop();
}
$('themeBtn').onclick = () => {
  state.theme = state.theme === 'dark' ? 'light' : 'dark';
  localStorage.setItem(LS.theme, state.theme);
  applyTheme(); drawGraph();
};
$('langBtn').onclick = () => {
  state.lang = state.lang === 'en' ? 'ru' : 'en';
  localStorage.setItem(LS.lang, state.lang);
  applyLang(); refreshVisible();
};

// ---------- websocket ----------
function wsURL() {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  let u = proto + '//' + location.host + '/api/ws';
  if (state.token) u += '?token=' + encodeURIComponent(state.token);
  return u;
}
function connectWS() {
  if (state.ws) { try { state.ws.close(); } catch (e) {} }
  let ws;
  try { ws = new WebSocket(wsURL()); } catch (e) { scheduleReconnect(); return; }
  state.ws = ws;
  ws.onmessage = (ev) => {
    let f; try { f = JSON.parse(ev.data); } catch (e) { return; }
    if (f.type === 'tick') onTick(f);
    else if (f.type === 'event') onEvent(f);
  };
  ws.onclose = () => { if (state.ws === ws) scheduleReconnect(); };
  ws.onerror = () => { try { ws.close(); } catch (e) {} };
}
let reconnectTimer = null;
function scheduleReconnect() {
  clearTimeout(reconnectTimer);
  reconnectTimer = setTimeout(connectWS, 3000);
}

function onTick(f) {
  const s = f.status || {};
  setRunning(s.state === 'running', s);
  if (f.traffic) {
    $('upRate').textContent = fmtRate(f.traffic.up || 0);
    $('downRate').textContent = fmtRate(f.traffic.down || 0);
    pushSample(Date.now(), f.traffic.up || 0, f.traffic.down || 0);
  }
  if (f.connections && f.connections.live) {
    state.liveConns = f.connections.live;
    if (state.connTab === 'live') renderConns();
  }
  if (s.sessionUp !== undefined) $('sessUp').textContent = fmtBytes(s.sessionUp);
  if (s.sessionDown !== undefined) $('sessDown').textContent = fmtBytes(s.sessionDown);
}

function onEvent(f) {
  const s = f.status || {};
  setRunning(s.state === 'running', s);
  toast(f.action === 'start' ? t('started') : t('stoppedMsg'));
  loadTotals();
  loadConns();
}

function setRunning(running, s) {
  state.running = running;
  const badge = $('stateBadge');
  badge.textContent = running ? t('running') : t('stopped');
  badge.className = 'badge ' + (running ? 'running' : 'stopped');
  if (running && s) {
    if (s.profile) $('subUrl').value = $('subUrl').value; // no-op, keep layout
    if (s.mode) $('modeSel').value = s.mode;
  }
  renderStartStop();
}
function renderStartStop() {
  const b = $('startStopBtn');
  b.textContent = state.running ? t('stop') : t('start');
  b.className = state.running ? 'primary stop' : 'primary';
}

function pushSample(t, up, down) {
  state.samples.push({ t, up, down });
  trimSamples();
  drawGraph();
}
function trimSamples() {
  const now = Date.now();
  const span = { '5m': 5 * 60e3, '1h': 3600e3, '24h': 86400e3 }[state.window] || 300e3;
  while (state.samples.length && now - state.samples[0].t > span) state.samples.shift();
  if (state.samples.length > 5000) state.samples = state.samples.slice(-5000);
}

// ---------- graph ----------
const WIN_SECONDS = { '5m': 300, '1h': 3600, '24h': 86400 };
function cssVar(name) { return getComputedStyle(document.documentElement).getPropertyValue(name).trim(); }

function drawGraph() {
  const canvas = $('graph');
  const dpr = window.devicePixelRatio || 1;
  const w = canvas.clientWidth || 600, h = 180;
  if (canvas.width !== w * dpr) { canvas.width = w * dpr; canvas.height = h * dpr; }
  const ctx = canvas.getContext('2d');
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, w, h);

  const now = Date.now();
  const span = (WIN_SECONDS[state.window] || 300) * 1000;
  const t0 = now - span;
  const pts = state.samples.filter((s) => s.t >= t0);

  let max = 0;
  for (const p of pts) max = Math.max(max, p.up, p.down);
  max = Math.max(max, 10 * 1024); // at least 10 KB/s

  const padB = 16, padT = 6;
  const gh = h - padB - padT;
  const x = (tt) => ((tt - t0) / span) * w;
  const y = (v) => padT + gh - (v / max) * gh;

  // grid
  ctx.strokeStyle = cssVar('--border') || '#233';
  ctx.lineWidth = 1;
  ctx.font = '10px ui-monospace, monospace';
  ctx.fillStyle = cssVar('--muted') || '#889';
  for (let i = 1; i <= 3; i++) {
    const v = (max / 4) * i;
    const yy = y(v);
    ctx.beginPath(); ctx.moveTo(0, yy); ctx.lineTo(w, yy); ctx.stroke();
    ctx.fillText(fmtRate(v), 4, yy - 2);
  }
  // time labels
  const steps = 4;
  for (let i = 0; i <= steps; i++) {
    const tt = t0 + (span / steps) * i;
    ctx.fillText(fmtTime(new Date(tt).toISOString()), Math.min(w - 40, Math.max(0, x(tt) - 18)), h - 4);
  }

  if (!pts.length) {
    ctx.fillStyle = cssVar('--muted') || '#889';
    ctx.fillText(t('noData'), w / 2 - 20, h / 2);
    return;
  }

  const drawArea = (key, color) => {
    ctx.beginPath();
    ctx.moveTo(x(pts[0].t), y(0));
    for (const p of pts) ctx.lineTo(x(p.t), y(p[key]));
    ctx.lineTo(x(pts[pts.length - 1].t), y(0));
    ctx.closePath();
    ctx.fillStyle = color;
    ctx.fill();
    ctx.beginPath();
    pts.forEach((p, i) => { i ? ctx.lineTo(x(p.t), y(p[key])) : ctx.moveTo(x(p.t), y(p[key])); });
    ctx.strokeStyle = color;
    ctx.lineWidth = 1.2;
    ctx.stroke();
  };
  drawArea('down', cssVar('--down') + '55');
  drawArea('up', cssVar('--up') + '55');
}
window.addEventListener('resize', drawGraph);

// window selector
document.querySelectorAll('.win').forEach((b) => {
  b.onclick = async () => {
    state.window = b.getAttribute('data-win');
    localStorage.setItem(LS.window, state.window);
    document.querySelectorAll('.win').forEach((x) => x.classList.toggle('active', x === b));
    await loadTraffic();
  };
});

// ---------- data loaders ----------
async function loadTraffic() {
  try {
    const d = await api('/api/traffic?window=' + state.window);
    state.samples = (d.samples || []).map((s) => ({ t: new Date(s.t).getTime(), up: s.up, down: s.down }));
    trimSamples();
    drawGraph();
  } catch (e) { /* keep old data */ }
}

async function loadTotals() {
  try {
    const d = await api('/api/totals');
    $('monUp').textContent = fmtBytes(d.monthUp);
    $('monDown').textContent = fmtBytes(d.monthDown);
  } catch (e) {}
}

async function loadConns() {
  try {
    const d = await api('/api/connections');
    state.liveConns = d.live || [];
    state.recentConns = d.recent || [];
    renderConns();
  } catch (e) {}
}

function renderConns() {
  const rows = state.connTab === 'live' ? state.liveConns : state.recentConns;
  const body = $('connBody');
  body.innerHTML = '';
  if (!rows.length) {
    body.innerHTML = '<tr><td colspan="5" class="empty">' + t('none') + '</td></tr>';
    return;
  }
  for (const c of rows) {
    const tr = document.createElement('tr');
    const proc = (c.process || '?') + (c.pid ? ' (' + c.pid + ')' : '');
    tr.innerHTML =
      '<td><span class="proc">' + esc(proc) + '</span></td>' +
      '<td class="num">' + esc(c.target || '') + '</td>' +
      '<td class="num">' + fmtBytes(c.upload) + '</td>' +
      '<td class="num">' + fmtBytes(c.download) + '</td>' +
      '<td class="num">' + fmtTime(c.start) + '</td>';
    body.appendChild(tr);
  }
}
document.querySelectorAll('.conn-tab').forEach((b) => {
  b.onclick = () => {
    state.connTab = b.getAttribute('data-conn');
    document.querySelectorAll('.conn-tab').forEach((x) => x.classList.toggle('active', x === b));
    renderConns();
  };
});

async function loadStatus() {
  try {
    const s = await api('/api/status');
    setRunning(s.state === 'running', s);
    $('upRate').textContent = fmtRate(s.upRate || 0);
    $('downRate').textContent = fmtRate(s.downRate || 0);
    $('sessUp').textContent = fmtBytes(s.sessionUp);
    $('sessDown').textContent = fmtBytes(s.sessionDown);
    if (s.mode) $('modeSel').value = s.mode;
  } catch (e) {}
}

async function loadProfiles() {
  try {
    state.profiles = await api('/api/profiles') || [];
    renderProfiles();
    renderRulesProfiles();
  } catch (e) {}
}

function renderProfiles() {
  const el = $('profileList');
  el.innerHTML = '';
  if (!state.profiles.length) {
    el.innerHTML = '<div class="empty">' + t('none') + '</div>';
    return;
  }
  for (const p of state.profiles) {
    const div = document.createElement('div');
    div.className = 'profile' + (p.active ? ' active' : '');
    let usage = '';
    if (p.userInfo) {
      usage = t('total') + ': ' + fmtBytes(p.userInfo.total) +
        ' · ' + t('remaining') + ': ' + fmtBytes(p.userInfo.remaining);
      if (p.userInfo.expire) usage += ' · ' + t('expire') + ': ' + fmtTime(p.userInfo.expire);
    }
    div.innerHTML =
      '<div class="profile-row">' +
        '<span class="title">' + esc(p.title || p.name) + '</span>' +
        (p.active ? '<span class="badge running">' + t('active') + '</span>' : '') +
        '<span class="sub">' + esc(p.url) + '</span>' +
      '</div>' +
      (usage ? '<div class="usage">' + usage + '</div>' : '') +
      '<div class="actions">' +
        (p.active ? '' : '<button data-act="active" data-name="' + esc(p.name) + '">' + t('setActive') + '</button>') +
        '<button data-act="refresh" data-name="' + esc(p.name) + '">' + t('refresh') + '</button>' +
        '<button data-act="servers" data-name="' + esc(p.name) + '">' + t('servers') + ' (' + p.serversCount + ')</button>' +
      '</div>' +
      '<div class="server-list" data-servers="' + esc(p.name) + '" style="display:none"></div>';
    el.appendChild(div);
  }
  el.querySelectorAll('button[data-act]').forEach((b) => {
    b.onclick = () => profileAction(b.getAttribute('data-act'), b.getAttribute('data-name'));
  });
  if (state.expanded) renderServers(state.expanded);
}

async function profileAction(act, name) {
  try {
    if (act === 'active') { await api('/api/profiles/active', { method: 'POST', body: { name } }); await loadProfiles(); }
    else if (act === 'refresh') { toast(t('refreshing')); await api('/api/profiles/refresh', { method: 'POST', body: { name } }); await loadProfiles(); }
    else if (act === 'servers') {
      state.expanded = state.expanded === name ? null : name;
      if (state.expanded) await renderServers(name); else renderProfiles();
    }
  } catch (e) { toast(e.message, true); }
}

async function renderServers(name) {
  const box = document.querySelector('[data-servers="' + CSS.escape(name) + '"]');
  if (!box) return;
  box.style.display = 'block';
  box.innerHTML = '<div class="empty">…</div>';
  try {
    const servers = await api('/api/servers?profile=' + encodeURIComponent(name));
    state.servers[name] = servers;
    box.innerHTML = '';
    if (!servers.length) { box.innerHTML = '<div class="empty">' + t('noServers') + '</div>'; return; }
    for (const s of servers) {
      const div = document.createElement('div');
      div.className = 'server-item';
      div.innerHTML = '<span class="mono">' + s.index + '</span><span>' + esc(s.tag || s.address) +
        '</span><span class="proto">' + esc(s.protocol) + ' ' + esc(s.address) + ':' + s.port + '</span>' +
        '<button data-srv="' + esc(String(s.index)) + '" data-prof="' + esc(name) + '">' + t('connect') + '</button>';
      box.appendChild(div);
    }
    box.querySelectorAll('button[data-srv]').forEach((b) => {
      b.onclick = async () => {
        try {
          await api('/api/start', { method: 'POST', body: { profile: b.getAttribute('data-prof'), server: b.getAttribute('data-srv'), mode: $('modeSel').value } });
          await loadStatus();
        } catch (e) { toast(e.message, true); }
      };
    });
  } catch (e) { box.innerHTML = '<div class="empty">' + esc(e.message) + '</div>'; }
}

$('addSubBtn').onclick = async () => {
  const url = $('subUrl').value.trim();
  if (!url) return;
  $('addSubBtn').disabled = true;
  toast(t('confirmAdd'));
  try {
    await api('/api/profiles/add', { method: 'POST', body: { url, name: $('subName').value.trim() } });
    $('subUrl').value = ''; $('subName').value = '';
    await loadProfiles();
  } catch (e) { toast(e.message, true); }
  $('addSubBtn').disabled = false;
};

// ---------- start / stop ----------
$('startStopBtn').onclick = async () => {
  try {
    if (state.running) { await api('/api/stop', { method: 'POST' }); }
    else { await api('/api/start', { method: 'POST', body: { mode: $('modeSel').value } }); }
    await loadStatus();
  } catch (e) { toast(e.message, true); }
};

// ---------- rules ----------
function renderRulesProfiles() {
  const sel = $('rulesProfile');
  const cur = sel.value;
  sel.innerHTML = '';
  for (const p of state.profiles) {
    const o = document.createElement('option');
    o.value = p.name; o.textContent = p.title || p.name;
    sel.appendChild(o);
  }
  if (cur && [...sel.options].some((o) => o.value === cur)) sel.value = cur;
  else if (state.profiles.length) {
    const act = state.profiles.find((p) => p.active);
    sel.value = act ? act.name : state.profiles[0].name;
  }
  if (!state.rulesLoaded) loadRules();
}

async function loadRules() {
  const prof = $('rulesProfile').value;
  if (!prof) return;
  try {
    const r = await api('/api/rules?profile=' + encodeURIComponent(prof));
    $('rulesMode').value = r.mode || 'all';
    $('killSwitch').checked = !!r.killSwitch;
    state.selectedApps = r.apps || [];
    renderSelectedApps();
    state.rulesLoaded = true;
  } catch (e) { state.selectedApps = []; renderSelectedApps(); }
}
$('rulesProfile').onchange = () => { state.rulesLoaded = false; loadRules(); loadApps(); };

async function loadApps() {
  try { state.apps = await api('/api/apps') || []; } catch (e) { state.apps = []; }
  renderAppList();
}
function renderAppList() {
  const q = $('appSearch').value.trim().toLowerCase();
  const el = $('appList');
  el.innerHTML = '';
  const list = state.apps.filter((a) => !q || a.name.toLowerCase().includes(q) || (a.user || '').toLowerCase().includes(q));
  if (!list.length) { el.innerHTML = '<div class="empty">' + t('noApps') + '</div>'; return; }
  for (const a of list) {
    const div = document.createElement('div');
    div.className = 'app-item';
    div.innerHTML = '<span>' + esc(a.name) + '</span><span class="uid">' + esc(a.user || '') + ' uid:' + a.uid + '</span>';
    div.onclick = () => {
      if (!state.selectedApps.some((s) => s.name === a.name && s.uid === a.uid)) {
        state.selectedApps.push({ name: a.name, uid: a.uid, note: a.user || '' });
        renderSelectedApps();
      }
    };
    el.appendChild(div);
  }
}
$('appSearch').oninput = renderAppList;

function renderSelectedApps() {
  const el = $('appSelected');
  el.innerHTML = '';
  state.selectedApps.forEach((rule, i) => {
    const c = document.createElement('span');
    c.className = 'chip';
    c.textContent = (rule.name || ('uid:' + rule.uid)) + ' ✕';
    c.onclick = () => { state.selectedApps.splice(i, 1); renderSelectedApps(); };
    el.appendChild(c);
  });
}

$('saveRulesBtn').onclick = async () => {
  const prof = $('rulesProfile').value;
  if (!prof) { toast(t('none'), true); return; }
  const body = {
    mode: $('rulesMode').value,
    killSwitch: $('killSwitch').checked,
    apps: state.selectedApps,
  };
  try {
    await api('/api/rules?profile=' + encodeURIComponent(prof), { method: 'PUT', body });
    $('rulesMsg').textContent = t('saved');
    $('rulesMsg').className = 'msg';
    setTimeout(() => { $('rulesMsg').textContent = ''; }, 2000);
  } catch (e) {
    $('rulesMsg').textContent = t('saveErr') + ': ' + e.message;
    $('rulesMsg').className = 'msg err';
  }
};

// ---------- settings ----------
$('tokenInput').value = state.token;
$('webAddr').textContent = location.host;
$('saveTokenBtn').onclick = () => {
  state.token = $('tokenInput').value.trim();
  localStorage.setItem(LS.token, state.token);
  toast(t('tokenSet'));
  connectWS();
  loadStatus();
};

// ---------- misc ----------
function esc(s) {
  return String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

async function refreshVisible() {
  applyLang();
  await Promise.all([loadStatus(), loadProfiles(), loadTotals(), loadConns(), loadTraffic(), loadApps(), loadRules(), loadLogs()]);
}

async function loadLogs() {
  try {
    const d = await api('/api/logs?tail=100');
    $('logPre').textContent = (d.lines || []).join('\n');
  } catch (e) { $('logPre').textContent = ''; }
}

// ---------- init ----------
applyTheme();
applyLang();
document.querySelectorAll('.win').forEach((x) => x.classList.toggle('active', x.getAttribute('data-win') === state.window));
refreshVisible();
connectWS();
setInterval(() => { if (!document.hidden) { loadTotals(); loadLogs(); } }, 15000);