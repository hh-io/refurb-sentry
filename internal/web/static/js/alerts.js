// 提醒:配置文件里的每条规则一行,附当前命中件数与体检结果,展开看命中了哪些配置。
//
// 能用筛选条件表达的规则到价格页去改(那里同时看得见会命中哪些配置);
// 用了标题正则、价格下限这类条件的规则交给高级编辑,不在这里硬读,免得悄悄丢掉条件。
// 体检只做从规则本身推得出的判断,命中与否仍以 /api/rules 与 /api/rules/preview 的结论为准。
import { api, h, icon, emptyState, toast, fmtPrice, fmtAgo, navCount } from './lib.js';
import { K, useKeys, describe, fromRule, fmtCap, fmtSize } from './spec.js';

const EVENT_LABELS = { listed: '上架', price_drop: '降价', delisted: '下架' };
const TABS = [['all', '全部'], ['hit', '有在架命中'], ['warn', '需要留意'], ['idle', '等待上架']];
const PREVIEW_ROWS = 12;

// condKey 是规则去掉名称与标题正则后的条件指纹,用来找出「只差标题正则」的几条:
// 通常是一条兜底、几条细分。一件商品命中几条也只推一次,所以这只是可以合并的提示。
function condKey(rule) {
  const { name, title_match: _t, ...rest } = rule;
  // 空数组、null、0、空串都是「没设」,一律归成 null 再比。
  const norm = (v) => {
    if (Array.isArray(v)) return v.length ? v.map(norm).sort((a, b) => JSON.stringify(a).localeCompare(JSON.stringify(b))) : null;
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).sort().map(([k, x]) => [k, norm(x)]));
    return v || null;
  };
  return JSON.stringify(norm(rest));
}

function inTab(c, tab) {
  if (tab === 'hit') return c.hit;
  if (tab === 'warn') return c.warn.length > 0;
  if (tab === 'idle') return !c.hit && !c.warn.length;
  return true;
}

