// 历史价格:按地区、分类与规格筛出配置,看每个配置历次上架的价格走势。
// 已下架的配置照样可查——这正是历史档案存在的理由。
import {
  api, h, s, icon, emptyState, popover, debounce, niceStep,
  fmtPrice, fmtAmount, fmtDate, fmtDateTime, fmtDuration, fmtCount, toDate,
} from './lib.js';

const DIMS = [
  { key: 'model', label: '机型', option: 'models' },
  { key: 'chip', label: '芯片', option: 'chips' },
  { key: 'memory', label: '内存', option: 'memory' },
  { key: 'storage', label: '存储', option: 'storage' },
];
const DAY = 86400000;

// 容量维度的取值是小写 slug(48gb),展示时还原成常见写法。
const cap = (v) => (v ? v.replace(/(\d)(gb|tb)$/i, (_, d, u) => d + u.toUpperCase()) : '');

function specParts(g) {
  return [g.memory && cap(g.memory), g.storage && cap(g.storage), g.nano && '纳米纹理'].filter(Boolean);
}

function saleEnd(sale, now) {
  return sale.delisted_at ? toDate(sale.delisted_at).getTime() : now;
}

export function mount(view, { meta, params, setParams }) {
  if (!meta.history_enabled) {
    view.append(emptyState('历史档案未开启', '配置里 history.enabled 为 false,没有可查的记录。'));
    return null;
  }

  const allCategories = [...meta.categories, ...meta.archive_only];
  const st = {
    region: meta.regions.includes(params.get('region')) ? params.get('region') : meta.regions[0],
    category: allCategories.includes(params.get('category')) ? params.get('category') : allCategories[0],
    status: ['on', 'off'].includes(params.get('status')) ? params.get('status') : 'all',
    q: params.get('q') || '',
    sel: params.get('sel') || '',
    range: params.get('range') === '90d' ? '90d' : 'all',
    dims: Object.fromEntries(DIMS.map((d) => [d.key, (params.get(d.key) || '').split(',').filter(Boolean)])),
  };
  let data = null;
  let ctrl = null;
  let closePop = null;

  const sub = h('p', { text: '正在读取档案…' });
  const filters = h('section', { class: 'card filters', 'aria-label': '筛选' });
  const listEl = h('div', { class: 'hist-list' });
  const detailEl = h('article', { class: 'card hist-detail', 'aria-live': 'polite' });
  const body = h('section', { class: 'hist' }, listEl, detailEl);
  view.append(
    h('header', { class: 'page-head' }, h('div', null, h('h1', { text: '历史价格' }), sub)),
    filters, body,
  );

  function syncURL() {
    const p = new URLSearchParams();
    p.set('region', st.region);
    p.set('category', st.category);
    for (const d of DIMS) if (st.dims[d.key].length) p.set(d.key, st.dims[d.key].join(','));
    if (st.status !== 'all') p.set('status', st.status);
    if (st.q) p.set('q', st.q);
    if (st.sel) p.set('sel', st.sel);
    if (st.range !== 'all') p.set('range', st.range);
    setParams(p);
  }

  function query() {
    const p = new URLSearchParams({ region: st.region, category: st.category, status: st.status });
    for (const d of DIMS) if (st.dims[d.key].length) p.set(d.key, st.dims[d.key].join(','));
    if (st.q) p.set('q', st.q);
    return p;
  }

  // 筛选栏只在挂载时画一次,加载完只换掉条件标签与状态按钮:整栏重绘会让正在输入的
  // 搜索框掉字,也会让「添加条件」浮层跟着消失,勾一个取值就得重新点开一次。
  async function load() {
    ctrl?.abort();
    ctrl = new AbortController();
    listEl.setAttribute('aria-busy', 'true');
    try {
      data = await api('/api/history?' + query(), { signal: ctrl.signal });
    } catch (err) {
      if (err.name === 'AbortError') return;
      data = null;
      listEl.replaceChildren(emptyState('读取失败', err.message));
      detailEl.replaceChildren();
      return;
    } finally {
      listEl.removeAttribute('aria-busy');
    }
    if (!data.groups.some((g) => g.key === st.sel)) st.sel = data.groups[0]?.key || '';
    syncURL();
    renderHead();
    syncFilters();
    renderList();
    renderDetail();
  }

  function renderHead() {
    if (!data.since) {
      sub.textContent = '档案还没有记录:监控跑完第一轮后才会生成。';
      return;
    }
    sub.textContent = `档案始于 ${fmtDate(data.since, { year: true })},共 ${fmtCount(data.total_sales)} 次售卖。已下架的配置同样可以查。`;
  }

  function toggle(key, value) {
    const list = st.dims[key];
    const i = list.indexOf(value);
    if (i >= 0) list.splice(i, 1);
    else list.push(value);
    st.sel = '';
    load();
  }

  function renderFilters() {
    const regionSel = h('select', { class: 'select', id: 'f-region' },
      meta.regions.map((r) => h('option', { value: r, selected: r === st.region }, r)));
    regionSel.addEventListener('change', () => {
      st.region = regionSel.value;
      st.sel = '';
      load();
    });
    const catSel = h('select', { class: 'select', id: 'f-category' },
      allCategories.map((c) => h('option', { value: c, selected: c === st.category },
        meta.archive_only.includes(c) ? `${c}(仅归档)` : c)));
    catSel.addEventListener('change', () => {
      st.category = catSel.value;
      for (const d of DIMS) st.dims[d.key] = [];
      st.sel = '';
      load();
    });

    const chips = chipButtons();
    const addBtn = h('button', { class: 'chip-add', type: 'button', 'aria-haspopup': 'dialog' }, '+ 添加条件');
    addBtn.addEventListener('click', () => {
      if (closePop) {
        closePop();
        closePop = null;
        return;
      }
      closePop = popover(addBtn, optionPanel(), filters);
    });

    const seg = h('div', { class: 'seg', role: 'group', 'aria-label': '在售状态' },
      [['all', '全部'], ['on', '在售'], ['off', '已下架']].map(([v, label]) =>
        h('button', {
          type: 'button', 'aria-pressed': String(st.status === v), 'data-value': v,
          onclick: () => {
            st.status = v;
            load();
          },
        }, label)));

    const search = h('input', {
      class: 'input', id: 'f-q', type: 'search', placeholder: '标题关键词或部件号', value: st.q,
    });
    search.addEventListener('input', debounce(() => {
      st.q = search.value.trim();
      load();
    }, 300));

    filters.replaceChildren(
      h('div', { class: 'field' }, h('label', { for: 'f-region', text: '地区' }), regionSel),
      h('div', { class: 'field' }, h('label', { for: 'f-category', text: '分类' }), catSel),
      h('div', { class: 'field' }, h('span', { text: '规格' }), h('div', { class: 'spec' }, chips, addBtn)),
      h('div', { class: 'field push' }, h('span', { text: '状态' }), seg),
      h('div', { class: 'field search' }, h('label', { for: 'f-q', text: '搜索' }), search),
    );
  }

  function syncFilters() {
    const add = filters.querySelector('.chip-add');
    filters.querySelectorAll('.spec .chipx').forEach((c) => c.remove());
    add?.before(...chipButtons());
    filters.querySelectorAll('.seg button').forEach((b) => {
      b.setAttribute('aria-pressed', String(b.dataset.value === st.status));
    });
  }

  function chipButtons() {
    return DIMS.flatMap((d) => st.dims[d.key].map((v) => {
      const label = `${d.label} ${d.key === 'memory' || d.key === 'storage' ? cap(v) : v}`;
      return h('button', {
        class: 'chipx', type: 'button', 'aria-label': `移除条件 ${label}`, onclick: () => toggle(d.key, v),
      }, label, icon('close', 14));
    }));
  }

  function optionPanel() {
    const panel = h('div', { class: 'opt-panel' });
    const draw = () => {
      const sections = DIMS.map((d) => {
        const opts = data?.options?.[d.option] || [];
        if (!opts.length) return null;
        return h('div', null, h('h3', { text: d.label }), h('div', { class: 'opts' }, opts.map((o) => {
          const on = st.dims[d.key].includes(o.value);
          return h('button', {
            class: 'opt', type: 'button', 'aria-pressed': String(on),
            onclick: () => {
              const list = st.dims[d.key];
              if (on) list.splice(list.indexOf(o.value), 1);
              else list.push(o.value);
              st.sel = '';
              draw();
              reloadSoon();
            },
          }, d.key === 'memory' || d.key === 'storage' ? cap(o.value) : o.value, h('span', { class: 'c', text: o.count }));
        })));
      }).filter(Boolean);
      panel.replaceChildren(...(sections.length ? sections
        : [h('p', { class: 'muted', text: '这个范围里还没有可选的规格。' })]));
    };
    draw();
    return panel;
  }

  // 连续勾选几个取值时合并成一次请求。
  const reloadSoon = debounce(load, 150);

  function renderList() {
    const groups = data.groups;
    const sales = groups.reduce((n, g) => n + g.sales.length, 0);
    const items = [
      h('div', { class: 'meta' },
        h('span', { text: `${fmtCount(groups.length)} 个配置 · ${fmtCount(sales)} 次售卖` }),
        h('span', { text: '按最近上架' })),
    ];
    if (!groups.length) {
      items.push(emptyState(data.since ? '没有匹配的配置' : '档案还是空的',
        data.since ? '换个条件试试,或者清掉一些规格。' : '监控跑完第一轮后就会有记录。'));
    }
    for (const g of groups) {
      const last = g.sales[g.sales.length - 1];
      const count = g.on_sale || !last.delisted_at
        ? `${g.sales.length} 次售卖`
        : `${g.sales.length} 次 · 最近 ${fmtDate(last.delisted_at)} 下架`;
      const btn = h('button', {
        class: 'grp', type: 'button', 'aria-current': String(g.key === st.sel),
        onclick: () => {
          st.sel = g.key;
          syncURL();
          body.classList.add('show-detail');
          view.classList.add('detail-open');
          scrollTo(0, 0);
          for (const b of listEl.querySelectorAll('.grp')) b.setAttribute('aria-current', String(b === btn));
          renderDetail();
        },
      },
      h('div', { class: 'top' },
        h('span', { class: 'name', text: g.title }),
        h('span', { class: ['tag', g.on_sale ? 'k-ok' : 'k-mute'], text: g.on_sale ? '在售' : '已下架' })),
      h('span', { class: 'spec', text: specParts(g).join(' · ') || g.chip || g.category }),
      h('div', { class: 'bottom' },
        h('span', { text: count }),
        h('span', { class: 'num', text: g.low === g.high ? fmtPrice(g.low, g.symbol) : `${fmtPrice(g.low, g.symbol)} – ${fmtAmount(g.high)}` })));
      items.push(btn);
    }
    if (data.truncated) items.push(h('p', { class: 'note info', text: '配置太多,只列出了最近的 300 个。加几个规格条件缩小范围。' }));
    if (data.unknown_memory > 0 && st.dims.memory.length) {
      items.push(h('p', { class: 'note', text: `另有 ${data.unknown_memory} 次售卖缺少内存维度,无法判断是否符合内存条件。开启 http.fill_missing_memory 后,新的记录会自动补齐。` }));
    }
    if (data.bad_lines > 0) {
      items.push(h('p', { class: 'note', text: `档案里有 ${data.bad_lines} 行无法解析,已跳过。` }));
    }
    listEl.replaceChildren(...items);
  }

  let resizeObs = null;

  function renderDetail() {
    resizeObs?.disconnect();
    const g = data?.groups.find((x) => x.key === st.sel);
    if (!g) {
      detailEl.replaceChildren(emptyState('选一个配置', '左侧列表里的每一行是同一配置的全部售卖。'));
      return;
    }
    const now = Date.now();
    const last = g.sales[g.sales.length - 1];

    const back = h('button', {
      class: 'btn back', type: 'button', onclick: () => {
        body.classList.remove('show-detail');
        view.classList.remove('detail-open');
      },
    }, icon('back', 16), '全部配置');

    const specLine = [
      g.chip,
      g.cpu_cores && `${g.cpu_cores} 核 CPU`,
      g.gpu_cores && `${g.gpu_cores} 核 GPU`,
      g.memory && `${cap(g.memory)} 内存`,
      g.storage && `${cap(g.storage)} 存储`,
      g.nano && '纳米纹理',
    ].filter(Boolean).join(' · ');

    const head = h('div', { class: 'detail-head' },
      h('div', null,
        h('div', { class: 'tags' },
          h('span', { class: ['tag', g.on_sale ? 'k-ok' : 'k-mute'] }, h('span', { class: 'dot' }), g.on_sale ? '在售' : '已下架'),
          h('span', { class: 'tag k-mute mono', text: `${g.region}/${g.category}` })),
        h('h2', { text: g.title }),
        specLine ? h('p', { text: specLine }) : null),
      g.on_sale && last.url
        ? h('a', { class: 'btn primary', href: last.url, target: '_blank', rel: 'noopener noreferrer' }, '去官网看看', icon('external', 14))
        : null);

    detailEl.replaceChildren(back, head, stats(g, now), chart(g, now), salesTable(g, now));
  }

  function stats(g, now) {
    const lowAt = firstAt(g, g.low);
    const durations = g.sales.map((x) => saleEnd(x, now) - toDate(x.listed_at).getTime()).sort((a, b) => a - b);
    const median = durations[Math.floor(durations.length / 2)];
    const firstListed = toDate(g.sales[0].listed_at).getTime();
    const lastListed = toDate(g.sales[g.sales.length - 1].listed_at).getTime();
    const every = g.sales.length > 1 ? Math.round((lastListed - firstListed) / DAY / (g.sales.length - 1)) : 0;

    const stat = (k, v, d, good) => h('div', { class: 'stat' },
      h('span', { class: 'k', text: k }), h('span', { class: 'v num', text: v }),
      h('span', { class: ['d', good && 'good'], text: d }));
    return h('div', { class: 'stats' },
      stat(g.on_sale ? '现价' : '最后售价', fmtPrice(g.current, g.symbol),
        g.current === g.low ? '与历史最低持平' : `比历史最低高 ${fmtPrice(g.current - g.low, g.symbol)}`,
        g.current === g.low),
      stat('历史最低', fmtPrice(g.low, g.symbol),
        (lowAt ? `${fmtDate(lowAt)} 首次出现` : '') + (g.high !== g.low ? ` · 最高 ${fmtAmount(g.high)}` : '')),
      stat('上架次数', `${g.sales.length} 次`, every > 0 ? `平均每 ${every} 天一次` : '目前只有这一次'),
      stat('每次在架', `约 ${fmtDuration(median).replace(/ \d+ (时|分)$/, '')}`,
        `中位数 · 最长 ${fmtDuration(durations[durations.length - 1])}`));
  }

  function chart(g, now) {
    const plot = h('div', { class: 'plot' });
    const rangeSeg = h('span', { class: 'seg', role: 'group', 'aria-label': '时间范围' },
      [['90d', '近 3 个月'], ['all', '全部']].map(([v, label]) => h('button', {
        type: 'button', 'aria-pressed': String(st.range === v),
        onclick: () => {
          st.range = v;
          syncURL();
          renderDetail();
        },
      }, label)));
    const fig = h('figure', { class: 'chart' },
      h('figcaption', null,
        h('b', { text: `价格走势${g.symbol.trim() ? `(${g.symbol.trim()})` : ''}` }),
        h('span', { class: 'legend' },
          h('span', null, h('span', { class: 'sw-band' }), '在售期间'),
          h('span', null, h('span', { class: 'sw-low' }), '历史最低'),
          rangeSeg)),
      plot);

    let lastWidth = 0;
    resizeObs = new ResizeObserver(() => {
      const w = plot.clientWidth;
      if (w && Math.abs(w - lastWidth) > 4) {
        lastWidth = w;
        drawChart(plot, g, now, st.range, w);
      }
    });
    resizeObs.observe(plot);
    return fig;
  }

  function salesTable(g, now) {
    const rows = [...g.sales].reverse().map((x) => {
      const end = saleEnd(x, now);
      let dur = fmtDuration(end - toDate(x.listed_at).getTime());
      // 近似时刻只知道「不晚于」:上架近似则时长只会被低估,下架近似则只会被高估,两头都近似就说不准。
      if (x.listed_approx && x.delisted_approx) dur = '未知';
      else if (x.listed_approx) dur = '≥' + dur;
      else if (x.delisted_approx) dur = '≤' + dur;
      const prices = x.prices.map((p, i) => (i === 0 ? fmtPrice(p.cents, g.symbol) : fmtAmount(p.cents))).join(' → ');
      return h('div', { class: 'row' },
        h('span', { class: 'mono', text: (x.listed_approx ? '≤' : '') + fmtDateTime(x.listed_at) }),
        h('span', { class: 'mono muted', text: x.delisted_at ? (x.delisted_approx ? '≤' : '') + fmtDateTime(x.delisted_at) : '在售' }),
        h('span', { text: dur }),
        h('span', { class: 'num', text: prices }),
        x.url && !x.delisted_at
          ? h('a', { class: 'mono', href: x.url, target: '_blank', rel: 'noopener noreferrer', text: x.part_number })
          : h('span', { class: 'mono', text: x.part_number }));
    });
    const approx = g.sales.some((x) => x.listed_approx || x.delisted_approx);
    return h('div', { class: 'sales' },
      h('div', { class: 'row head' }, ['上架', '下架', '在架', '价格变化', '部件号'].map((t) => h('span', { text: t }))),
      rows,
      approx ? h('p', { class: 'foot', text: '带 ≤ 的时刻只知道「不晚于」:建档时商品已在架,或是在程序停止期间下架、事后对账补记。' }) : null);
  }

  // 首次加载
  renderFilters();
  load();

  return () => {
    view.classList.remove('detail-open');
    ctrl?.abort();
    resizeObs?.disconnect();
    closePop?.();
  };
}

