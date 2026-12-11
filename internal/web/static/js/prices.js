// 价格:按机型看翻新价与全部配置。顶部的筛选条件同时就是提醒条件,底部的提醒条随时说明
// 「按这组条件会命中哪些配置」,一键写进配置文件。
//
// 「看到的」就是「会通知的」:哪些配置符合条件、命中几件、写进配置文件的规则原文,
// 全部取自 /api/rules/preview 与 /api/rules/diff,也就是规则引擎本身的结论,前端不另写匹配。
// 不符合的配置只淡化,整组都不符合的才收起,收起的组随时能展开:要让人看见条件把什么挡在了外面。
// 「只看在架」只影响浏览、不进规则:想要的配置往往正是现在没货的那个。
import { api, h, icon, emptyState, toast, debounce, fmtPrice, fmtAmount, fmtCount, fmtAgo, navCount } from './lib.js';
import {
  K, useKeys, fmtCap, fmtSize, gbOf, fmtGB,
  groupLabel, groupRank, normalizeChip, blankConds, hasConds, toRule, fromRule, describe,
} from './spec.js';
import { trendChart } from './trend.js';

const REFRESH_MS = 60000;
// 这几个维度由专门的字段表达(尺寸、内存、存储)或决定了机型本身,不进「更多条件」。
const structured = (key) => key === 'chips' || [K.model, K.size, K.memory, K.storage].includes(key);

// 外观色块只是示意:上游不给色值,这里按取值配一个近似色,没登记的画成中性灰。名字一律取自标题。
const SWATCH = {
  silver: '#E3E4E6', spaceblack: '#2E2E33', space_gray: '#7D7E82', midnight: '#2F3846', starlight: '#EFE3D0',
  skyblue: '#A9C6DE', blue: '#5C7EA8', indigo: '#4B5788', purple: '#B9A7D6', pink: '#F2C1CC', blush: '#EBC7C0',
  orange: '#F09A52', yellow: '#F5D86A', citrus: '#E3DC74', green: '#A8C69F',
};

const uniq = (arr) => [...new Set(arr.filter((v) => v !== '' && v !== null && v !== undefined))];
const byGB = (a, b) => gbOf(a) - gbOf(b);
// 芯片新的在前:M5 Pro 排在 M4 前面,用户关心的多半是新一代。
const chipDesc = (a, b) => (b || '').localeCompare(a || '', 'en', { numeric: true });
const liveItems = (list) => list.reduce((n, x) => n + x.items.length, 0);

// colorName 取标题末尾「 - 深空黑色」那一段。纳米纹理的几款被上游标错了 dimensionColor,
// 标题却是对的,所以名字不从取值翻译。
function colorName(sku) {
  const m = /\s[-–—]\s([^-–—]+)$/.exec(sku.title || '');
  return m ? m[1].trim() : fmtCap(sku.dims[K.color] || '');
}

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
  // 服务端已按机型次序排好,这里只在外面套一层分组,稳定排序保留组内次序。
  return [...byKey.values()].map((m, i) => ({ m, i }))
    .sort((a, b) => a.m.scope.localeCompare(b.m.scope) ||
      groupRank(a.m.category, a.m.model) - groupRank(b.m.category, b.m.model) || a.i - b.i)
    .map((x) => x.m);
}

