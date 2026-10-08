// 控制台入口:哈希路由与外框。每个页面是一个模块,导出 mount(view, ctx),
// 可返回一个清理函数(停掉定时器、中止请求),切页时调用。
import { api, h, emptyState } from './lib.js';
import * as overviewPage from './overview.js';
import * as catalogPage from './catalog.js';
import * as historyPage from './history.js';
import * as rulesPage from './rules.js';
import * as logsPage from './logs.js';

const pages = {
  overview: overviewPage,
  catalog: catalogPage,
  history: historyPage,
  rules: rulesPage,
  logs: logsPage,
};
const defaultRoute = 'overview';

const view = document.getElementById('view');
let cleanup = null;
let meta = null;

function parseHash() {
  const raw = location.hash.replace(/^#\/?/, '');
  const [name, query = ''] = raw.split('?');
  return { name: pages[name] ? name : defaultRoute, params: new URLSearchParams(query) };
}

// setParams 只改地址栏里的查询参数,不重新挂载页面:筛选条件写进 URL,
// 是为了刷新、收藏与转发链接都能回到同一个视图。
function setParams(params) {
  const { name } = parseHash();
  const q = params.toString();
  history.replaceState(null, '', `#/${name}${q ? '?' + q : ''}`);
}

async function render() {
  const { name, params } = parseHash();
  if (cleanup) {
    try {
      cleanup();
    } catch (err) {
      console.error('页面清理失败', err);
    }
    cleanup = null;
  }
  for (const a of document.querySelectorAll('.nav a')) {
    if (a.dataset.route === name) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  }
  view.replaceChildren();
  try {
    if (!meta) meta = await api('/api/meta');
    cleanup = pages[name].mount(view, { meta, params, setParams }) || null;
  } catch (err) {
    view.replaceChildren(emptyState('页面加载失败', err.message));
  }
}

// 侧栏的运行状态每 15 秒取一次,倒计时每秒按手上的那份数据重算,不必每秒请求。
const STATUS_MS = 15000;
let status = null;
let statusErr = '';

async function pollStatus() {
  try {
    status = await api('/api/status');
    statusErr = '';
  } catch (err) {
    statusErr = err.message;
  }
  drawStatus();
  setTimeout(pollStatus, STATUS_MS);
}

function drawStatus() {
  const el = document.getElementById('side-live');
  if (!status && !statusErr) return;
  el.hidden = false;
  overviewPage.sideStatus(el, status, meta, statusErr);
}

async function init() {
  window.addEventListener('hashchange', render);
  await render();
  if (meta) {
    document.getElementById('version').textContent = meta.version;
    if (meta.auth) document.getElementById('logout').hidden = false;
    pollStatus();
    setInterval(drawStatus, 1000);
  }
}

init().catch((err) => {
  view.replaceChildren(h('div', { class: 'empty' }, h('b', { text: '控制台启动失败' }), h('span', { text: err.message })));
});