function firstAt(g, cents) {
  for (const x of g.sales) for (const p of x.prices) if (p.cents === cents) return p.at;
  return null;
}

// drawChart 画阶梯价格线:每次售卖一段,售卖之间留白;浅色竖带标出在售期间。
function drawChart(plot, g, now, range, width) {
  const height = width < 560 ? 200 : 280;
  const m = { l: 56, r: 20, t: 20, b: 30 };
  const iw = width - m.l - m.r;
  const ih = height - m.t - m.b;

  const first = Math.min(...g.sales.map((x) => toDate(x.listed_at).getTime()));
  let t0 = range === '90d' ? now - 90 * DAY : first;
  let t1 = now;
  if (t1 - t0 < 2 * DAY) t0 = t1 - 2 * DAY;
  const padT = (t1 - t0) * 0.02;
  t0 -= padT;
  t1 += padT;

  const visible = g.sales.filter((x) => saleEnd(x, now) >= t0);
  const cents = visible.flatMap((x) => x.prices.map((p) => p.cents));
  if (!cents.length) {
    plot.replaceChildren(emptyState('这段时间里没有售卖', '切到「全部」看完整走势。'));
    return;
  }
  const lo = Math.min(...cents);
  const hi = Math.max(...cents);
  const spread = Math.max(hi - lo, hi * 0.04);
  const step = niceStep(spread * 1.4, 4);
  const y0 = Math.floor((lo - spread * 0.2) / step) * step;
  const y1 = Math.ceil((hi + spread * 0.2) / step) * step;

  const x = (t) => m.l + ((Math.max(t0, Math.min(t1, t)) - t0) / (t1 - t0)) * iw;
  const y = (c) => m.t + (1 - (c - y0) / (y1 - y0)) * ih;
  const r1 = (v) => Math.round(v * 10) / 10;

  const nodes = [];
  // 在售竖带
  for (const sale of visible) {
    const a = x(toDate(sale.listed_at).getTime());
    const b = x(saleEnd(sale, now));
    nodes.push(s('rect', { class: 'band', x: r1(a), y: m.t, width: r1(Math.max(3, b - a)), height: ih }));
  }
  // 横向网格与价格刻度
  for (let v = y0; v <= y1 + 1e-6; v += step) {
    nodes.push(s('line', { class: v === y0 ? 'baseline' : 'gridline', x1: m.l, x2: width - m.r, y1: r1(y(v)), y2: r1(y(v)) }));
    nodes.push(s('text', { x: m.l - 8, y: r1(y(v)) + 4, 'text-anchor': 'end' }, fmtAmount(Math.round(v))));
  }
  // 时间刻度:跨度够长按月,否则按天
  const spanDays = (t1 - t0) / DAY;
  const ticks = [];
  if (spanDays > 50) {
    const d = new Date(t0);
    d.setDate(1);
    d.setHours(0, 0, 0, 0);
    d.setMonth(d.getMonth() + 1);
    const every = spanDays > 400 ? 3 : spanDays > 200 ? 2 : 1;
    for (; d.getTime() <= t1; d.setMonth(d.getMonth() + every)) {
      ticks.push([d.getTime(), d.getMonth() === 0 ? `${d.getFullYear()}年1月` : `${d.getMonth() + 1}月`]);
    }
  } else {
    const every = Math.max(1, Math.ceil(spanDays / Math.max(2, Math.floor(iw / 70))));
    const d = new Date(t0);
    d.setHours(0, 0, 0, 0);
    d.setDate(d.getDate() + 1);
    for (; d.getTime() <= t1; d.setDate(d.getDate() + every)) ticks.push([d.getTime(), fmtDate(d)]);
  }
  for (const [t, label] of ticks) {
    nodes.push(s('text', { x: r1(x(t)), y: height - 8, 'text-anchor': 'middle' }, label));
  }
  // 历史最低
  nodes.push(s('line', { class: 'lowline', x1: m.l, x2: width - m.r, y1: r1(y(g.low)), y2: r1(y(g.low)) }));
  // 标签放在线的上方、让开右端:现价圆点常常就落在最低价那条线的最右头。
  nodes.push(s('text', { class: 'lowlabel', x: width - m.r - 18, y: r1(y(g.low)) - 6, 'text-anchor': 'end' }, `最低 ${fmtAmount(g.low)}`));

  // 阶梯线与端点
  const deltas = [];
  for (const sale of visible) {
    const start = toDate(sale.listed_at).getTime();
    const end = saleEnd(sale, now);
    let d = `M${r1(x(start))} ${r1(y(sale.prices[0].cents))}`;
    for (let i = 1; i < sale.prices.length; i++) {
      const at = toDate(sale.prices[i].at).getTime();
      d += `H${r1(x(at))}V${r1(y(sale.prices[i].cents))}`;
      deltas.push({ at, from: sale.prices[i - 1].cents, to: sale.prices[i].cents });
    }
    d += `H${r1(Math.max(x(end), x(start) + 1))}`;
    nodes.push(s('path', { class: 'step', d }));
    nodes.push(s('circle', { class: 'start', cx: r1(x(start)), cy: r1(y(sale.prices[0].cents)), r: 4 }));
    const lastC = sale.prices[sale.prices.length - 1].cents;
    if (sale.delisted_at) {
      nodes.push(s('circle', { class: 'end', cx: r1(x(end)), cy: r1(y(lastC)), r: 3 }));
    } else {
      nodes.push(s('circle', { class: 'now-halo', cx: r1(x(end)), cy: r1(y(lastC)), r: 9 }));
      nodes.push(s('circle', { class: 'now', cx: r1(x(end)), cy: r1(y(lastC)), r: 4.5 }));
    }
  }
  for (const dl of deltas.slice(-8)) {
    const diff = dl.to - dl.from;
    nodes.push(s('text', {
      class: ['delta', diff > 0 && 'up'], x: r1(x(dl.at) + 6), y: r1((y(dl.from) + y(dl.to)) / 2 + 4),
    }, (diff > 0 ? '+' : '−') + fmtAmount(Math.abs(diff))));
  }

  const guide = s('line', { class: 'guide', y1: m.t, y2: m.t + ih, visibility: 'hidden' });
  const overlay = s('rect', { x: m.l, y: m.t, width: iw, height: ih, fill: 'transparent' });
  const svg = s('svg', {
    viewBox: `0 0 ${width} ${height}`, width, height, role: 'img',
    'aria-label': `价格走势:${g.sales.length} 次上架,最低 ${fmtPrice(g.low, g.symbol)},最高 ${fmtPrice(g.high, g.symbol)}`,
  }, nodes, guide, overlay);
  const tip = h('div', { class: 'tip', hidden: true });

  // 悬停读数:找出这一时刻在售的那次售卖以及当时的价格。
  overlay.addEventListener('pointermove', (e) => {
    const rect = svg.getBoundingClientRect();
    const px = ((e.clientX - rect.left) / rect.width) * width;
    const t = t0 + ((px - m.l) / iw) * (t1 - t0);
    const sale = visible.find((v) => toDate(v.listed_at).getTime() <= t && t <= saleEnd(v, now));
    guide.setAttribute('x1', r1(px));
    guide.setAttribute('x2', r1(px));
    guide.setAttribute('visibility', 'visible');
    let price = null;
    if (sale) {
      for (const p of sale.prices) if (toDate(p.at).getTime() <= t || p === sale.prices[0]) price = p.cents;
    }
    tip.replaceChildren(
      h('div', { text: fmtDateTime(t) }),
      price !== null ? h('div', { class: 'num', text: fmtPrice(price, g.symbol) }) : h('div', { text: '未上架' }));
    tip.hidden = false;
    Object.assign(tip.style, {
      left: `${(px / width) * 100}%`,
      top: `${((price !== null ? y(price) : m.t + ih / 2) / height) * 100}%`,
    });
  });
  overlay.addEventListener('pointerleave', () => {
    guide.setAttribute('visibility', 'hidden');
    tip.hidden = true;
  });

  plot.replaceChildren(svg, tip);
}
