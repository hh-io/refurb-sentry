// 价格:按机型看翻新价、走势与全部配置,右侧的提醒条件同时就是配置表的筛选。
//
// 「看到的」就是「会通知的」:表格里哪些配置符合条件、命中几件、写进配置文件的规则原文,
// 全部取自 /api/rules/preview 与 /api/rules/diff,也就是规则引擎本身的结论,前端不另写匹配。
// 候选值不只取当前在架的:想要的配置往往正是没货的那个,所以容量列出常见档位,芯片可以手输。
import { api, h, icon, emptyState, toast, debounce, fmtPrice, fmtCount, fmtAgo } from './lib.js';
import {
  K, useKeys, fmtCap, fmtSize, gbOf, fmtGB, capacityOptions,
  groupLabel, groupRank, normalizeChip, blankConds, hasConds, toRule, fromRule,
} from './spec.js';
import { trendChart } from './trend.js';

const REFRESH_MS = 60000;
// 这几个维度由专门的字段表达(尺寸、内存、存储)或决定了机型本身,不进「更多条件」。
const structured = (key) => key === 'chips' || [K.model, K.size, K.memory, K.storage].includes(key);
const EVENT_LABELS = { listed: '上架', price_drop: '降价', delisted: '下架' };

function buildModels(spus) {
  const byKey = new Map();
  for (const spu of spus) {
    const key = `${spu.scope}|${spu.model}`;
    let m = byKey.get(key);
    if (!m) {
      m = {
        key, scope: spu.scope, region: spu.region, category: spu.category, model: spu.model,
        label: spu.model ? spu.label : '未归类', symbol: spu.symbol, archiveOnly: spu.archive_only,
        spus: [], inStock: 0, low: 0,
      };
      byKey.set(key, m);
    }
    m.spus.push(spu);
    m.inStock += spu.in_stock;
    if (spu.in_stock && (!m.low || spu.low < m.low)) m.low = spu.low;
  }
  const out = [...byKey.values()];
  // 服务端已按机型次序排好,这里只在外面套一层分组,稳定排序保留组内次序。
  return out.map((m, i) => ({ m, i }))
    .sort((a, b) => a.m.scope.localeCompare(b.m.scope) ||
      groupRank(a.m.category, a.m.model) - groupRank(b.m.category, b.m.model) || a.i - b.i)
    .map((x) => x.m);
}