export function mount(view, { meta }) {
  let rules = null;
  let catalog = null;
  let skuIndex = new Map();
  let armed = -1;
  let busy = false;
  let stopped = false;
  let tab = 'all';
  let open = -1;
  const previews = new Map();

  const events = (meta.events || []).map((e) => EVENT_LABELS[e] || e).join('、');
  const sub = h('p', { text: `任一条命中即推送 · 一条里的条件要同时满足 · 推送的变动:${events || '全部'}` });
  const notes = h('div', { class: 'notes' });
  const kpiEl = h('div', { class: 'rk' });
  const tabsEl = h('div', { class: 'rtabs', role: 'group', 'aria-label': '按状态筛选' });
  const listEl = h('section', { class: 'card rtable', 'aria-live': 'polite' });
  view.append(
    h('header', { class: 'page-head' },
      h('div', null, h('h1', { text: '提醒' }), sub),
      h('div', { class: 'head-right' },
        h('a', { class: 'btn sm', href: '#/rules' }, '高级编辑'),
        h('a', { class: 'btn sm primary', href: '#/prices' }, '+ 从价格页新建'))),
    notes, kpiEl, tabsEl, listEl,
    h('p', { class: 'hint', text: '「取值没出现过」只说明当前在售商品里没有这个取值:可能是新品还没上架,也可能是键名或取值写错了。' }),
  );

  async function load() {
    try {
      [rules, catalog] = await Promise.all([api('/api/rules'), api('/api/catalog')]);
    } catch (err) {
      view.replaceChildren(emptyState('读取提醒失败', err.message));
      return;
    }
    if (stopped) return;
    useKeys(catalog.keys);
    navCount(rules.rules.length);
    skuIndex = new Map();
    for (const spu of catalog.spus) for (const sku of spu.skus) skuIndex.set(sku.key, { sku, spu });
    previews.clear();
    render();
  }

  function helpers() {
    const labels = new Map();
    const symbols = new Map();
    for (const spu of catalog.spus) {
      if (spu.model) labels.set(spu.model, spu.label);
      if (!symbols.has(spu.region)) symbols.set(spu.region, spu.symbol);
    }
    const legends = new Map([[K.model, '机型']]);
    for (const sc of rules.catalog) for (const d of sc.dims) if (d.legend && !legends.has(d.key)) legends.set(d.key, d.legend);
    return {
      modelLabel: (m) => labels.get(m) || m,
      legend: (k) => legends.get(k) || k,
      symbolFor: (r) => symbols.get((r.regions || [])[0] || meta.regions[0]) || '',
    };
  }

  // checkup 给每条规则做体检。warn 是可能让提醒静默失效的问题,info 只是说明。
  function checkup() {
    const byCond = new Map();
    rules.rules.forEach((r, i) => {
      const k = condKey(r.rule);
      if (!byCond.has(k)) byCond.set(k, []);
      byCond.get(k).push(i);
    });
    return rules.rules.map((r, i) => {
      const warn = [];
      const info = [];
      const values = r.unseen.filter((u) => !u.startsWith('chips=')).map((u) => u.replace('=', ' = '));
      const chips = r.unseen.filter((u) => u.startsWith('chips=')).map((u) => u.slice(6));
      if (values.length) warn.push(`取值没出现过:${values.join('、')}`);
      if (chips.length) info.push(`芯片还没上架过:${chips.join('、')}`);
      const twins = byCond.get(condKey(r.rule)).filter((j) => j !== i);
      const nameOf = (j) => rules.rules[j].rule.name || `规则 ${j + 1}`;
      const same = twins.filter((j) => (rules.rules[j].rule.title_match || '') === (r.rule.title_match || ''));
      const near = twins.filter((j) => !same.includes(j));
      if (same.length) warn.push(`与「${same.map(nameOf).join('」「')}」完全相同,是重复的规则`);
      if (near.length) warn.push(`与「${near.map(nameOf).join('」「')}」条件相同,只差标题正则,可以考虑合并`);
      for (const d of r.rule.dimensions || []) {
        if (d.key === K.memory || d.key === K.storage) {
          info.push(`${d.key === K.memory ? '内存' : '存储'}是逐个列出的取值,以后出的更高档位不会命中;想要「及以上」请改用下限`);
        }
      }
      // 分组可以重叠:有命中但写错了某个取值的规则,既算「有在架命中」也算「需要留意」。
      return { warn, info, hit: r.hits > 0 };
    });
  }

  function render() {
    const n = [];
    if (!rules.writable) n.push(h('p', { class: 'note', text: `现在只能查看:${rules.reason}` }));
    if (rules.drift) {
      n.push(h('p', { class: 'note', text: '配置文件里的规则与正在生效的不一致:文件在启动之后被手工改过。在这里保存任意一条,文件里的全部规则会一起生效;不想这样就先重启进程。' }));
    }
    notes.replaceChildren(...n);

    if (!rules.rules.length) {
      kpiEl.replaceChildren();
      tabsEl.replaceChildren();
      listEl.replaceChildren(emptyState('还没有提醒', '监控范围内的全部变动都会推送。到价格页选机型、设条件,就只推你关心的配置。'));
      return;
    }

    const checks = checkup();
    const count = (k) => checks.filter((c) => inTab(c, k)).length;
    const hitsTotal = rules.rules.reduce((s, r) => s + r.hits, 0);
    kpiEl.replaceChildren(
      kpi('提醒', String(rules.rules.length), ''),
      kpi('有在架命中', String(count('hit')), `共 ${hitsTotal} 件在架`, 'good'),
      kpi('需要留意', String(count('warn')), '取值没出现过,或规则重复', count('warn') ? 'warn' : ''),
      kpi('等待上架', String(count('idle')), '条件正常,只是现在没货'));
    tabsEl.replaceChildren(...TABS.map(([k, label]) => h('button', {
      class: 'pill', type: 'button', 'aria-pressed': String(tab === k), onclick: () => { tab = k; render(); },
    }, label, h('span', { class: 'c', text: String(count(k)) }))));

    const hp = helpers();
    const rows = [h('div', { class: 'rrow rhead' },
      h('span'), h('span', { text: '名称' }), h('span', { text: '条件' }), h('span', { text: '在架命中' }), h('span', { text: '体检' }), h('span', { class: 'r', text: '操作' }))];
    rules.rules.forEach((r, i) => {
      if (!inTab(checks[i], tab)) return;
      rows.push(row(r, i, checks[i], hp));
      if (open === i) rows.push(expanded(r, i));
    });
    if (rows.length === 1) rows.push(emptyState('这一类下没有提醒', ''));
    listEl.replaceChildren(...rows);
  }

  function kpi(k, v, d, cls) {
    return h('div', { class: 'card rk-i' }, h('span', { class: 'k', text: k }), h('b', { class: ['num', cls], text: v }), d ? h('span', { class: 'd', text: d }) : null);
  }

  function row(r, i, check, hp) {
    const rule = r.rule;
    const parts = describe(rule, { modelLabel: hp.modelLabel, legend: hp.legend, symbol: hp.symbolFor(rule) });
    const simple = fromRule(rule, meta.regions);
    const editable = rules.writable && r.editable;
    const acts = [];
    if (simple.ok) acts.push(h('a', { href: `#/prices?edit=${i}` }, editable ? '编辑' : '查看'));
    else acts.push(h('a', { href: `#/rules?sel=${i}`, title: `这条提醒${simple.reason},要在高级编辑里改` }, '高级编辑'));
    if (editable) {
      acts.push(h('button', {
        class: ['linkish', armed === i && 'danger'], type: 'button', disabled: busy,
        onclick: (e) => { e.stopPropagation(); if (armed === i) remove(i); else { armed = i; render(); } },
      }, armed === i ? '确认删除' : '删除'));
      if (armed === i) acts.push(h('button', { class: 'linkish', type: 'button', onclick: (e) => { e.stopPropagation(); armed = -1; render(); } }, '取消'));
    }
    const toggle = () => {
      open = open === i ? -1 : i;
      render();
      if (open === i && !previews.has(i)) loadPreview(i);
    };
    return h('div', { class: ['rrow', open === i && 'open'] },
      h('button', { class: 'icon-btn caret', type: 'button', 'aria-expanded': String(open === i), 'aria-label': `展开「${rule.name}」命中的配置`, onclick: toggle }, open === i ? '▾' : '▸'),
      h('button', { class: 'rname', type: 'button', onclick: toggle },
        h('b', { text: rule.name || `规则 ${i + 1}` }),
        h('span', { class: 'muted', text: parts[0] || '' })),
      h('span', { class: 'rconds' }, parts.slice(1).map((p) => h('span', { class: ['tok', p.startsWith('标题匹配') && 're'], text: p }))),
      h('span', { class: ['rhits num', r.hits ? 'good' : 'muted'] }, r.hits ? [h('span', { class: 'dot' }), `${r.hits} 件`] : '没有'),
      h('span', { class: 'rcheck' },
        check.warn.map((t) => h('span', { class: 'cw', text: t })),
        check.info.map((t) => h('span', { class: 'ci', text: t })),
        !check.warn.length && !check.info.length ? h('span', { class: 'muted', text: '—' }) : null,
        !r.editable && r.reason ? h('span', { class: 'ci', text: `只读:${r.reason}` }) : null),
      h('span', { class: 'racts' }, acts));
  }

  async function loadPreview(i) {
    previews.set(i, null);
    try {
      previews.set(i, await api('/api/rules/preview', { method: 'POST', body: { rule: rules.rules[i].rule } }));
    } catch (err) {
      previews.set(i, { error: err.message });
    }
    if (!stopped && open === i) render();
  }

  function expanded(r, i) {
    const pv = previews.get(i);
    if (!pv) return h('div', { class: 'rexp' }, h('p', { class: 'muted', text: '正在读取命中的配置…' }));
    if (pv.error) return h('div', { class: 'rexp' }, h('p', { class: 'note bad', text: pv.error }));
    const found = pv.skus.map((k) => skuIndex.get(k)).filter(Boolean)
      .sort((a, b) => b.sku.items.length - a.sku.items.length || a.sku.price - b.sku.price);
    const live = found.filter((x) => x.sku.items.length).length;
    const head = h('p', { class: 'muted', text: `命中 ${pv.skus.length} 个配置 · 在架 ${pv.hits} 件` + (found.length > live ? `,另有 ${found.length - live} 个在档案里出现过、现在没货` : '') });
    if (!found.length) {
      return h('div', { class: 'rexp' }, head, h('p', { class: 'muted', text: '还没有任何配置符合:上架时会通知。' }));
    }
    return h('div', { class: 'rexp' }, head,
      h('div', { class: 'rhitlist' }, found.slice(0, PREVIEW_ROWS).map(({ sku, spu }) => {
        const cfg = [spu.label, fmtSize(spu.size), sku.chip, fmtCap(sku.memory), fmtCap(sku.storage), sku.nano ? '纳米纹理' : ''].filter(Boolean).join(' · ');
        const on = sku.items.length > 0;
        return h('div', { class: ['rh', !on && 'off'] },
          h('span', { class: 'cfg', title: sku.title, text: cfg }),
          h('span', { class: 'muted ttl', text: sku.title }),
          h('span', { class: 'num r', text: fmtPrice(sku.price, spu.symbol) }),
          h('span', { class: on ? 'good' : 'muted', text: on ? '在架' : sku.delisted_at ? `${fmtAgo(sku.delisted_at)}下架` : '已下架' }));
      })),
      found.length > PREVIEW_ROWS ? h('p', { class: 'muted', text: `只列出前 ${PREVIEW_ROWS} 个,其余 ${found.length - PREVIEW_ROWS} 个到价格页里看。` }) : null,
      fromRule(r.rule, meta.regions).ok ? h('a', { class: 'rlink', href: `#/prices?edit=${i}` }, '在价格页按这组条件查看 ', icon('external', 12)) : null);
  }

  async function remove(i) {
    if (busy) return;
    busy = true;
    const name = rules.rules[i].rule.name;
    try {
      await api('/api/rules/save', { method: 'POST', body: { op: 'delete', index: i, rule: rules.rules[i].rule, hash: rules.hash } });
      toast(`已删除提醒「${name}」`);
    } catch (err) {
      toast(err.status === 409 ? err.message : `删除失败:${err.message}`, { bad: true });
    } finally {
      busy = false;
      armed = -1;
      open = -1;
      await load();
    }
  }

  load();
  return () => {
    stopped = true;
  };
}
