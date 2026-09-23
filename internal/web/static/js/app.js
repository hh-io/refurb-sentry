// 控制台入口:哈希路由与外框。每个页面是一个模块,导出 mount(view, ctx),
// 可返回一个清理函数(停掉定时器、中止请求),切页时调用。
import { api, h, emptyState } from './lib.js';
import * as historyPage from './history.js';

const pages = {
  history: historyPage,
};
const defaultRoute = 'history';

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

async function init() {
  window.addEventListener('hashchange', render);
  await render();
  if (meta) {
    document.getElementById('version').textContent = meta.version;
    if (meta.auth) document.getElementById('logout').hidden = false;
  }
}

init().catch((err) => {
  view.replaceChildren(h('div', { class: 'empty' }, h('b', { text: '控制台启动失败' }), h('span', { text: err.message })));
});
