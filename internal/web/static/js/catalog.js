// 货架:按机型(SPU)看官网翻新店现在有哪些配置(SKU)在架,勾选条件即可为这一组配置创建通知规则。
//
// 勾选项与规则的条件是同一套东西:维度写进 dimensions,芯片写进 chips,所以「看到的」就是「会通知的」。
// 页面上的筛选只是即时反馈,右侧的命中件数与写入内容都由服务端的规则引擎算出,不在这里另写一套匹配。
import { api, h, icon, emptyState, toast, debounce, fmtPrice, fmtCount, fmtAgo } from './lib.js';

const CHIPS = 'chips';
const REFRESH_MS = 60000;

const cap = (v) => (v ? v.replace(/(\d)(gb|tb)$/i, (_, d, u) => d + u.toUpperCase()) : '');
const fmtSize = (v) => (v ? v.replace(/^(\d+(?:\.\d+)?)inch$/i, '$1 英寸') : '');
const valueOf = (sku, key) => (key === CHIPS ? sku.chip : sku.dims[key]) || '';
const inStock = (sku) => sku.items.length > 0;

function spuName(spu) {
  if (!spu.model) return '未归类';
  return [fmtSize(spu.size), spu.label].filter(Boolean).join(' ');
}

// specLine 是配置的一行摘要。标题里已经有的机型与尺寸不重复,那是 SPU 的事。
function specLine(sku) {
  const cores = sku.cpu_cores && sku.gpu_cores ? `${sku.cpu_cores}+${sku.gpu_cores} 核` : '';
  return [sku.chip, cores, cap(sku.memory), cap(sku.storage), sku.year]
    .filter(Boolean).join(' · ');
}

