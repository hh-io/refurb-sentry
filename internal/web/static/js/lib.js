// 公共工具:DOM 构造、接口调用与格式化。
//
// 页面上的主要文本是上游商品标题,那是唯一不受控的输入。这里构造 DOM 一律走
// textContent 与 setAttribute,不拼 innerHTML;CSP 禁了内联脚本与样式,是第二道闸。

const SVG_NS = 'http://www.w3.org/2000/svg';

function build(el, attrs, children) {
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === 'class') el.setAttribute('class', Array.isArray(v) ? v.filter(Boolean).join(' ') : v);
    else if (k === 'text') el.textContent = v;
    else if (k === 'style') Object.assign(el.style, v);
    else if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2), v);
    else el.setAttribute(k, v === true ? '' : String(v));
  }
  for (const c of children.flat(Infinity)) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

// h 构造 HTML 元素。样式只接受对象(走 CSSOM),因为 CSP 不放行 style 属性。
export function h(tag, attrs, ...children) {
  return build(document.createElement(tag), attrs, children);
}

export function s(tag, attrs, ...children) {
  return build(document.createElementNS(SVG_NS, tag), attrs, children);
}

const ICONS = {
  overview: ['M3.5 3.5h7v7h-7z', 'M13.5 3.5h7v7h-7z', 'M3.5 13.5h7v7h-7z', 'M13.5 13.5h7v7h-7z'],
  history: ['M3.5 20.5h17', 'M4 16l4.5-5 4 3.5L20 6'],
  rules: ['M4 7h9M17 7h3M4 17h3M11 17h9', 'M13 7a2 2 0 1 0 4 0a2 2 0 1 0-4 0', 'M7 17a2 2 0 1 0 4 0a2 2 0 1 0-4 0'],
  logs: ['M5 4.5h14a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-11a2 2 0 0 1 2-2z', 'M7 10l3 2.5L7 15M12.5 15H17'],
  close: ['M7 7l10 10M17 7L7 17'],
  external: ['M8 16L16 8M9 8h7v7'],
  back: ['M15 6l-6 6 6 6'],
  pause: ['M8 5v14M16 5v14'],
  play: ['M7 5l12 7-12 7z'],
  bell: ['M6 16.5V11a6 6 0 0 1 12 0v5.5l1.5 2h-15z', 'M10 20.5a2 2 0 0 0 4 0'],
};

export function icon(name, size = 16) {
  return s('svg', {
    width: size, height: size, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor',
    'stroke-width': 1.8, 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true',
  }, (ICONS[name] || []).map((d) => s('path', { d })));
}

export class APIError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

// api 调用后端接口。401 说明口令失效,直接去登录页,不在每个页面各自处理。
export async function api(path, { method = 'GET', body, signal } = {}) {
  const init = { method, signal, headers: {} };
  if (body !== undefined) {
    init.body = JSON.stringify(body);
    init.headers['Content-Type'] = 'application/json';
  }
  let res;
  try {
    res = await fetch(path, init);
  } catch (err) {
    if (err.name === 'AbortError') throw err;
    throw new APIError(0, '连不上 refurb-sentry,进程可能已经退出');
  }
  if (res.status === 401) {
    location.href = '/login';
    throw new APIError(401, '未登录');
  }
  let data = null;
  try {
    data = await res.json();
  } catch {
    throw new APIError(res.status, `接口返回了无法解析的内容(HTTP ${res.status})`);
  }
  if (!res.ok) throw new APIError(res.status, data && data.error ? data.error : `HTTP ${res.status}`);
  return data;
}

// ---------- 格式化 ----------

const pad = (n) => String(n).padStart(2, '0');

// fmtPrice 与 apple.FormatPrice 同一口径:千位逗号、有零头才显示两位小数。
export function fmtPrice(cents, symbol = '') {
  const neg = cents < 0;
  const abs = Math.abs(cents);
  const whole = Math.floor(abs / 100).toLocaleString('en-US');
  const frac = abs % 100;
  return (neg ? '-' : '') + symbol + whole + (frac ? '.' + pad(frac) : '');
}

