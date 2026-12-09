// 提醒:把配置文件里的每条规则写成一句看得懂的话,附上当前命中件数。
//
// 能用提醒条件表达的规则到价格页去改(那里同时看得见会命中哪些配置);
// 用了标题正则、价格下限这类条件的规则交给高级编辑,不在这里硬读,免得悄悄丢掉条件。
import { api, h, emptyState, toast } from './lib.js';
import { K, useKeys, describe, fromRule } from './spec.js';

const EVENT_LABELS = { listed: '上架', price_drop: '降价', delisted: '下架' };

export function mount(view, { meta }) {
  let rules = null;
  let catalog = null;
  let armed = -1;
  let busy = false;
  let stopped = false;

  const events = (meta.events || []).map((e) => EVENT_LABELS[e] || e).join('、');
  const sub = h('p', { text: `任一提醒命中即推送;一条提醒里的条件要同时满足。推送的变动:${events || '全部'}。` });
  const notes = h('div', { class: 'notes' });
  const listEl = h('div', { class: 'alerts', 'aria-live': 'polite' });
  view.append(
    h('header', { class: 'page-head' },
      h('div', null, h('h1', { text: '提醒' }), sub),
      h('div', { class: 'head-right' },
        h('a', { class: 'linkish', href: '#/rules' }, '高级编辑'),
        h('a', { class: 'btn primary', href: '#/prices' }, '+ 新建提醒'))),
    notes, listEl,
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

  function render() {
    const n = [];
    if (!rules.writable) n.push(h('p', { class: 'note', text: `现在只能查看:${rules.reason}` }));
    if (rules.drift) {
      n.push(h('p', { class: 'note', text: '配置文件里的规则与正在生效的不一致:文件在启动之后被手工改过。在这里保存任意一条,文件里的全部规则会一起生效;不想这样就先重启进程。' }));
    }
    if (!rules.rules.length) n.push(h('p', { class: 'note info', text: '还没有任何提醒:监控范围内的全部变动都会推送。到价格页选一个机型设好条件,就只推你关心的配置。' }));
    notes.replaceChildren(...n);

    const hp = helpers();
    if (!rules.rules.length) {
      listEl.replaceChildren(h('div', { class: 'card' }, emptyState('还没有提醒', '到价格页选机型、设条件即可创建。')));
      return;
    }
    listEl.replaceChildren(...rules.rules.map((r, i) => card(r, i, hp)));
  }

  function card(r, i, hp) {
    const rule = r.rule;
    const parts = describe(rule, { modelLabel: hp.modelLabel, legend: hp.legend, symbol: hp.symbolFor(rule) });
    const simple = fromRule(rule, meta.regions);
    const unseen = r.unseen.filter((u) => !u.startsWith('chips='));

    let status;
    if (r.hits > 0) status = h('span', { class: 'tag k-ok' }, h('span', { class: 'dot' }), `当前在架命中 ${r.hits} 件`);
    else status = h('span', { class: 'tag k-mute', text: '当前没有在架的' });

    const editable = rules.writable && r.editable;
    const actions = [];
    if (simple.ok) {
      actions.push(h('a', { class: 'btn sm', href: `#/prices?edit=${i}` }, editable ? '编辑' : '查看'));
    } else {
      actions.push(h('a', { class: 'btn sm', href: `#/rules?sel=${i}`, title: `这条提醒${simple.reason},要在高级编辑里改` }, '高级编辑'));
    }
    if (editable) {
      actions.push(h('button', {
        class: ['btn sm', armed === i && 'danger'], type: 'button', disabled: busy,
        onclick: () => (armed === i ? remove(i) : arm(i)),
      }, armed === i ? '确认删除' : '删除'));
      if (armed === i) actions.push(h('button', { class: 'linkish', type: 'button', onclick: () => arm(-1) }, '取消'));
    }

    return h('article', { class: 'card alert' },
      h('div', { class: 'al-top' },
        h('h3', { text: rule.name || `规则 ${i + 1}` }),
        status),
      h('ul', { class: 'al-conds' }, parts.map((p) => h('li', { text: p }))),
      unseen.length ? h('p', { class: 'note', text: `${unseen.map((u) => u.replace('=', ' = ')).join('、')} 在当前在售商品里从没出现过。可能只是还没上架,也可能是键名或取值写错了。` }) : null,
      !r.editable && r.reason ? h('p', { class: 'hint', text: `只读:${r.reason}` }) : null,
      h('div', { class: 'al-acts' }, actions));
  }

  function arm(i) {
    armed = i;
    render();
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
      await load();
    }
  }

  load();
  return () => {
    stopped = true;
  };
}