export function mount(view, { meta, params, setParams }) {
  let data = null;
  let rules = null;
  let spu = null;
  let pv = null;
  let diff = null;
  let saving = false;
  let stopped = false;
  let timer = null;
  const st = {
    spu: params.get('spu') || '',
    all: params.get('all') === '1',
    sel: {},
    name: '',
    maxPrice: '',
  };
  for (const [k, v] of params) {
    if (k.startsWith('f.')) st.sel[k.slice(2)] = v.split(',').filter(Boolean);
  }

  const sub = h('p', { text: '正在读取货架…' });
  const strip = h('nav', { class: 'spus', 'aria-label': '机型' });
  const facetsEl = h('section', { class: 'card facets', 'aria-label': '配置条件' });
  const listEl = h('section', { class: 'card skus', 'aria-live': 'polite' });
  const panelEl = h('aside', { class: 'watch', 'aria-label': '通知规则' });
  view.append(
    h('header', { class: 'page-head' }, h('div', null, h('h1', { text: '货架' }), sub)),
    strip,
    h('section', { class: 'shelf' }, h('div', { class: 'shelf-main' }, facetsEl, listEl), panelEl),
  );

  function syncURL() {
    const p = new URLSearchParams();
    if (spu) p.set('spu', spu.id);
    if (st.all) p.set('all', '1');
    for (const [k, vs] of Object.entries(st.sel)) if (vs.length) p.set(`f.${k}`, vs.join(','));
    setParams(p);
  }

  async function load() {
    clearTimeout(timer);
    try {
      [data, rules] = await Promise.all([api('/api/catalog'), api('/api/rules')]);
    } catch (err) {
      if (!data) view.replaceChildren(emptyState('读取货架失败', err.message));
      return;
    } finally {
      if (!stopped) timer = setTimeout(load, REFRESH_MS);
    }
    if (stopped) return;
    spu = data.spus.find((x) => x.id === st.spu) || data.spus.find((x) => x.in_stock > 0) || data.spus[0] || null;
    st.spu = spu ? spu.id : '';
    pruneSelection();
    render();
  }

  // 换了机型或货架更新之后,已经不存在的取值从勾选里去掉,免得留下一个看不见却仍在生效的条件。
  function pruneSelection() {
    const next = {};
    for (const f of spu ? spu.facets : []) {
      const known = new Set(f.values.map((v) => v.value));
      const kept = (st.sel[f.key] || []).filter((v) => known.has(v));
      if (kept.length) next[f.key] = kept;
    }
    st.sel = next;
  }

  function render() {
    if (!spu) {
      sub.textContent = '还没有数据:监控跑完第一轮后才会有。';
      strip.replaceChildren();
      facetsEl.replaceChildren();
      listEl.replaceChildren(emptyState('货架是空的', '等第一轮抓取完成后再来看。'));
      panelEl.replaceChildren();
      return;
    }
    const total = data.spus.reduce((n, x) => n + x.in_stock, 0);
    sub.textContent = `官网翻新店当前在架 ${fmtCount(total)} 件,按机型归组。勾选条件,为这一组配置创建通知规则。`;
    syncURL();
    // 货架每分钟自动刷新一次,重绘时把焦点还给正在输入的那个框。
    const fid = panelEl.contains(document.activeElement) ? document.activeElement.id : '';
    renderStrip();
    renderFacets();
    renderList();
    renderPanel();
    if (fid) document.getElementById(fid)?.focus();
    refresh();
  }

  function renderStrip() {
    const multi = new Set(data.spus.map((x) => x.scope)).size > 1;
    strip.replaceChildren(...data.spus.map((x) => h('button', {
      class: ['spu', x.in_stock === 0 && 'out'], type: 'button', 'aria-current': String(x.id === spu.id),
      onclick: () => {
        if (x.id === spu.id) return;
        spu = x;
        st.spu = x.id;
        st.sel = {};
        st.name = '';
        st.maxPrice = '';
        pv = null;
        diff = null;
        render();
      },
    },
    h('span', { class: 'n', text: spuName(x) }),
    h('span', { class: 'm' },
      multi ? h('span', { class: 'mono', text: x.scope }) : null,
      h('span', { text: x.in_stock ? `在架 ${x.in_stock} 件` : '暂无在架' })),
    x.in_stock ? h('span', { class: 'p' }, h('span', { class: 'num', text: fmtPrice(x.low, x.symbol) }), ' 起') : h('span', { class: 'p muted', text: '—' }))));
  }

  // matches 判断配置是否满足勾选,可以跳过某一项:算一个筛选项各取值旁边的数字时,
  // 要看的是「其余条件不变、换成这个取值会剩几个」,否则选了一个取值之后同一行的其他取值全变成 0。
  function matches(sku, skip) {
    for (const [k, vs] of Object.entries(st.sel)) {
      if (k === skip || !vs.length) continue;
      if (!vs.includes(valueOf(sku, k))) return false;
    }
    return true;
  }

  const pool = () => spu.skus.filter((x) => st.all || inStock(x));
  const selected = () => Object.values(st.sel).some((vs) => vs.length);

  function toggle(key, value) {
    const list = st.sel[key] || (st.sel[key] = []);
    const i = list.indexOf(value);
    if (i >= 0) list.splice(i, 1);
    else list.push(value);
    if (!list.length) delete st.sel[key];
    render();
  }

  function renderFacets() {
    const rows = spu.facets.map((f) => {
      const base = pool().filter((x) => matches(x, f.key));
      return h('div', { class: 'facet', role: 'group', 'aria-label': f.legend || f.key },
        h('span', { class: 'lbl', text: f.legend || f.key, title: f.key }),
        h('div', { class: 'opts' }, f.values.map((v) => {
          const n = base.filter((x) => valueOf(x, f.key) === v.value).length;
          const on = (st.sel[f.key] || []).includes(v.value);
          // 当前条件下没有配置的取值仍然可选:勾上它是在说「以后上架了通知我」。
          return h('button', {
            class: ['opt', n === 0 && 'ghost'], type: 'button', 'aria-pressed': String(on),
            title: n === 0 ? '当前条件下没有这样的配置。仍然可以勾选,等它上架时通知。' : '',
            onclick: () => toggle(f.key, v.value),
          }, cap(v.value), h('span', { class: 'c', text: n }));
        })));
    });
    facetsEl.replaceChildren(
      h('div', { class: 'row-between' },
        h('h2', { text: spuName(spu) }),
        h('div', { class: 'facet-tools' },
          selected() ? h('button', { class: 'linkish', type: 'button', onclick: () => { st.sel = {}; render(); } }, '清空条件') : null,
          h('div', { class: 'seg', role: 'group', 'aria-label': '显示范围' },
            h('button', { type: 'button', 'aria-pressed': String(!st.all), onclick: () => { st.all = false; render(); } }, '在架'),
            h('button', { type: 'button', 'aria-pressed': String(st.all), disabled: !data.history_enabled, title: data.history_enabled ? '' : '历史档案未开启,查不到已下架的配置', onclick: () => { st.all = true; render(); } }, '含已下架')))),
      ...(rows.length ? rows : [h('p', { class: 'hint', text: '这个机型没有可筛选的规格。' })]),
      h('p', { class: 'hint', text: '同一行里勾多个是「任一即可」,不同行之间是「同时满足」;一行都不勾表示不限。数字是这样的配置有几个。' }));
  }

  function renderList() {
    const shown = pool().filter((x) => matches(x));
    const on = shown.filter(inStock).length;
    const head = h('div', { class: 'card-head' },
      h('h2', { text: selected() ? '符合条件的配置' : '全部配置' }),
      h('span', { text: st.all ? `在架 ${on} 个 · 已下架 ${shown.length - on} 个` : `在架 ${on} 个` }));
    if (!shown.length) {
      listEl.replaceChildren(head, emptyState('现在没有这样的配置在架',
        selected() ? '条件仍然可以存成规则,等它上架时通知你。' : (st.all ? '' : '切到「含已下架」可以看以前卖过的配置。')));
      return;
    }
    listEl.replaceChildren(head, ...shown.map(skuRow));
  }

  function skuRow(sku) {
    const stock = inStock(sku);
    const spec = specLine(sku);
    const tags = [];
    if (sku.nano) tags.push(h('span', { class: 'tag k-mute', text: '纳米纹理' }));
    for (const r of sku.rules) tags.push(h('span', { class: 'tag k-listed', title: `命中规则「${r}」,有变动会通知`, text: `已关注 · ${r}` }));

    let state;
    if (stock) state = h('span', { class: 'tag k-ok' }, h('span', { class: 'dot' }), sku.items.length > 1 ? `在架 · ${sku.items.length} 个货号` : '在架');
    else state = h('span', { class: 'tag k-mute', text: sku.delisted_at ? `${fmtAgo(sku.delisted_at)}下架` : '已下架' });

    // 史低只在档案里见过别的价位时才有意义:只有一次记录时它就是现价本身。
    let low = null;
    if (sku.sales > 0) {
      if (stock && sku.price <= sku.low && sku.high > sku.low) low = h('small', { class: 'good', text: '现价即史低' });
      else if (sku.low < sku.price) low = h('small', { text: `史低 ${fmtPrice(sku.low, spu.symbol)}` });
      else if (sku.sales > 1) low = h('small', { text: `上架过 ${sku.sales} 次` });
    }

    const hist = new URLSearchParams({ region: spu.region, category: spu.category, sel: sku.key });
    if (spu.model) hist.set('model', spu.model);
    const links = (stock ? sku.items : [{ url: sku.url, part_number: '' }]).map((it) => h('a', {
      class: 'btn sm', href: it.url, target: '_blank', rel: 'noopener noreferrer',
      title: stock ? `在官网打开 ${it.part_number}` : '商品页可能已经失效',
    }, sku.items.length > 1 ? it.part_number : '官网', icon('external', 14)));

    return h('div', { class: ['sku', !stock && 'out'] },
      h('b', { class: 'spec', text: spec || sku.title }),
      h('div', { class: 'state' }, state),
      h('div', { class: 'price' }, h('span', { class: 'num', text: fmtPrice(sku.price, spu.symbol) }), low),
      h('div', { class: 'acts' },
        links,
        data.history_enabled && sku.sales > 0 ? h('a', { class: 'btn sm', href: `#/history?${hist}` }, '价格历史') : null,
        h('button', {
          class: 'btn sm', type: 'button', title: '把条件设成恰好这个配置',
          onclick: () => {
            st.sel = {};
            for (const f of spu.facets) {
              const v = valueOf(sku, f.key);
              if (v) st.sel[f.key] = [v];
            }
            render();
            facetsEl.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
          },
        }, '只选它')),
      // 标题占一整行、不截断:同规格不同外观的配置只有标题末尾不一样(上游的外观维度实测有标错的)。
      h('div', { class: 'sub' },
        spec ? h('span', { class: 't', text: sku.title }) : null,
        tags.length ? h('div', { class: 'tags' }, tags) : null));
  }

  // ---------- 通知规则 ----------

  function autoName() {
    const parts = [spuName(spu)];
    for (const f of spu.facets) {
      const vs = st.sel[f.key];
      if (vs && vs.length) parts.push(vs.map(cap).join('/'));
    }
    return parts.join(' · ');
  }

  function buildRule() {
    const dims = spu.dims.map((d) => ({ key: d.key, values: [...d.values] }));
    for (const f of spu.facets) {
      const vs = st.sel[f.key];
      if (f.key !== CHIPS && vs && vs.length) dims.push({ key: f.key, values: [...vs] });
    }
    return {
      name: st.name.trim() || autoName(),
      // 只监控一个地区时不写 regions:以后在配置里加地区,规则不必跟着改。
      regions: meta.regions.length > 1 ? [spu.region] : [],
      categories: [spu.category],
      dimensions: dims,
      chips: [...(st.sel[CHIPS] || [])],
      min_cpu_cores: 0, min_gpu_cores: 0, title_match: '', min_price: 0,
      max_price: Number(st.maxPrice) || 0,
    };
  }

  // blocked 返回不能据当前机型建规则的原因。
  function blocked() {
    if (!spu.dims.length) return '这些商品上游没给机型,没有条件能圈住它们。要关注其中某一件,到「规则」页用标题正则。';
    if (spu.archive_only) return `${spu.category} 是只归档的分类,不推送通知。把它加进配置的 categories 才能建规则。`;
    if (!rules.writable) return `规则现在只能查看:${rules.reason}`;
    return '';
  }

  const refresh = debounce(async () => {
    if (stopped || !spu || !rules) return;
    const id = spu.id;
    const rule = buildRule();
    const reqs = [api('/api/rules/preview', { method: 'POST', body: { rule } }).catch((err) => ({ error: err.message }))];
    if (!blocked()) {
      reqs.push(api('/api/rules/diff', { method: 'POST', body: { op: 'append', index: 0, rule, hash: rules.hash } })
        .catch((err) => ({ error: err.message })));
    }
    const [p, d] = await Promise.all(reqs);
    if (stopped || !spu || spu.id !== id) return;
    pv = p;
    diff = d || null;
    renderResult();
  }, 250);

  const resultEl = h('div', { class: 'watch-result' });
  const actionEl = h('div', { class: 'watch-result' });

  function renderPanel() {
    const why = blocked();
    const name = h('input', { class: 'input', id: 'watch-name', value: st.name, placeholder: autoName(), autocomplete: 'off', disabled: !!why });
    name.addEventListener('input', () => { st.name = name.value; refresh(); });
    const price = h('input', {
      class: 'input', id: 'watch-max', type: 'number', min: '0', step: 'any', inputmode: 'decimal',
      value: st.maxPrice, placeholder: '不限', disabled: !!why,
    });
    price.addEventListener('input', () => { st.maxPrice = price.value; refresh(); });

    const covered = new Map();
    for (const sku of spu.skus.filter((x) => matches(x))) for (const r of sku.rules) covered.set(r, (covered.get(r) || 0) + 1);

    panelEl.replaceChildren(...[
      resultEl,
      why ? h('p', { class: 'note', text: why }) : null,
      why ? null : h('div', { class: 'card watch-form' },
        h('div', { class: 'field' }, h('label', { class: 'lbl', for: 'watch-name', text: '规则名称' }), name,
          h('span', { class: 'hint', text: '留空就用自动生成的这个名字。推送里会写明命中了哪条规则。' })),
        h('div', { class: 'field' }, h('label', { class: 'lbl', for: 'watch-max', text: `价格上限(${spu.symbol.trim()})` }), price,
          h('span', { class: 'hint', text: '只在标价不高于它时通知。' }))),
      actionEl,
      covered.size ? h('div', { class: 'card watch-rules' },
        h('b', { text: '这些配置已经有规则在管' }),
        [...covered].map(([r, n]) => h('a', { class: 'row', href: '#/rules' }, h('span', { text: r }), h('span', { class: 'muted', text: `${n} 个配置` }))),
        h('span', { class: 'hint', text: '规则之间任一命中即推送,重复关注不会推两遍。' })) : null,
    ].filter(Boolean));
    renderResult();
  }

  function renderResult() {
    const why = blocked();
    const later = spu.skus.filter((x) => !inStock(x) && matches(x)).length;
    const dark = h('div', { class: 'pv-dark' },
      h('div', null,
        h('span', { class: 'k', text: '这组条件当前在架可命中' }),
        h('div', { class: 'big num' }, !pv || pv.error ? '—' : fmtCount(pv.hits), h('small', { text: ' 件' })),
        h('span', { class: 'k', text: selected() ? '命中的配置上架、降价、下架时通知' : `没勾任何条件:${spuName(spu)} 的全部配置都会通知` })),
      pv && pv.error ? h('p', { class: 'err', text: pv.error }) : null,
      later && data.history_enabled ? h('p', { text: `另有 ${later} 个以前卖过的配置也在条件内,再上架时同样会通知。` }) : null);

    const parts = [dark];
    for (const m of (pv && pv.missing) || []) {
      parts.push(h('p', { class: 'note', text: `另有 ${m.count} 件缺少 ${m.key},会被当作不匹配。按内存筛选时,开启 http.fill_missing_memory 可以补齐。` }));
    }
    resultEl.replaceChildren(...parts);
    if (!why && diff) {
      const lines = diff.error
        ? [h('div', { class: 'del', text: diff.error })]
        : diff.lines.filter((l) => l.op === '+').map((l) => h('div', { class: 'add', text: l.text }));
      actionEl.replaceChildren(
        h('pre', { class: 'diff', 'aria-label': '将写入配置文件的规则' }, lines),
        h('button', {
          class: 'btn lg primary', type: 'button', disabled: saving || !!diff.error || !pv || !!pv.error,
          onclick: save,
        }, saving ? '正在保存…' : '创建通知规则'),
        h('span', { class: 'hint', text: `追加到 ${rules.path.split('/').pop()} 的规则末尾,其余内容原样保留。从下一轮起生效,不用重启;已经在架的不会被当成新上架推送。` }));
    } else {
      actionEl.replaceChildren();
    }
  }

  async function save() {
    if (saving) return;
    saving = true;
    renderResult();
    const rule = buildRule();
    try {
      await api('/api/rules/save', { method: 'POST', body: { op: 'append', index: 0, rule, hash: rules.hash } });
      toast(`已创建规则「${rule.name}」,从下一轮起生效`);
      st.name = '';
      st.maxPrice = '';
      diff = null;
      await load();
    } catch (err) {
      toast(err.status === 409 ? err.message : `保存失败:${err.message}`, { bad: true });
      if (err.status === 409) await load();
    } finally {
      saving = false;
      if (!stopped && spu) renderResult();
    }
  }

  load();
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}