// fmtAmount 只要数字部分,用在已经写明货币的地方(区间的后半段、坐标轴)。
export function fmtAmount(cents) {
  return fmtPrice(cents, '');
}

export function toDate(v) {
  return v instanceof Date ? v : new Date(v);
}

export function fmtDate(v, { year = false } = {}) {
  const d = toDate(v);
  const md = `${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  return year ? `${d.getFullYear()}-${md}` : md;
}

export function fmtDateTime(v, opts) {
  const d = toDate(v);
  return `${fmtDate(d, opts)} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function fmtClock(v, { seconds = false } = {}) {
  const d = toDate(v);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}` + (seconds ? `:${pad(d.getSeconds())}` : '');
}

// fmtDuration 与终端版 -history 的口径一致:天 + 时,不足一天才显示分。
export function fmtDuration(ms) {
  const min = Math.max(0, Math.floor(ms / 60000));
  const days = Math.floor(min / 1440);
  const hours = Math.floor((min % 1440) / 60);
  const mins = min % 60;
  if (days > 0) return hours ? `${days} 天 ${hours} 时` : `${days} 天`;
  if (hours > 0) return mins ? `${hours} 时 ${mins} 分` : `${hours} 时`;
  return `${mins} 分`;
}

export function fmtAgo(v, now = Date.now()) {
  const ms = now - toDate(v).getTime();
  if (ms < 60000) return '刚刚';
  return fmtDuration(ms) + '前';
}

export function fmtCount(n) {
  return Number(n).toLocaleString('en-US');
}

// ---------- 交互 ----------

// navCount 更新顶栏「提醒」后面的条数。读到规则的页面顺手调用,外框自己只在启动时取一次。
export function navCount(n) {
  const el = document.getElementById('nav-alerts');
  if (el) el.textContent = n ? String(n) : '';
}

let toastTimer;
export function toast(message, { bad = false } = {}) {
  document.querySelector('.toast')?.remove();
  clearTimeout(toastTimer);
  const el = h('div', { class: ['toast', bad && 'bad'], role: 'status' }, message);
  document.body.append(el);
  toastTimer = setTimeout(() => el.remove(), bad ? 6000 : 3000);
}

export function debounce(fn, ms) {
  let t;
  return (...args) => {
    clearTimeout(t);
    t = setTimeout(() => fn(...args), ms);
  };
}

// popover 在 anchor 下方弹出一个浮层,点外面或按 Esc 关闭。返回关闭函数。
export function popover(anchor, content, container) {
  const el = h('div', { class: 'popover', role: 'dialog' }, content);
  container.append(el);
  const box = container.getBoundingClientRect();
  const a = anchor.getBoundingClientRect();
  const left = Math.min(a.left - box.left, Math.max(0, box.width - el.offsetWidth));
  Object.assign(el.style, { left: `${left}px`, top: `${a.bottom - box.top + 8}px` });

  const close = () => {
    el.remove();
    document.removeEventListener('pointerdown', onDown, true);
    document.removeEventListener('keydown', onKey, true);
  };
  const onDown = (e) => {
    if (!el.contains(e.target) && !anchor.contains(e.target)) close();
  };
  const onKey = (e) => {
    if (e.key === 'Escape') {
      close();
      anchor.focus();
    }
  };
  document.addEventListener('pointerdown', onDown, true);
  document.addEventListener('keydown', onKey, true);
  return close;
}

export function emptyState(title, detail) {
  return h('div', { class: 'empty' }, h('b', { text: title }), detail ? h('span', { text: detail }) : null);
}

// niceStep 给坐标轴挑一个 1/2/2.5/5×10^n 的刻度间隔。
export function niceStep(range, ticks) {
  const raw = range / Math.max(1, ticks);
  const mag = 10 ** Math.floor(Math.log10(raw));
  const norm = raw / mag;
  const nice = norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 2.5 ? 2.5 : norm <= 5 ? 5 : 10;
  return nice * mag;
}