export function mount(view, { meta, params, setParams }) {
  let data = null;
  let rules = null;
  let models = [];
  let model = null;
  let skus = [];
  let pv = null;
  let diff = null;
  let saving = false;
  let stopped = false;
  let timer = null;
  // selMap 记录本次渲染里每个可选中的格子 / 行对应哪些配置,详情面板据此取数。
  let selMap = new Map();
  const st = {
    model: params.get('m') || '',
    stock: params.get('stock') === 'on' ? 'on' : 'all',
    view: params.get('view') === 'list' ? 'list' : 'matrix',
    sel: params.get('sel') || '',
    conds: blankConds(),
    name: '',
    edit: params.has('edit') ? Number(params.get('edit')) : null,
    notes: [],
    urgent: false,
    editRule: '',
    open: false,
    expand: false,
  };

  const railEl = h('nav', { class: 'models', 'aria-label': '机型' });
  const headEl = h('div', { class: 'pf-head' });
  const condsEl = h('div', { class: 'pf-conds' });
  const bodyEl = h('div', { class: 'pbody', 'aria-live': 'polite' });
  const detailEl = h('aside', { class: 'card pdetail', 'aria-label': '详情' });
  const barEl = h('div', { class: 'abar' });
  view.append(h('div', { class: 'prices' },
    railEl,
    h('section', { class: 'pmain' }, h('section', { class: 'card pfilter', 'aria-label': '筛选与提醒条件' }, headEl, condsEl), bodyEl, barEl),
    detailEl));

  const multiRegion = () => new Set(models.map((m) => m.region)).size > 1;
  const sizes = () => model.spus.map((x) => x.size).filter(Boolean);
  const caps = () => skus.some((x) => x.memory || x.storage);
  const matrixOn = () => st.view === 'matrix' && caps();
  const filtering = () => hasConds(st.conds);
  // hitSet 为 null 表示还不知道(预览没回来或出错),此时一律不淡化。
  const hitSet = () => (filtering() && pv && !pv.error ? new Set(pv.skus) : null);
  const editingName = () => (st.edit !== null && rules.rules[st.edit] ? rules.rules[st.edit].rule.name : '');

  function setModel(m) {
    model = m;
    st.model = m ? m.key : '';
    skus = m ? m.spus.flatMap((spu) => spu.skus.map((sku) => ({ ...sku, size: spu.size }))) : [];
  }

  function syncURL() {
    const p = new URLSearchParams();
    if (model) p.set('m', model.key);
    if (st.stock === 'on') p.set('stock', 'on');
    if (st.view === 'list') p.set('view', 'list');
    if (st.sel) p.set('sel', st.sel);
    if (st.edit !== null) p.set('edit', String(st.edit));
    setParams(p);
  }

  async function load() {
    clearTimeout(timer);
    try {
      [data, rules] = await Promise.all([api('/api/catalog'), api('/api/rules')]);
    } catch (err) {
      // 错误态只写进主区:整页换掉的话,定时重试成功后渲染进的是已经脱离页面的节点。
      if (!data) bodyEl.replaceChildren(h('div', { class: 'card' }, emptyState('读取价格失败', err.message)));
      return;
    } finally {
      if (!stopped) timer = setTimeout(load, REFRESH_MS);
    }
    if (stopped) return;
    useKeys(data.keys);
    navCount(rules.rules.length);
    models = buildModels(data.spus);
    const first = !model;
    if (first && st.edit !== null) openEdit(st.edit);
    const left = st.edit !== null && !checkEdit();
    setModel(models.find((m) => m.key === st.model) || models.find((m) => m.inStock > 0) || models[0] || null);
    // 退出了编辑就连筛选条件与提醒条一起重建,否则页面上还留着那条规则的条件。
    renderAll(first || left);
  }

  // openEdit 把一条已有规则读进筛选条件。读不了的规则不该走到这里(提醒页会改链到高级编辑),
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
    st.urgent = parsed.urgent;
    st.name = r.rule.name;
    st.editRule = JSON.stringify(r.rule);
  }

  // checkEdit 在每次读到规则后核对正在编辑的那条还在原位。服务端改写规则只校验整份文件的 hash,
  // 不核对下标指向的是不是原来那条:别处删了前面的规则后,拿新 hash 按旧下标保存会改写到别的规则上。
  // 机型不在货架里时同样退出:否则页面会回退到别的机型,保存就把规则改成了那个机型。
  function checkEdit() {
    const r = rules.rules[st.edit];
    let why = '';
    if (!r || JSON.stringify(r.rule) !== st.editRule) why = '要编辑的规则在别处被改过或删除了,已退出编辑,请到提醒页重新打开';
    else if (!models.some((m) => m.key === st.model)) why = '这条规则限定的机型现在不在货架上(没有在架,也没有档案记录),请到高级编辑里修改';
    if (!why) return true;
    toast(why, { bad: true });
    resetConds();
    return false;
  }

  function resetConds() {
    st.conds = blankConds();
    st.name = '';
    st.edit = null;
    st.notes = [];
    st.urgent = false;
    st.editRule = '';
    st.open = false;
    st.expand = false;
    pv = null;
    diff = null;
  }

  // full 为 true 时连筛选条件与提醒条的输入框一起重建;定时刷新不重建,免得打断正在输入的人。
  function renderAll(full = true) {
    if (!model) {
      railEl.replaceChildren();
      headEl.replaceChildren(h('h1', { text: '价格' }));
      condsEl.replaceChildren();
      bodyEl.replaceChildren(h('div', { class: 'card' }, emptyState('还没有商品', '监控跑完第一轮后才会有数据。')));
      detailEl.replaceChildren();
      barEl.replaceChildren();
      return;
    }
    renderRail();
    renderHead();
    if (full) {
      renderConds();
      renderBarShell();
    }
    renderBody();
    renderDetail();
    renderBarState();
    syncURL();
    refresh();
  }

  function pickModel(m) {
    if (m.key === model.key) return;
    setModel(m);
    st.sel = '';
    resetConds();
    renderAll();
  }

  // ---------- 机型列表 ----------

  function ruleCount(m) {
    return rules.rules.filter((r) => {
      const d = (r.rule.dimensions || []).find((x) => x.key === K.model);
      const cats = r.rule.categories || [];
      return d && d.values.includes(m.model) && (!cats.length || cats.includes(m.category));
    }).length;
  }

  function renderRail() {
    const total = models.reduce((n, m) => n + m.inStock, 0);
    const items = [h('div', { class: 'rail-sum' }, h('span', { text: meta.regions.join(' / ') }), h('span', { class: 'num', text: `在架 ${fmtCount(total)}` }))];
    let lastGroup = '';
    for (const m of models) {
      const g = (multiRegion() ? m.region + ' · ' : '') + groupLabel(m.category, m.model);
      if (g !== lastGroup) {
        items.push(h('div', { class: 'mgroup', text: g }));
        lastGroup = g;
      }
      const bells = ruleCount(m);
      items.push(h('button', {
        class: ['mitem', !m.inStock && 'out'], type: 'button', 'aria-current': String(m.key === model.key),
        onclick: () => pickModel(m),
      },
      h('span', { class: 'n', text: m.label }),
      bells ? h('span', { class: 'bells', title: `${bells} 条提醒关注这个机型` }, icon('bell', 11), String(bells)) : h('span'),
      h('span', { class: 'p' }, m.inStock ? [`${m.inStock} 件 · `, h('span', { class: 'num', text: fmtPrice(m.low, m.symbol) }), ' 起'] : '暂无在架')));
    }
    railEl.replaceChildren(...items);
  }

  // ---------- 筛选 = 提醒条件 ----------

  function seg(label, opts, cur, pick, disabled) {
    return h('div', { class: 'seg sm', role: 'group', 'aria-label': label }, opts.map(([v, text, title]) => h('button', {
      type: 'button', 'aria-pressed': String(cur === v), disabled: disabled ? disabled(v) : false, title: title || '',
      onclick: () => pick(v),
    }, text)));
  }

  function renderHead() {
    const lows = skus.filter((x) => x.items.length).map((x) => x.price);
    headEl.replaceChildren(
      h('div', { class: 'pf-title' },
        h('h1', { text: model.label }),
        h('p', { class: 'muted' }, `配置 ${skus.length} 个 · 在架 ${model.inStock} 件`,
          lows.length ? [' · 最低 ', h('b', { class: 'num', text: fmtPrice(Math.min(...lows), model.symbol) })] : ' · 当前没有在架的')),
      h('div', { class: 'pf-tools' },
        caps() ? seg('视图', [['matrix', '矩阵'], ['list', '列表']], st.view, (v) => { st.view = v; st.sel = ''; renderAll(false); }) : null,
        seg('显示范围', [['all', '含已下架'], ['on', '只看在架']], st.stock, (v) => { st.stock = v; renderAll(false); },
          (v) => v === 'all' && !data.history_enabled)));
  }

  function blocked() {
    if (!model.model) return '这些商品上游没给机型,没有条件能圈住它们。要关注其中某一件,到高级编辑里用标题正则。';
    if (model.archiveOnly) return `${model.category} 是只归档的分类,不推送通知。把它加进配置的 categories 才能设提醒。`;
    return '';
  }
  const readOnly = () => (rules.writable ? '' : rules.reason);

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

  function legendOf(key) {
    for (const spu of model.spus) for (const f of spu.facets) if (f.key === key && f.legend) return f.legend;
    return key;
  }

  function change(fn, { conds = true } = {}) {
    fn(st.conds);
    if (conds) renderConds();
    renderBody();
    renderBarState();
    refresh();
  }

  function toggle(list, v) {
    const i = list.indexOf(v);
    if (i >= 0) list.splice(i, 1);
    else list.push(v);
  }

  const countBy = (pred) => liveItems(skus.filter(pred));

  function pill(text, on, onclick, { count, ghost, title, swatch } = {}) {
    return h('button', { class: ['pill', ghost && 'ghost'], type: 'button', 'aria-pressed': String(on), title: title || '', onclick },
      swatch || null, text, count !== undefined ? h('span', { class: 'c', text: String(count) }) : null);
  }

  const frow = (label, ...content) => h('div', { class: 'pf-row' }, h('span', { class: 'pf-lbl', text: label }), h('div', { class: 'pf-opts' }, content));

  function capPills(field, values) {
    const cur = st.conds[field];
    const gbs = uniq(values.map(gbOf)).filter((v) => v > 0);
    if (cur && !gbs.includes(cur)) gbs.push(cur);
    gbs.sort((a, b) => a - b);
    return [
      pill('不限', !cur, () => change((c) => { c[field] = 0; })),
      gbs.map((gb) => pill(fmtGB(gb), cur === gb, () => change((c) => { c[field] = gb; }), {
        ghost: !values.some((v) => gbOf(v) === gb), title: values.some((v) => gbOf(v) === gb) ? `${fmtGB(gb)} 及以上` : '还没出现过',
      })),
    ];
  }

  function coreSelect(label, field, seen) {
    const cur = st.conds[field];
    const opts = uniq(cur ? [...seen, cur] : seen).sort((a, b) => a - b);
    return h('label', { class: 'pf-sel' }, label,
      h('select', { class: 'select sm', onchange: (e) => change((c) => { c[field] = Number(e.target.value); }) },
        h('option', { value: '0', selected: !cur, text: '不限' }),
        opts.map((n) => h('option', { value: String(n), selected: n === cur, text: `≥ ${n} 核` }))));
  }

  // colorNames 给每个外观取值配一个中文名:同一取值的各件里取标题末段出现最多的那个,并先排除纳米纹理款。
  // 纳米纹理的深空黑色被上游标成了 silver,只看第一件的话 silver 可能被叫成「深空黑色」,
  // 用户点的名字与写进规则的取值就对不上了。
  function colorNames() {
    const tally = new Map();
    for (const x of skus) {
      const v = x.dims[K.color];
      if (!v) continue;
      if (!tally.has(v)) tally.set(v, new Map());
      const name = colorName(x);
      const t = tally.get(v);
      const prev = t.get(name) || [0, 0];
      t.set(name, x.nano ? [prev[0], prev[1] + 1] : [prev[0] + 1, prev[1]]);
    }
    const out = new Map();
    for (const [v, t] of tally) {
      const best = [...t.entries()].sort((a, b) => b[1][0] - a[1][0] || b[1][1] - a[1][1])[0];
      out.set(v, best ? best[0] : fmtCap(v));
    }
    return out;
  }

  function renderConds() {
    const why = blocked();
    if (why) {
      condsEl.replaceChildren(h('p', { class: 'note info', text: why }));
      return;
    }
    const c = st.conds;
    const rows = [];

    if (sizes().length > 1) {
      rows.push(frow('尺寸', sizes().map((sz) => pill(fmtSize(sz), c.sizes.includes(sz), () => change((x) => toggle(x.sizes, sz)), { count: countBy((x) => x.size === sz) }))));
    }

    const seenChips = uniq(skus.map((x) => x.chip)).sort(chipDesc);
    if (seenChips.length || c.chips.length) {
      const input = h('input', { class: 'input sm', id: 'pf-chip', placeholder: '+ 芯片,如 M6 Pro', autocomplete: 'off', 'aria-label': '添加还没出现过的芯片' });
      const add = () => {
        const v = normalizeChip(input.value);
        if (!v) {
          toast('芯片要写成「M5」「M5 Pro」「M4 Max」这样', { bad: true });
          return;
        }
        change((x) => { if (!x.chips.includes(v)) x.chips.push(v); });
        document.getElementById('pf-chip')?.focus();
      };
      input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); add(); } });
      rows.push(frow('芯片',
        uniq([...seenChips, ...c.chips]).map((ch) => pill(ch, c.chips.includes(ch), () => change((x) => toggle(x.chips, ch)), {
          count: seenChips.includes(ch) ? countBy((x) => x.chip === ch) : undefined,
          ghost: !seenChips.includes(ch), title: seenChips.includes(ch) ? '多选为「任一即可」' : '还没出现过,上架后按标题里的芯片型号匹配',
        })),
        input));
    }

    const mems = uniq(skus.map((x) => x.memory));
    const stos = uniq(skus.map((x) => x.storage));
    if (mems.length || c.mem) rows.push(frow('内存 ≥', capPills('mem', mems)));
    if (stos.length || c.sto) rows.push(frow('存储 ≥', capPills('sto', stos)));

    const cpus = uniq(skus.map((x) => x.cpu_cores)).filter((n) => n > 0);
    const gpus = uniq(skus.map((x) => x.gpu_cores)).filter((n) => n > 0);
    const price = h('input', {
      class: 'input sm', type: 'number', min: '0', step: '100', inputmode: 'numeric', 'aria-label': '价格上限',
      value: c.maxPrice ? String(c.maxPrice) : '', placeholder: '不限',
    });
    // 价格逐字输入时不重建这一行,否则每敲一个字输入框都会失去焦点。
    price.addEventListener('input', () => change((x) => { x.maxPrice = Math.max(0, Number(price.value) || 0); }, { conds: false }));
    rows.push(frow('其他',
      cpus.length || c.cpu ? coreSelect('CPU', 'cpu', cpus) : null,
      gpus.length || c.gpu ? coreSelect('GPU', 'gpu', gpus) : null,
      h('label', { class: 'pf-sel' }, `价格 ≤ ${model.symbol.trim()}`, price)));

    const facets = mergeFacets();
    if (facets.length) {
      const picked = Object.values(c.dims).some((v) => v.length);
      // 手表、显示器这类没有芯片与容量的机型,这些维度就是全部条件,直接展开。
      const plain = !seenChips.length && !mems.length;
      const names = colorNames();
      rows.push(h('details', { class: 'pf-more', open: plain || picked },
        h('summary', { text: plain ? '规格' : `更多条件(${facets.map((f) => f.legend).join('、')})` }),
        facets.map((f) => frow(f.legend, f.values.map((v) => {
          const isColor = f.key === K.color && names.has(v);
          return pill(isColor ? names.get(v) : fmtCap(v), (c.dims[f.key] || []).includes(v), () => change((x) => {
            x.dims[f.key] = x.dims[f.key] || [];
            toggle(x.dims[f.key], v);
          }), {
            count: countBy((x) => x.dims[f.key] === v),
            swatch: f.key === K.color ? h('span', { class: 'swc', style: { background: SWATCH[v] || '#C7C7CC' } }) : null,
            title: isColor ? v : '',
          });
        })))));
    }

    condsEl.replaceChildren(...rows);
  }

  // ---------- 配置:矩阵 / 列表 ----------

  function visibleGroups() {
    const order = model.spus.map((x) => x.size);
    const multiSize = sizes().length > 1;
    const groups = new Map();
    for (const sku of skus) {
      if (st.stock === 'on' && !sku.items.length) continue;
      // 同一颗芯片的不同核心数是两种机器,分开列更好比;多尺寸的机型再按尺寸分开。
      const key = [sku.size, sku.chip, sku.cpu_cores, sku.gpu_cores].join('|');
      if (!groups.has(key)) {
        groups.set(key, {
          key, size: sku.size, chip: sku.chip, cpu: sku.cpu_cores, gpu: sku.gpu_cores, skus: [],
          title: [multiSize ? fmtSize(sku.size) : '', sku.chip || (caps() ? '其他' : '')].filter(Boolean).join(' · '),
          cores: sku.cpu_cores ? `${sku.cpu_cores} 核 CPU · ${sku.gpu_cores} 核 GPU` : '',
        });
      }
      groups.get(key).skus.push(sku);
    }
    return [...groups.values()].sort((a, b) => order.indexOf(a.size) - order.indexOf(b.size) ||
      chipDesc(a.chip, b.chip) || b.cpu - a.cpu || b.gpu - a.gpu);
  }

  function renderBody() {
    selMap = new Map();
    const hits = hitSet();
    const groups = visibleGroups();
    const shown = [];
    let hidden = 0;
    for (const g of groups) {
      if (hits && !st.expand && !g.skus.some((x) => hits.has(x.key))) hidden++;
      else shown.push(g);
    }
    const parts = [];
    if (!groups.length) {
      parts.push(h('div', { class: 'card' }, emptyState('没有配置', st.stock === 'on' ? '这个机型现在一件都不在架。切到「含已下架」看看以前上过的配置。' : '')));
    } else if (!shown.length) {
      parts.push(h('div', { class: 'card' }, emptyState('没有符合条件的配置', '条件可能定得太严,或者这样的配置还没上架过。提醒照样可以创建,上架时会通知。')));
    } else if (matrixOn()) {
      parts.push(legend(), h('div', { class: 'mx-grid' }, shown.map((g) => matrixCard(g, hits))));
    } else {
      parts.push(listTable(shown, hits));
    }
    if (hidden) {
      parts.push(h('p', { class: 'collapsed' }, `另有 ${hidden} 组配置整组不符合条件,已收起。`,
        h('button', { class: 'linkish', type: 'button', onclick: () => { st.expand = true; renderBody(); } }, '展开看看')));
    } else if (st.expand && hits) {
      parts.push(h('p', { class: 'collapsed' }, h('button', { class: 'linkish', type: 'button', onclick: () => { st.expand = false; renderBody(); } }, '收起不符合条件的组')));
    }
    bodyEl.replaceChildren(...parts);
  }

  function legend() {
    const colors = skus.some((x) => x.dims[K.color]);
    return h('div', { class: 'mx-legend' },
      h('span', null, `价格单位 ${model.symbol.trim()}`),
      colors ? h('span', null, h('span', { class: 'swc', style: { background: SWATCH.silver } }), h('span', { class: 'swc', style: { background: SWATCH.spaceblack } }), '色块是外观') : null,
      skus.some((x) => x.nano) ? h('span', null, h('span', { class: 'swc nano', style: { background: SWATCH.spaceblack } }), '方块是纳米纹理') : null,
      h('span', null, h('span', { class: 'swc off', style: { background: SWATCH.spaceblack } }), '淡色已下架'),
      h('span', { class: 'b' }, icon('bell', 12), '已被现有提醒覆盖'),
      h('span', { class: 'good' }, '↓ 比档案里的最高价低'),
      h('span', null, '空格 = 档案里从没出现过的组合'));
  }

  function dot(sku) {
    const state = sku.items.length ? '在架' : '已下架';
    return h('span', {
      class: ['swc', sku.nano && 'nano', !sku.items.length && 'off'],
      style: { background: SWATCH[sku.dims[K.color]] || '#C7C7CC' },
      title: `${colorName(sku) || '外观未知'}${sku.nano ? ' · 纳米纹理' : ''} · ${state}`,
    });
  }

  function hitClass(list, hits) {
    if (!hits) return null;
    return list.some((x) => hits.has(x.key)) ? 'hit' : 'miss';
  }

  function select(key) {
    st.sel = st.sel === key ? '' : key;
    syncURL();
    renderBody();
    renderDetail();
  }

  function matrixCard(g, hits) {
    // 上游给不给内存、存储维度在同一分类里都不一致:缺的配置单独成「未知」一行 / 一列,
    // 不能因为对不上任何格子就从矩阵里消失。
    const mems = uniq(g.skus.map((x) => x.memory)).sort(byGB);
    const stos = uniq(g.skus.map((x) => x.storage)).sort(byGB);
    if (g.skus.some((x) => !x.memory)) mems.push('');
    if (g.skus.some((x) => !x.storage)) stos.push('');
    const cells = [h('div', { class: 'mx-h', text: '内存' }), stos.map((v) => h('div', { class: 'mx-h', text: fmtCap(v) || '未知' }))];
    for (const mem of mems) {
      cells.push(h('div', { class: 'mx-m num', text: fmtCap(mem) || '未知' }));
      for (const sto of stos) {
        const xs = g.skus.filter((x) => x.memory === mem && x.storage === sto);
        if (!xs.length) {
          cells.push(h('div', { class: 'mx-c empty' }));
          continue;
        }
        const key = `c:${g.key}|${mem}|${sto}`;
        selMap.set(key, { title: [g.chip, fmtCap(mem), fmtCap(sto)].filter(Boolean).join(' · '), group: g, skus: xs });
        const live = xs.filter((x) => x.items.length);
        const best = (live.length ? live : xs).reduce((a, b) => (b.price < a.price ? b : a));
        const drop = live.length && best.high > best.price ? best.high - best.price : 0;
        cells.push(h('button', {
          class: ['mx-c', !live.length && 'out', hitClass(xs, hits), st.sel === key && 'sel'], type: 'button',
          'aria-label': `${fmtCap(mem)} ${fmtCap(sto)} ${fmtPrice(best.price, model.symbol)} ${live.length ? `在架 ${liveItems(live)} 件` : '无货'}`,
          onclick: () => select(key),
        },
        h('span', { class: 'mx-p' }, h('span', { class: 'num', text: fmtAmount(best.price) }), xs.some((x) => x.rules.length) ? h('span', { class: 'b' }, icon('bell', 11)) : null),
        h('span', { class: 'mx-s' }, xs.map(dot),
          drop ? h('small', { class: 'good num', text: `↓${fmtAmount(drop)}` }) : null,
          live.length ? null : h('small', { text: '无货' }))));
      }
    }
    const live = g.skus.filter((x) => x.items.length).length;
    return h('section', { class: ['card mx-card', hitClass(g.skus, hits) === 'miss' && 'miss'] },
      h('div', { class: 'mx-title' }, h('b', { text: g.title || model.label }), h('span', { class: 'muted', text: g.cores }),
        h('span', { class: 'muted num push', text: `在架 ${live} / ${g.skus.length}` })),
      h('div', { class: 'mx', style: { gridTemplateColumns: `60px repeat(${stos.length}, minmax(0, 1fr))` } }, cells));
  }

  // 有外观维度的配置按「除外观以外全部相同」合并成一行;没有外观维度的(手表、Mac mini 的网口……)
  // 区别只写在标题里,不能合并,每个配置单独一行并显示标题。合并键里也带上去掉外观名的标题:
  // 只写在标题里的差别(网口、支架)即使维度全同也不能并成一行。标题里夹着不可见字符,先去掉。
  function listRows(g) {
    const rows = new Map();
    for (const sku of g.skus) {
      let key = sku.key;
      if (sku.dims[K.color]) {
        const rest = Object.entries(sku.dims).filter(([k]) => k !== K.color).sort().map(([k, v]) => `${k}=${v}`).join('&');
        const title = (sku.title || '').replace(/\p{Cf}/gu, '').replace(/\s[-–—]\s[^-–—]+$/, '');
        key = `${rest}|${sku.nano}|${title}`;
      }
      if (!rows.has(key)) rows.set(key, { key: `r:${g.key}|${key}`, skus: [] });
      rows.get(key).skus.push(sku);
    }
    return [...rows.values()].sort((a, b) => byGB(a.skus[0].memory, b.skus[0].memory) || byGB(a.skus[0].storage, b.skus[0].storage) ||
      Number(a.skus[0].nano) - Number(b.skus[0].nano) || Math.min(...a.skus.map((x) => x.price)) - Math.min(...b.skus.map((x) => x.price)));
  }

  function listTable(groups, hits) {
    const hasCaps = caps();
    const out = [h('div', { class: ['lhead', hasCaps && 'caps'] },
      hasCaps ? [h('span', { text: '内存' }), h('span', { text: '存储' })] : null,
      h('span', { text: '规格' }), h('span', { text: hasCaps ? '外观 · 在架' : '标题' }),
      h('span', { class: 'r', text: '价格' }), h('span', { text: '状态' }), h('span', null))];
    for (const g of groups) {
      if (g.title || g.cores) out.push(h('div', { class: 'lgrp' }, h('b', { text: g.title }), h('span', { class: 'muted', text: g.cores })));
      const prefix = commonPrefix(g.skus.filter((x) => !x.dims[K.color]).map((x) => x.title));
      for (const row of listRows(g)) out.push(listRow(g, row, hits, hasCaps, prefix));
    }
    return h('section', { class: 'card ltable' }, out);
  }

  // commonPrefix 求一组标题的公共前缀,退到最近的分隔处。没有外观维度的配置只能靠标题区分,
  // 而区别(表带、网口)都在标题末尾,去掉人人相同的那一截,列宽才够显示真正不同的部分。
  function commonPrefix(titles) {
    if (titles.length < 2) return '';
    let p = titles[0];
    for (const t of titles) while (!t.startsWith(p)) p = p.slice(0, -1);
    const cut = Math.max(...['；', ';', '，', ',', ')', '）', ' '].map((c) => p.lastIndexOf(c)));
    return cut > 0 ? p.slice(0, cut + 1) : '';
  }

  function listRow(g, row, hits, hasCaps, prefix) {
    const xs = row.skus;
    const first = xs[0];
    const live = xs.filter((x) => x.items.length);
    const best = (live.length ? live : xs).reduce((a, b) => (b.price < a.price ? b : a));
    const spec = [first.nano ? '纳米纹理' : '', ...Object.entries(first.dims).filter(([k, v]) => v && !structured(k) && k !== K.color).map(([, v]) => fmtCap(v))].filter(Boolean).join(' · ');
    selMap.set(row.key, { title: [g.chip, fmtCap(first.memory), fmtCap(first.storage)].filter(Boolean).join(' · ') || model.label, group: g, skus: xs });
    const looks = first.dims[K.color]
      ? h('span', { class: 'looks' }, xs.map((x) => h('span', { class: ['look', !x.items.length && 'off'] }, dot(x), colorName(x))))
      : h('span', { class: 'ttl', title: first.title, text: prefix && first.title.startsWith(prefix) ? '…' + first.title.slice(prefix.length).trim() : first.title });
    let status;
    if (live.length) status = h('span', { class: 'st on' }, h('span', { class: 'dot' }), liveItems(live) > 1 ? `在架 ${liveItems(live)}` : '在架');
    else status = h('span', { class: 'st', text: xs.some((x) => x.delisted_at) ? `${fmtAgo(xs.map((x) => x.delisted_at).filter(Boolean).sort().pop())}下架` : '已下架' });
    const drop = live.length && best.high > best.price ? best.high - best.price : 0;
    return h('button', {
      class: ['lrow', hasCaps && 'caps', !live.length && 'out', hitClass(xs, hits), st.sel === row.key && 'sel'], type: 'button',
      onclick: () => select(row.key),
    },
    hasCaps ? [h('span', { class: 'num strong', text: fmtCap(first.memory) || '—' }), h('span', { class: 'num strong', text: fmtCap(first.storage) || '—' })] : null,
    h('span', { class: 'muted', text: spec || '—' }),
    looks,
    h('span', { class: 'r price' }, h('span', { class: 'num', text: fmtPrice(best.price, model.symbol) }), drop ? h('small', { class: 'good num', text: `↓${fmtAmount(drop)}` }) : null),
    status,
    h('span', { class: 'b' }, xs.some((x) => x.rules.length) ? icon('bell', 13) : null));
  }

  // ---------- 详情 ----------

  function renderDetail() {
    const sel = selMap.get(st.sel);
    // replaceChildren 会把 null 当成文本 "null" 插进去,先滤掉。
    detailEl.replaceChildren(...(sel ? detail(sel) : summary()).filter(Boolean));
  }

  function summary() {
    const out = [h('div', { class: 'pd-head' }, h('h2', { text: '最低在架价走势' }), h('p', { class: 'muted', text: '点矩阵里的格子或列表里的行,这里显示那个配置的各个外观、价格与链接。' }))];
    if (!data.history_enabled) {
      out.push(h('p', { class: 'note info', text: '历史档案未开启,没有走势可看。' }));
      return out;
    }
    const order = model.spus.map((x) => x.id);
    const series = model.spus.filter((x) => x.trend.length).map((x) => ({ label: fmtSize(x.size), slot: Math.min(order.indexOf(x.id), 2), points: x.trend }));
    if (!series.length) {
      out.push(h('p', { class: 'muted', text: '档案里还没有这个机型的价格记录。' }));
      return out;
    }
    const best = series.flatMap((x) => x.points).reduce((a, b) => (b.low < a.low ? b : a));
    out.push(
      h('p', { class: 'pd-sub' }, '近 90 天最低 ', h('b', { class: 'num', text: fmtPrice(best.low, model.symbol) }), ` · ${best.day.slice(5).replace('-', '/')}`),
      trendChart(series, { symbol: model.symbol, width: Math.max(280, detailEl.clientWidth - 24), height: 170 }),
      h('p', { class: 'hint', text: '每天取当天在架过的最低标价;断开的地方是那几天一件都没有。数据源没有官方原价,只能是翻新价自己跟自己比。' }));
    return out;
  }

  function detail(sel) {
    const xs = [...sel.skus].sort((a, b) => b.items.length - a.items.length || a.price - b.price);
    const live = xs.filter((x) => x.items.length);
    const best = (live.length ? live : xs).reduce((a, b) => (b.price < a.price ? b : a));
    const lo = Math.min(...xs.map((x) => x.low || x.price));
    const hi = Math.max(...xs.map((x) => x.high || x.price));
    const ruleNames = uniq(xs.flatMap((x) => x.rules));
    const g = sel.group;
    const sub = [g.size && sizes().length > 1 ? fmtSize(g.size) : '', g.cores, xs.every((x) => x.nano) ? '纳米纹理' : ''].filter(Boolean).join(' · ');
    const canAlert = model.model && !blocked();
    return [
      h('div', { class: 'pd-head' },
        h('div', { class: 'pd-tags' },
          live.length ? h('span', { class: 'tag k-ok' }, h('span', { class: 'dot' }), `在架 ${liveItems(live)} 件`) : h('span', { class: 'tag k-mute', text: '现在没货' }),
          ruleNames.length ? h('span', { class: 'tag k-listed', title: ruleNames.join('\n'), text: `已被「${ruleNames[0]}」${ruleNames.length > 1 ? `等 ${ruleNames.length} 条` : ''}覆盖` }) : null,
          h('button', { class: 'icon-btn push', type: 'button', 'aria-label': '关闭详情', onclick: () => select(st.sel) }, icon('close'))),
        h('h2', { text: sel.title }),
        sub ? h('p', { class: 'muted', text: sub }) : null),
      h('div', { class: 'pd-price' },
        h('b', { class: 'num', text: fmtPrice(best.price, model.symbol) }),
        h('span', { class: 'muted', text: lo === hi ? '档案里从未调过价' : `档案最低 ${fmtPrice(lo, model.symbol)} · 最高 ${fmtPrice(hi, model.symbol)}` })),
      h('div', { class: 'pd-vars' },
        h('div', { class: 'pd-k', text: `外观与版本 · ${xs.length} 个` }),
        xs.map((x) => variant(x))),
      canAlert ? h('div', { class: 'pd-acts' },
        h('button', { class: 'btn primary', type: 'button', onclick: () => fillFrom(best) }, '提醒此配置或更高'),
        h('span', { class: 'hint', text: '填好筛选条件:同款芯片,核心数与容量不低于它。确认后在底部提醒条里创建。' })) : null,
    ];
  }

  function variant(x) {
    const hist = new URLSearchParams({ region: model.region, category: model.category, sel: x.key });
    if (model.model) hist.set('model', model.model);
    const on = x.items.length > 0;
    return h('div', { class: ['pd-var', !on && 'off'] },
      h('div', { class: 'pd-var-top' },
        x.dims[K.color] ? dot(x) : null,
        h('span', { class: 'nm', text: x.dims[K.color] ? colorName(x) + (x.nano ? ' · 纳米纹理' : '') : x.title }),
        h('span', { class: 'num', text: fmtPrice(x.price, model.symbol) })),
      h('div', { class: 'pd-var-bot' },
        h('span', { class: on ? 'good' : 'muted', text: on ? (x.items.length > 1 ? `在架 ${x.items.length} 件` : '在架') : x.delisted_at ? `${fmtAgo(x.delisted_at)}下架` : '已下架' }),
        x.items.length ? h('span', { class: 'mono muted', text: x.items.map((it) => it.part_number).join(' ') }) : null,
        h('span', { class: 'push' }),
        on && x.url ? h('a', { href: x.url, target: '_blank', rel: 'noopener noreferrer' }, '官网 ', icon('external', 12)) : null,
        data.history_enabled && x.sales > 0 ? h('a', { href: `#/history?${hist}` }, '价格历史') : null),
      x.dims[K.color] ? h('div', { class: 'pd-title', text: x.title }) : null);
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
    change((x) => Object.assign(x, c));
    toast('已按这个配置填好条件,在底部提醒条里确认创建');
  }

  // ---------- 提醒条 ----------

  function autoName() {
    const c = st.conds;
    const parts = [(c.sizes.length ? c.sizes.map(fmtSize).join('/') + ' ' : '') + model.label];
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
      conds: st.conds, multiRegion: meta.regions.length > 1, urgent: st.urgent,
    });
  }

  const tokensEl = h('div', { class: 'ab-tokens' });
  const sumEl = h('div', { class: 'ab-sum', 'aria-live': 'polite' });
  const nameEl = h('input', { class: 'input sm ab-name', autocomplete: 'off', 'aria-label': '提醒名称' });
  const btnsEl = h('div', { class: 'ab-btns' });
  const moreEl = h('div', { class: 'ab-more' });
  nameEl.addEventListener('input', () => { st.name = nameEl.value; refresh(); });

  function renderBarShell() {
    nameEl.value = st.name;
    barEl.replaceChildren(h('div', { class: 'ab-in' },
      h('span', { class: 'ab-ic' }, icon('bell', 18)),
      h('div', { class: 'ab-main' }, tokensEl, sumEl),
      nameEl, btnsEl),
    moreEl);
  }

  function renderBarState() {
    const why = blocked();
    if (why) {
      barEl.replaceChildren(h('div', { class: 'ab-in' }, h('span', { class: 'ab-ic' }, icon('bell', 18)), h('p', { class: 'ab-why', text: why })));
      return;
    }
    if (!barEl.contains(nameEl)) renderBarShell();
    const rule = buildRule();
    nameEl.placeholder = autoName();
    tokensEl.replaceChildren(...describe(rule, { modelLabel: () => model.label, legend: legendOf, symbol: model.symbol.trim() + ' ' })
      .map((t) => h('span', { class: 'tok', text: t })));

    let sum;
    if (!pv) sum = '正在计算会命中哪些配置…';
    else if (pv.error) sum = h('span', { class: 'bad', text: pv.error });
    else {
      const set = new Set(pv.skus);
      const mine = editingName();
      const covered = skus.filter((x) => set.has(x.key) && x.rules.some((r) => r !== mine));
      const names = uniq(covered.flatMap((x) => x.rules.filter((r) => r !== mine)));
      sum = [
        `命中 ${pv.skus.length} 个配置${data.history_enabled ? '(含档案里已下架的)' : ''} · 当前在架 ${pv.hits} 件`,
        names.length ? ` · 其中 ${covered.length} 个已被「${names[0]}」${names.length > 1 ? `等 ${names.length} 条` : ''}覆盖` : '',
        filtering() ? '' : ` · 还没设条件:${model.label}的全部配置都会通知`,
      ].join('');
    }
    sumEl.replaceChildren(sum);

    const ro = readOnly();
    const editing = st.edit !== null;
    const btns = [];
    if (filtering()) btns.push(h('button', { class: 'linkish', type: 'button', onclick: () => change((x) => Object.assign(x, blankConds())) }, '清空'));
    btns.push(h('button', { class: ['btn sm ghost', st.open && 'on'], type: 'button', 'aria-expanded': String(st.open), onclick: () => { st.open = !st.open; renderBarState(); } }, st.open ? '收起' : '写入内容'));
    if (editing) btns.push(h('button', { class: 'btn sm ghost', type: 'button', onclick: () => { resetConds(); renderAll(); } }, '取消编辑'));
    if (ro) {
      btns.push(h('span', { class: 'ab-ro', title: ro, text: '只读,不能保存' }));
    } else {
      btns.push(h('button', {
        class: 'btn sm primary', type: 'button', disabled: saving || !diff || !!diff.error || !pv || !!pv.error, onclick: save,
      }, saving ? '正在保存…' : editing ? '保存修改' : '保存为提醒'));
    }
    btnsEl.replaceChildren(...btns);

    const notes = [];
    if (ro && st.open) notes.push(h('p', { class: 'note', text: `现在只能查看,不能保存:${ro}` }));
    for (const n of st.notes) notes.push(h('p', { class: 'note', text: n }));
    for (const m of (pv && pv.missing) || []) {
      notes.push(h('p', { class: 'note', text: `另有 ${m.count} 件缺少 ${m.key},会被当作不符合。按内存筛选时,开启 http.fill_missing_memory 可以补齐。` }));
    }
    const unseen = ((pv && pv.unseen) || []).filter((u) => u.startsWith('chips='));
    if (unseen.length) notes.push(h('p', { class: 'note info', text: `${unseen.map((u) => u.slice(6)).join('、')} 还没出现过:上架后按标题里的芯片型号匹配。` }));
    // 换算规则会放宽条件、缺内存会漏掉整档机型:这类提示不等用户点开,直接显示。
    const urgent = st.notes.length || ((pv && pv.missing) || []).length;
    if (st.open || urgent) {
      const lines = !diff ? [] : diff.error
        ? [h('div', { class: 'del', text: diff.error })]
        : diff.lines.filter((l) => l.op !== ' ').map((l) => h('div', { class: l.op === '+' ? 'add' : l.op === '-' ? 'del' : 'ctx', text: l.text }));
      moreEl.replaceChildren(...[
        ...notes,
        st.open && lines.length ? h('div', { class: 'ab-diff' }, h('div', { class: 'pd-k', text: `将写入 ${rules.path.split('/').pop()} 的内容` }), h('pre', { class: 'diff' }, lines)) : null,
        st.open ? h('p', { class: 'hint', text: editing
          ? '只改写配置文件里这一条规则所占的行,其余内容原样保留。从下一轮起生效,不用重启。'
          : '追加到配置文件的规则末尾,其余内容原样保留。从下一轮起生效,不用重启;已经在架的不会被当成新上架推送。' }) : null,
      ].filter(Boolean));
      moreEl.hidden = false;
    } else {
      moreEl.replaceChildren();
      moreEl.hidden = true;
    }
  }

  const request = () => (st.edit !== null
    ? { op: 'replace', index: st.edit, rule: buildRule(), hash: rules.hash }
    : { op: 'append', index: 0, rule: buildRule(), hash: rules.hash });

  // seq 只认最后一次请求的结果:慢的旧响应后到时,不能把页面改回旧条件的结论。
  let seq = 0;
  const refresh = debounce(async () => {
    if (stopped || !model || blocked()) return;
    const mine = ++seq;
    const key = model.key;
    const rule = buildRule();
    const reqs = [api('/api/rules/preview', { method: 'POST', body: { rule } }).catch((err) => ({ error: err.message }))];
    if (!readOnly()) reqs.push(api('/api/rules/diff', { method: 'POST', body: request() }).catch((err) => ({ error: err.message })));
    const [p, d] = await Promise.all(reqs);
    if (stopped || !model || model.key !== key || mine !== seq) return;
    pv = p;
    diff = d || null;
    renderBody();
    renderDetail();
    renderBarState();
  }, 200);

  async function save() {
    if (saving) return;
    saving = true;
    renderBarState();
    const req = request();
    try {
      await api('/api/rules/save', { method: 'POST', body: req });
      toast(`${req.op === 'replace' ? '已保存' : '已创建'}提醒「${req.rule.name}」,从下一轮起生效`);
      resetConds();
      await load();
      renderAll();
    } catch (err) {
      toast(err.status === 409 ? err.message : `保存失败:${err.message}`, { bad: true });
      if (err.status === 409) await load();
    } finally {
      saving = false;
      if (!stopped && model) renderBarState();
    }
  }

  load();
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}