export function mount(view, { meta, params, setParams }) {
  let data = null;
  let rules = null;
  let models = [];
  let model = null;
  let pv = null;
  let diff = null;
  let saving = false;
  let stopped = false;
  let timer = null;
  const st = {
    model: params.get('m') || '',
    size: params.get('size') || '',
    stock: params.get('stock') === 'on' ? 'on' : 'all',
    only: false,
    conds: blankConds(),
    name: '',
    edit: params.has('edit') ? Number(params.get('edit')) : null,
    notes: [],
    chipDraft: '',
  };

  const sub = h('p', { text: '正在读取…' });
  const listEl = h('nav', { class: 'models', 'aria-label': '机型' });
  const mainEl = h('section', { class: 'pmain' });
  const panelEl = h('aside', { class: 'card alert-panel', 'aria-label': '提醒条件' });
  view.append(
    h('header', { class: 'page-head' }, h('div', null, h('h1', { text: '价格' }), sub)),
    h('div', { class: 'prices' }, listEl, mainEl, panelEl),
  );

  const multiRegion = () => new Set(models.map((m) => m.region)).size > 1;
  const sizes = () => model.spus.map((x) => x.size).filter(Boolean);
  const viewSPUs = () => model.spus.filter((x) => !st.size || x.size === st.size);
  const allSKUs = () => model.spus.flatMap((spu) => spu.skus.map((sku) => ({ ...sku, size: spu.size })));
  const matched = () => new Set(pv && !pv.error ? pv.skus : []);
  const filtering = () => hasConds(st.conds);

  function syncURL() {
    const p = new URLSearchParams();
    if (model) p.set('m', model.key);
    if (st.size) p.set('size', st.size);
    if (st.stock === 'on') p.set('stock', 'on');
    if (st.edit !== null) p.set('edit', String(st.edit));
    setParams(p);
  }

  async function load() {
    clearTimeout(timer);
    try {
      [data, rules] = await Promise.all([api('/api/catalog'), api('/api/rules')]);
    } catch (err) {
      if (!data) view.replaceChildren(emptyState('读取价格失败', err.message));
      return;
    } finally {
      if (!stopped) timer = setTimeout(load, REFRESH_MS);
    }
    if (stopped) return;
    useKeys(data.keys);
    models = buildModels(data.spus);
    const first = !model;
    if (first && st.edit !== null) openEdit(st.edit);
    model = models.find((m) => m.key === st.model) || models.find((m) => m.inStock > 0) || models[0] || null;
    st.model = model ? model.key : '';
    if (model && st.size && !sizes().includes(st.size)) st.size = '';
    renderAll(first);
  }

  // openEdit 把一条已有规则读进条件面板。读不了的规则不该走到这里(提醒页会改链到高级编辑),
  // 走到了就说明白,而不是悄悄丢掉读不懂的条件。
  function openEdit(idx) {
    const r = rules.rules[idx];
    if (!r) {
      st.edit = null;
      toast('要编辑的规则不存在,可能已被删除', { bad: true });
      return;
    }
    const parsed = fromRule(r.rule, meta.regions);
    if (!parsed.ok) {
      st.edit = null;
      toast(`这条规则${parsed.reason},请到高级编辑里修改`, { bad: true });
      return;
    }
    st.model = `${parsed.region}/${parsed.category}|${parsed.model}`;
    st.conds = parsed.conds;
    st.notes = parsed.notes;
    st.name = r.rule.name;
    st.size = '';
  }

  function resetConds() {
    st.conds = blankConds();
    st.name = '';
    st.edit = null;
    st.notes = [];
    st.chipDraft = '';
    pv = null;
    diff = null;
  }

  function renderAll(withPanel = true) {
    if (!model) {
      sub.textContent = '还没有数据:监控跑完第一轮后才会有。';
      listEl.replaceChildren();
      mainEl.replaceChildren(h('div', { class: 'card' }, emptyState('还没有商品', '等第一轮抓取完成后再来看。')));
      panelEl.replaceChildren();
      return;
    }
    const total = models.reduce((n, m) => n + m.inStock, 0);
    sub.textContent = `官网翻新店当前在架 ${fmtCount(total)} 件。选一个机型看价格与全部配置,在右侧设好条件即可创建提醒。`;
    syncURL();
    renderList();
    renderMain();
    if (withPanel) renderPanel();
    refresh();
  }

  // ---------- 机型列表 ----------

  function renderList() {
    const items = [];
    let lastGroup = '';
    for (const m of models) {
      const g = (multiRegion() ? m.region + ' · ' : '') + groupLabel(m.category, m.model);
      if (g !== lastGroup) {
        items.push(h('div', { class: 'mgroup', text: g }));
        lastGroup = g;
      }
      items.push(h('button', {
        class: ['mitem', !m.inStock && 'out'], type: 'button', 'aria-current': String(m.key === model.key),
        onclick: () => {
          if (m.key === model.key) return;
          model = m;
          st.model = m.key;
          st.size = '';
          resetConds();
          renderAll();
        },
      },
      h('span', { class: 'n', text: m.label }),
      h('span', { class: 'p' }, m.inStock
        ? [h('span', { class: 'num', text: fmtPrice(m.low, m.symbol) }), ` 起 · ${m.inStock} 件`]
        : '暂无在架')));
    }
    listEl.replaceChildren(...items);
  }

  // ---------- 主区 ----------

  function renderMain() {
    const spus = viewSPUs();
    const inStock = spus.reduce((n, x) => n + x.in_stock, 0);
    const lows = spus.filter((x) => x.in_stock).map((x) => x.low);
    const head = h('div', { class: 'phead' },
      h('div', null,
        h('h2', { text: model.label }),
        h('p', { class: 'muted' }, inStock
          ? [`在架 ${inStock} 件 · 最低 `, h('b', { class: 'num', text: fmtPrice(Math.min(...lows), model.symbol) })]
          : '当前没有在架的配置')),
      sizes().length > 1 ? h('div', { class: 'seg', role: 'group', 'aria-label': '尺寸' },
        h('button', { type: 'button', 'aria-pressed': String(!st.size), onclick: () => { st.size = ''; renderAll(false); } }, '全部尺寸'),
        sizes().map((sz) => h('button', {
          type: 'button', 'aria-pressed': String(st.size === sz), onclick: () => { st.size = sz; renderAll(false); },
        }, fmtSize(sz)))) : null);
    mainEl.replaceChildren(...[head, renderTrend(), renderTable()].filter(Boolean));
  }

  function renderTrend() {
    if (!data.history_enabled) return null;
    const order = model.spus.map((x) => x.id);
    const series = viewSPUs().filter((x) => x.trend.length).map((x) => ({
      label: fmtSize(x.size), slot: Math.min(order.indexOf(x.id), 2), points: x.trend,
    }));
    if (!series.length) return null;
    const all = series.flatMap((x) => x.points);
    const best = all.reduce((a, b) => (b.low < a.low ? b : a));
    return h('section', { class: 'card trend-card' },
      h('div', { class: 'card-head' },
        h('h3', { text: '最低在架价走势' }),
        h('span', { class: 'muted' }, '近 90 天最低 ', h('b', { class: 'num', text: fmtPrice(best.low, model.symbol) }), ` · ${best.day.slice(5).replace('-', '/')}`)),
      trendChart(series, { symbol: model.symbol, width: mainEl.clientWidth - 24 }),
      h('p', { class: 'hint', text: '每天取当天在架过的最低标价;断开的地方是那几天一件都没有。数据源没有官方原价,只能是翻新价自己跟自己比。' }));
  }

  function renderTable() {
    const hits = matched();
    let skus = allSKUs().filter((x) => !st.size || x.size === st.size);
    if (st.stock === 'on') skus = skus.filter((x) => x.items.length);
    const shownAll = skus.length;
    if (st.only && filtering()) skus = skus.filter((x) => hits.has(x.key));

    // 按芯片 + 核心数分组:同一颗芯片的不同核心数是两种机器,分开列更好比。
    const groups = new Map();
    for (const sku of skus) {
      const k = [sku.chip, sku.cpu_cores, sku.gpu_cores].join('|');
      if (!groups.has(k)) groups.set(k, []);
      groups.get(k).push(sku);
    }
    const ordered = [...groups.entries()].sort((a, b) => {
      const [x, y] = [a[1][0], b[1][0]];
      return (x.chip || '~').localeCompare(y.chip || '~', 'en', { numeric: true }) || x.cpu_cores - y.cpu_cores || x.gpu_cores - y.gpu_cores;
    });

    const showSize = !st.size && sizes().length > 1;
    // 手表这类没有内存、存储的机型不留两列空的「—」。
    const caps = allSKUs().some((x) => x.memory || x.storage);
    const cols = caps ? 6 : 4;
    const rows = [];
    for (const [, list] of ordered) {
      const g = list[0];
      const cores = g.cpu_cores ? `${g.cpu_cores} 核 CPU · ${g.gpu_cores} 核 GPU` : '';
      if (g.chip || ordered.length > 1) {
        rows.push(h('tr', { class: 'grp-row' }, h('th', { colspan: cols, scope: 'colgroup' },
          h('span', { text: g.chip || '其他' }), cores ? h('span', { class: 'muted', text: cores }) : null)));
      }
      list.sort((a, b) => gbOf(a.memory) - gbOf(b.memory) || gbOf(a.storage) - gbOf(b.storage) || a.price - b.price);
      for (const sku of list) rows.push(skuRow(sku, hits, showSize, caps));
    }

    const on = skus.filter((x) => x.items.length).length;
    const tools = h('div', { class: 'card-head' },
      h('h3', null, '配置 ', h('span', { class: 'muted', text: filtering() && pv && !pv.error
        ? `符合条件 ${allSKUs().filter((x) => hits.has(x.key) && (!st.size || x.size === st.size)).length} / ${shownAll}`
        : `${shownAll} 个 · 在架 ${on}` })),
      h('div', { class: 'tools' },
        filtering() ? h('label', { class: 'check' },
          h('input', { type: 'checkbox', checked: st.only, onchange: (e) => { st.only = e.target.checked; renderMain(); } }),
          '只看符合条件的') : null,
        h('div', { class: 'seg sm', role: 'group', 'aria-label': '显示范围' },
          h('button', { type: 'button', 'aria-pressed': String(st.stock === 'all'), disabled: !data.history_enabled, title: data.history_enabled ? '' : '历史档案未开启,查不到已下架的配置', onclick: () => { st.stock = 'all'; renderAll(false); } }, '含已下架'),
          h('button', { type: 'button', 'aria-pressed': String(st.stock === 'on'), onclick: () => { st.stock = 'on'; renderAll(false); } }, '只看在架'))));

    const body = rows.length
      ? h('table', { class: ['skutable', caps && 'caps'] },
        h('thead', null, h('tr', null,
          caps ? [h('th', { scope: 'col', text: '内存' }), h('th', { scope: 'col', text: '存储' })] : null,
          h('th', { scope: 'col', class: 'col-extra', text: caps ? '其他' : '规格' }), h('th', { scope: 'col', class: 'r', text: '价格' }),
          h('th', { scope: 'col', text: '状态' }), h('th', { scope: 'col', class: 'r' }, h('span', { class: 'sr-only', text: '操作' })))),
        h('tbody', null, rows))
      : emptyState(st.only ? '没有符合条件的配置' : '没有配置', st.only ? '条件可能定得太严,或者这样的配置还没上架过。提醒照样可以创建,上架时会通知。' : '');
    return h('section', { class: 'card table-card', 'aria-live': 'polite' }, tools, body);
  }

  function skuRow(sku, hits, showSize, caps) {
    const stock = sku.items.length > 0;
    const hit = filtering() && hits.has(sku.key);
    // 其余维度(外观、手表的表壳材质等)原样列出:它们是规则能写进 dimensions 的区别,要让人看得见。
    const others = Object.entries(sku.dims).filter(([k, v]) => v && !structured(k)).map(([, v]) => fmtCap(v));
    const extra = [showSize ? fmtSize(sku.size) : '', ...others].filter(Boolean).join(' · ');
    let state;
    if (stock) state = h('span', { class: 'tag k-ok' }, h('span', { class: 'dot' }), sku.items.length > 1 ? `在架 ${sku.items.length}` : '在架');
    else state = h('span', { class: 'muted', text: sku.delisted_at ? `${fmtAgo(sku.delisted_at)}下架` : '已下架' });

    let low = null;
    if (sku.sales > 0) {
      if (stock && sku.price <= sku.low && sku.high > sku.low) low = h('small', { class: 'good', text: '史低' });
      else if (sku.low && sku.low < sku.price) low = h('small', { text: `史低 ${fmtPrice(sku.low, model.symbol)}` });
    }
    const hist = new URLSearchParams({ region: model.region, category: model.category, sel: sku.key });
    if (model.model) hist.set('model', model.model);
    const url = stock ? sku.url : '';
    return h('tr', { class: [filtering() && (hit ? 'hit' : 'miss'), !stock && 'out'] },
      caps ? h('td', { class: 'strong', text: fmtCap(sku.memory) || '—' }) : null,
      caps ? h('td', { class: 'strong', text: fmtCap(sku.storage) || '—' }) : null,
      h('td', { class: 'col-extra' }, h('div', { class: 'extra' },
        h('span', { text: extra }),
        sku.nano ? h('span', { class: 'tag k-mute', text: '纳米纹理' }) : null,
        sku.rules.length ? h('span', { class: 'tag k-listed', title: sku.rules.join('\n'), text: `提醒中 · ${sku.rules[0]}${sku.rules.length > 1 ? ` 等 ${sku.rules.length} 条` : ''}` }) : null,
        h('span', { class: 'title', text: sku.title }))),
      h('td', { class: 'r price' }, h('span', { class: 'num', text: fmtPrice(sku.price, model.symbol) }), low),
      h('td', null, state),
      h('td', { class: 'r acts' },
        url ? h('a', { class: 'icon-btn', href: url, target: '_blank', rel: 'noopener noreferrer', title: '在官网打开', 'aria-label': '在官网打开' }, icon('external')) : null,
        data.history_enabled && sku.sales > 0 ? h('a', { class: 'icon-btn', href: `#/history?${hist}`, title: '价格历史', 'aria-label': '价格历史' }, icon('history')) : null,
        model.model && !model.archiveOnly ? h('button', { class: 'btn sm', type: 'button', title: '按这个配置填好提醒条件(此配置或更高)', onclick: () => fillFrom(sku) }, '提醒我') : null));
  }

  // fillFrom 按一个配置填条件:芯片取同一颗,核心数与容量取「不低于它」——要这台或更好的,
  // 比恰好这一台更接近「有货通知我」的本意。
  function fillFrom(sku) {
    const c = blankConds();
    if (sizes().length > 1 && sku.size) c.sizes = [sku.size];
    if (sku.chip) c.chips = [sku.chip];
    c.cpu = sku.cpu_cores || 0;
    c.gpu = sku.gpu_cores || 0;
    c.mem = gbOf(sku.memory);
    c.sto = gbOf(sku.storage);
    if (!sku.chip && !sku.memory && !sku.storage) {
      for (const [k, v] of Object.entries(sku.dims)) if (!structured(k) && v) c.dims[k] = [v];
    }
    st.conds = c;
    if (st.edit === null) st.name = '';
    renderPanel();
    refresh();
    panelEl.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    toast('已按这个配置填好条件:同款芯片,核心数与容量不低于它');
  }

  // ---------- 提醒条件 ----------

  function blocked() {
    if (!model.model) return '这些商品上游没给机型,没有条件能圈住它们。要关注其中某一件,到高级编辑里用标题正则。';
    if (model.archiveOnly) return `${model.category} 是只归档的分类,不推送通知。把它加进配置的 categories 才能设提醒。`;
    return '';
  }
  const readOnly = () => (rules.writable ? '' : rules.reason);

  function options() {
    const skus = allSKUs();
    const uniq = (arr) => [...new Set(arr.filter(Boolean))];
    const chips = uniq(skus.map((x) => x.chip)).sort((a, b) => a.localeCompare(b, 'en', { numeric: true }));
    return {
      chips,
      cpu: uniq(skus.map((x) => x.cpu_cores)).sort((a, b) => a - b),
      gpu: uniq(skus.map((x) => x.gpu_cores)).sort((a, b) => a - b),
      mem: uniq(skus.map((x) => gbOf(x.memory))),
      sto: uniq(skus.map((x) => gbOf(x.storage))),
      facets: mergeFacets(),
    };
  }

  // mergeFacets 合并各尺寸的筛选项,得到机型层面的「更多条件」。
  function mergeFacets() {
    const byKey = new Map();
    for (const spu of model.spus) {
      for (const f of spu.facets) {
        if (structured(f.key)) continue;
        if (!byKey.has(f.key)) byKey.set(f.key, { key: f.key, legend: f.legend || f.key, values: new Set() });
        for (const v of f.values) byKey.get(f.key).values.add(v.value);
      }
    }
    return [...byKey.values()].map((f) => ({ ...f, values: [...f.values].sort((a, b) => a.localeCompare(b, 'en', { numeric: true })) }));
  }

  function autoName() {
    const c = st.conds;
    const parts = [];
    parts.push((c.sizes.length ? c.sizes.map(fmtSize).join('/') + ' ' : '') + model.label);
    if (c.chips.length) parts.push(c.chips.join('/'));
    if (c.cpu) parts.push(`${c.cpu} 核起`);
    if (c.mem) parts.push(`${fmtGB(c.mem)}+ 内存`);
    if (c.sto) parts.push(`${fmtGB(c.sto)}+ 存储`);
    for (const vs of Object.values(c.dims)) if (vs.length) parts.push(vs.map(fmtCap).join('/'));
    if (c.maxPrice) parts.push(`≤${c.maxPrice}`);
    return parts.join(' · ');
  }

  function buildRule() {
    return toRule({
      name: st.name.trim() || autoName(), region: model.region, category: model.category, model: model.model,
      conds: st.conds, multiRegion: meta.regions.length > 1,
    });
  }

  function change(fn) {
    fn(st.conds);
    renderPanel();
    renderMain();
    refresh();
  }

  function toggle(list, v) {
    const i = list.indexOf(v);
    if (i >= 0) list.splice(i, 1);
    else list.push(v);
  }

  function capSelect(id, label, kind, field, seen) {
    const cur = st.conds[field];
    const opts = capacityOptions(kind, cur ? [...seen, cur] : seen);
    const known = new Set(seen);
    return h('div', { class: 'field' },
      h('label', { class: 'lbl', for: id, text: label }),
      h('select', {
        class: 'select', id, onchange: (e) => change((c) => { c[field] = Number(e.target.value); }),
      },
      h('option', { value: '0', selected: !cur, text: '不限' }),
      opts.map((gb) => h('option', { value: String(gb), selected: gb === cur, text: `${fmtGB(gb)} 及以上${known.has(gb) ? '' : '(未出现过)'}` }))));
  }

  function coreSelect(id, label, field, seen) {
    const cur = st.conds[field];
    const opts = [...new Set(cur ? [...seen, cur] : seen)].sort((a, b) => a - b);
    return h('div', { class: 'field' },
      h('label', { class: 'lbl', for: id, text: label }),
      h('select', { class: 'select', id, onchange: (e) => change((c) => { c[field] = Number(e.target.value); }) },
        h('option', { value: '0', selected: !cur, text: '不限' }),
        opts.map((n) => h('option', { value: String(n), selected: n === cur, text: `${n} 核及以上` }))));
  }

  const resultEl = h('div', { class: 'ap-result', 'aria-live': 'polite' });
  const actionEl = h('div', { class: 'ap-action' });

  function renderPanel() {
    const why = blocked();
    const events = (meta.events || []).map((e) => EVENT_LABELS[e] || e).join('、');
    const head = h('div', { class: 'ap-head' },
      h('h2', { text: st.edit !== null ? '编辑提醒' : '设置提醒' }),
      h('p', { class: 'muted', text: `符合条件的${model.label}${events ? events : '有变动'}时推送通知。` }));
    if (why) {
      panelEl.replaceChildren(head, h('p', { class: 'note', text: why }));
      return;
    }
    const o = options();
    const c = st.conds;
    const fields = [];

    if (sizes().length > 1) {
      fields.push(h('div', { class: 'field' }, h('span', { class: 'lbl', text: '尺寸' }),
        h('div', { class: 'opts' }, sizes().map((sz) => h('button', {
          class: 'opt', type: 'button', 'aria-pressed': String(c.sizes.includes(sz)),
          onclick: () => change((x) => toggle(x.sizes, sz)),
        }, fmtSize(sz)))),
        h('span', { class: 'hint', text: '都不选表示不限尺寸。' })));
    }

    if (o.chips.length || c.chips.length) {
      const chips = [...new Set([...o.chips, ...c.chips])];
      const input = h('input', {
        class: 'input sm', id: 'ap-chip', value: st.chipDraft, placeholder: '如 M6 Pro', autocomplete: 'off', 'aria-label': '添加芯片',
      });
      const add = () => {
        const v = normalizeChip(input.value);
        if (!v) {
          toast('芯片要写成「M5」「M5 Pro」「M4 Max」这样', { bad: true });
          return;
        }
        st.chipDraft = '';
        change((x) => { if (!x.chips.includes(v)) x.chips.push(v); });
      };
      input.addEventListener('input', () => { st.chipDraft = input.value; });
      input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); add(); } });
      fields.push(h('div', { class: 'field' }, h('span', { class: 'lbl', text: '芯片' }),
        h('div', { class: 'opts' }, chips.map((ch) => h('button', {
          class: ['opt', !o.chips.includes(ch) && 'ghost'], type: 'button', 'aria-pressed': String(c.chips.includes(ch)),
          title: o.chips.includes(ch) ? '' : '还没出现过,上架后按标题里的芯片型号匹配',
          onclick: () => change((x) => toggle(x.chips, ch)),
        }, ch))),
        h('div', { class: 'inline' }, input, h('button', { class: 'btn sm', type: 'button', onclick: add }, '添加')),
        h('span', { class: 'hint', text: '多选为「任一即可」;都不选表示不限。还没上架过的新芯片可以手动添加。' })));
    }

    if (o.cpu.length || c.cpu || o.gpu.length || c.gpu) {
      fields.push(h('div', { class: 'pair' },
        coreSelect('ap-cpu', 'CPU 核心', 'cpu', o.cpu),
        coreSelect('ap-gpu', 'GPU 核心', 'gpu', o.gpu)));
    }
    if (o.mem.length || o.sto.length || c.mem || c.sto) {
      fields.push(h('div', { class: 'pair' },
        capSelect('ap-mem', '内存', 'memory', 'mem', o.mem),
        capSelect('ap-sto', '存储', 'storage', 'sto', o.sto)));
    }

    const price = h('input', {
      class: 'input', id: 'ap-price', type: 'number', min: '0', step: '100', inputmode: 'numeric',
      value: c.maxPrice ? String(c.maxPrice) : '', placeholder: '不限',
    });
    price.addEventListener('input', () => {
      st.conds.maxPrice = Math.max(0, Number(price.value) || 0);
      renderMain();
      refresh();
    });
    fields.push(h('div', { class: 'field' }, h('label', { class: 'lbl', for: 'ap-price', text: `价格上限(${model.symbol.trim() || '金额'})` }), price));

    if (o.facets.length) {
      const structured = o.chips.length || o.mem.length;
      const picked = Object.values(c.dims).some((v) => v.length);
      fields.push(h('details', { class: 'more', open: !structured || picked },
        h('summary', { text: structured ? '更多条件(年份、外观等)' : '规格' }),
        o.facets.map((f) => h('div', { class: 'field' }, h('span', { class: 'lbl', text: f.legend, title: f.key }),
          h('div', { class: 'opts' }, f.values.map((v) => h('button', {
            class: 'opt', type: 'button', 'aria-pressed': String((c.dims[f.key] || []).includes(v)),
            onclick: () => change((x) => {
              x.dims[f.key] = x.dims[f.key] || [];
              toggle(x.dims[f.key], v);
            }),
          }, fmtCap(v))))))));
    }

    const name = h('input', { class: 'input', id: 'ap-name', value: st.name, placeholder: autoName(), autocomplete: 'off' });
    name.addEventListener('input', () => { st.name = name.value; refresh(); });

    // replaceChildren 会把 null 当成文本 "null" 插进去,先滤掉。
    panelEl.replaceChildren(...[
      head,
      st.notes.length ? h('div', { class: 'notes' }, st.notes.map((n) => h('p', { class: 'note', text: n }))) : null,
      h('div', { class: 'ap-fields' }, fields),
      hasConds(c) ? h('button', { class: 'linkish', type: 'button', onclick: () => change((x) => Object.assign(x, blankConds())) }, '清空条件') : null,
      resultEl,
      h('div', { class: 'field' }, h('label', { class: 'lbl', for: 'ap-name', text: '提醒名称' }), name,
        h('span', { class: 'hint', text: '留空就用灰字这个名字,推送里会写明命中了哪条提醒。' })),
      actionEl,
    ].filter(Boolean));
    renderResult();
  }

  function renderResult() {
    if (blocked()) return;
    const parts = [];
    if (pv && pv.error) {
      parts.push(h('p', { class: 'note bad', text: pv.error }));
    } else {
      const hits = pv ? pv.hits : null;
      const total = pv ? pv.skus.length : null;
      parts.push(h('div', { class: 'ap-count' },
        h('div', null, h('span', { class: 'big num', text: hits === null ? '—' : fmtCount(hits) }), h('span', { text: ' 件在架' })),
        h('span', { class: 'muted', text: total === null ? '' : data.history_enabled
          ? `符合条件的配置共 ${total} 个(含以前上架过的)`
          : `符合条件的配置 ${total} 个` })));
      if (!hasConds(st.conds)) parts.push(h('p', { class: 'note info', text: `还没设条件:${model.label}的全部配置都会通知。` }));
      for (const m of (pv && pv.missing) || []) {
        parts.push(h('p', { class: 'note', text: `另有 ${m.count} 件缺少 ${m.key},会被当作不符合。按内存筛选时,开启 http.fill_missing_memory 可以补齐。` }));
      }
      const unseen = ((pv && pv.unseen) || []).filter((u) => u.startsWith('chips='));
      if (unseen.length) parts.push(h('p', { class: 'note info', text: `${unseen.map((u) => u.slice(6)).join('、')} 还没出现过:上架后按标题里的芯片型号匹配。` }));
    }
    resultEl.replaceChildren(...parts);

    const ro = readOnly();
    if (ro) {
      actionEl.replaceChildren(h('p', { class: 'note', text: `现在只能查看,不能保存:${ro}` }));
      return;
    }
    const lines = !diff ? [] : diff.error
      ? [h('div', { class: 'del', text: diff.error })]
      : diff.lines.filter((l) => l.op !== ' ').map((l) => h('div', { class: l.op === '+' ? 'add' : l.op === '-' ? 'del' : 'ctx', text: l.text }));
    const editing = st.edit !== null;
    actionEl.replaceChildren(...[
      lines.length ? h('details', { class: 'diffbox' },
        h('summary', { text: `将写入 ${rules.path.split('/').pop()} 的内容` }),
        h('pre', { class: 'diff' }, lines)) : null,
      h('div', { class: 'row-btns' },
        h('button', {
          class: 'btn lg primary', type: 'button', disabled: saving || !diff || !!diff.error || !pv || !!pv.error,
          onclick: save,
        }, saving ? '正在保存…' : editing ? '保存修改' : '创建提醒'),
        editing ? h('button', { class: 'btn lg', type: 'button', onclick: () => { resetConds(); renderAll(); } }, '取消编辑') : null),
      h('span', { class: 'hint', text: editing
        ? '只改写配置文件里这一条规则所占的行,其余内容原样保留。从下一轮起生效,不用重启。'
        : '追加到配置文件的规则末尾,其余内容原样保留。从下一轮起生效,不用重启;已经在架的不会被当成新上架推送。' }),
    ].filter(Boolean));
  }

  const request = () => (st.edit !== null
    ? { op: 'replace', index: st.edit, rule: buildRule(), hash: rules.hash }
    : { op: 'append', index: 0, rule: buildRule(), hash: rules.hash });

  const refresh = debounce(async () => {
    if (stopped || !model || blocked()) return;
    const key = model.key;
    const rule = buildRule();
    const reqs = [api('/api/rules/preview', { method: 'POST', body: { rule } }).catch((err) => ({ error: err.message }))];
    if (!readOnly()) reqs.push(api('/api/rules/diff', { method: 'POST', body: request() }).catch((err) => ({ error: err.message })));
    const [p, d] = await Promise.all(reqs);
    if (stopped || !model || model.key !== key) return;
    pv = p;
    diff = d || null;
    renderMain();
    renderResult();
  }, 200);

  async function save() {
    if (saving) return;
    saving = true;
    renderResult();
    const req = request();
    try {
      await api('/api/rules/save', { method: 'POST', body: req });
      toast(`${req.op === 'replace' ? '已保存' : '已创建'}提醒「${req.rule.name}」,从下一轮起生效`);
      resetConds();
      await load();
      renderPanel();
    } catch (err) {
      toast(err.status === 409 ? err.message : `保存失败:${err.message}`, { bad: true });
      if (err.status === 409) await load();
    } finally {
      saving = false;
      if (!stopped && model) renderResult();
    }
  }

  load();
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}
