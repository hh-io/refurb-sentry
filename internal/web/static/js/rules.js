// 规则:查看、编辑、新建、删除,保存前看 diff,保存后不重启即生效。
//
// 编辑器的取值候选来自当前在售商品(与 -list-dims 同源),右侧实时算出「逐条加上条件后还剩几件」。
// 规则写错的表现是永远静默不命中,这里的每个设计都在把「静默」变成看得见的数字。
import { api, h, icon, emptyState, toast, debounce, popover, fmtPrice, fmtCount, navCount } from './lib.js';

const cap = (v) => (v ? v.replace(/(\d)(gb|tb)$/i, (_, d, u) => d + u.toUpperCase()) : '');
const clone = (v) => JSON.parse(JSON.stringify(v));
const NEW = 'new';

function blankRule(categories) {
  return {
    name: '', regions: [], categories: categories.length === 1 ? [...categories] : [],
    dimensions: [], chips: [], min_cpu_cores: 0, min_gpu_cores: 0, min_memory_gb: 0, min_storage_gb: 0,
    title_match: '', min_price: 0, max_price: 0, urgent: false,
  };
}

// canon 把规则整理成可比较的形态:网页上删光取值与没写这一项是同一个意思。
function canon(r) {
  return JSON.stringify({
    ...r,
    regions: r.regions || [], categories: r.categories || [], chips: r.chips || [],
    dimensions: (r.dimensions || []).map((d) => ({ key: d.key, values: d.values || [] })),
  });
}

export function mount(view, { params }) {
  let data = null;
  let sel = 0;
  const drafts = new Map();
  let pv = null;
  let diff = null;
  let armedDelete = false;
  let saving = false;
  let stopped = false;
  let closePop = null;

  const sub = h('p', { text: '高级编辑:直接编辑规则的全部字段,包括标题正则与任意维度。规则之间任一命中即推送;一条规则内的条件必须同时满足。' });
  const pathTag = h('span', { class: 'tag k-mute lg mono' });
  const notes = h('div', { class: 'notes' });
  const listEl = h('div', { class: 'rule-list' });
  const editorEl = h('form', { class: 'card editor', novalidate: true, onsubmit: (e) => e.preventDefault() });
  const previewEl = h('div', { class: 'preview', 'aria-live': 'polite' });
  const saveEl = h('section', { class: 'card savebar', hidden: true, 'aria-label': '待保存的修改' });
  view.append(
    h('header', { class: 'page-head' }, h('div', null, h('h1', { text: '高级编辑' }), sub), pathTag),
    notes,
    h('section', { class: 'rules-grid' }, listEl, editorEl, previewEl),
    saveEl,
  );

  const key = () => (sel === NEW ? NEW : String(sel));
  const original = () => (sel === NEW ? blankRule(data.categories) : data.rules[sel]?.rule);
  const draft = () => drafts.get(key()) || original();
  const isDirty = (k) => {
    const d = drafts.get(k);
    if (!d) return false;
    const o = k === NEW ? blankRule(data.categories) : data.rules[Number(k)]?.rule;
    return k === NEW || canon(d) !== canon(o);
  };
  const editable = () => data.writable && (sel === NEW || data.rules[sel]?.editable);

  function edit(fn, { redraw = true } = {}) {
    const d = clone(draft());
    fn(d);
    drafts.set(key(), d);
    armedDelete = false;
    if (redraw) renderEditor();
    renderList();
    refresh();
  }

  async function load({ keepSel = true } = {}) {
    try {
      data = await api('/api/rules');
    } catch (err) {
      view.replaceChildren(emptyState('读取规则失败', err.message));
      return;
    }
    navCount(data.rules.length);
    if (!keepSel || (sel !== NEW && sel >= data.rules.length)) sel = data.rules.length ? 0 : NEW;
    renderAll();
  }

  function renderAll() {
    pathTag.textContent = `${data.path} · ${data.writable ? '可写' : '只读'}`;
    const n = [];
    if (!data.writable) n.push(h('p', { class: 'note', text: `只能查看:${data.reason}` }));
    if (data.drift) {
      n.push(h('p', {
        class: 'note',
        text: '配置文件里的规则与正在生效的不一致:文件在启动之后被手工改过。在这里保存任意一条,文件里的全部规则会一起生效;不想这样就先重启进程。',
      }));
    }
    if (!data.rules.length) n.push(h('p', { class: 'note info', text: '还没有配置规则:所选范围内的全部变动都会推送。' }));
    notes.replaceChildren(...n);
    renderList();
    renderEditor();
    refresh();
  }

  function renderList() {
    const items = data.rules.map((r, i) => {
      const unseenDims = r.unseen.filter((u) => !u.startsWith('chips='));
      let tag;
      if (r.hits > 0) tag = h('span', { class: 'tag k-ok', text: `命中 ${r.hits}` });
      else if (unseenDims.length) tag = h('span', { class: 'tag k-warn', title: unseenDims.join('\n'), text: `${unseenDims[0].split('=')[1]} 从未出现` });
      else tag = h('span', { class: 'tag k-mute', text: '暂无命中' });
      const cats = (r.rule.categories || []).join(', ') || '全部分类';
      return h('button', {
        class: 'rule', type: 'button', 'aria-current': String(sel === i),
        onclick: () => select(i),
      },
      h('div', { class: 'top' },
        h('span', { class: 'name', text: r.rule.name || `规则 ${i + 1}` }),
        isDirty(String(i)) ? h('span', { class: 'dirty', title: '有未保存的修改' }) : null),
      h('div', { class: 'meta' },
        h('span', { class: 'mono', text: cats }), tag,
        r.editable ? null : h('span', { class: 'tag k-mute', text: '只读', title: r.reason || data.reason || '' })));
    });
    const add = h('button', {
      class: 'btn dashed lg', type: 'button', disabled: !data.writable,
      onclick: () => select(NEW),
    }, '+ 新建规则');
    if (sel === NEW) {
      items.push(h('button', { class: 'rule', type: 'button', 'aria-current': 'true' },
        h('div', { class: 'top' }, h('span', { class: 'name', text: draft().name || '新规则' }), h('span', { class: 'dirty' })),
        h('div', { class: 'meta' }, h('span', { class: 'tag k-listed', text: '未保存' }))));
    }
    listEl.replaceChildren(add, ...items);
  }

  function select(i) {
    if (sel === i) return;
    sel = i;
    armedDelete = false;
    pv = null;
    diff = null;
    renderList();
    renderEditor();
    refresh();
    if (matchMedia('(max-width: 900px)').matches) editorEl.scrollIntoView({ behavior: 'smooth' });
  }

  // 编辑器里的候选取值来自规则所限范围内的在售商品,多个范围时合并计数。
  function catalogFor(d) {
    const regions = (d.regions || []).map((x) => x.toUpperCase());
    const cats = (d.categories || []).map((x) => x.toLowerCase());
    const scopes = data.catalog.filter((c) =>
      (!regions.length || regions.includes(c.region)) && (!cats.length || cats.includes(c.category)));
    const dims = new Map();
    const chips = new Map();
    for (const sc of scopes) {
      for (const dm of sc.dims) {
        const e = dims.get(dm.key) || { key: dm.key, legend: dm.legend, values: new Map() };
        if (!e.legend && dm.legend) e.legend = dm.legend;
        for (const v of dm.values) e.values.set(v.value, (e.values.get(v.value) || 0) + v.count);
        dims.set(dm.key, e);
      }
      for (const c of sc.chips) chips.set(c.value, (chips.get(c.value) || 0) + c.count);
    }
    return { scopes, dims, chips };
  }

  // 重绘编辑器时把焦点还回原来的控件,键盘操作不会每点一下就跳回页首。
  function renderEditor() {
    const fid = document.activeElement?.dataset?.fid;
    closePop?.();
    closePop = null;
    if (sel !== NEW && !data.rules[sel]) {
      editorEl.replaceChildren(emptyState('还没有规则', data.writable ? '点左边的「新建规则」加一条。' : ''));
      return;
    }
    const d = draft();
    const cat = catalogFor(d);
    const ro = !editable();
    const fs = h('fieldset', { disabled: ro });

    const name = h('input', { class: 'input name-input', id: 'rule-name', 'data-fid': 'name', value: d.name, placeholder: '比如:MacBook Pro 高配', autocomplete: 'off' });
    name.addEventListener('input', () => edit((x) => { x.name = name.value; }, { redraw: false }));

    const toggles = (field, options, label) => h('div', { class: 'opts', role: 'group', 'aria-label': label },
      options.map((o) => h('button', {
        class: 'opt', type: 'button', 'data-fid': `${field}:${o}`,
        'aria-pressed': String((d[field] || []).includes(o)),
        onclick: () => edit((x) => {
          const list = x[field] || (x[field] = []);
          const i = list.indexOf(o);
          if (i >= 0) list.splice(i, 1);
          else list.push(o);
        }),
      }, o)));

    const sections = [
      h('div', { class: 'field' }, h('label', { class: 'lbl', for: 'rule-name', text: '规则名称' }), name,
        h('span', { class: 'hint', text: '推送里会写明命中了哪条规则。' })),
      h('fieldset', null,
        h('div', { class: 'row-between' }, h('span', { class: 'lbl', text: '分类' }), h('span', { class: 'hint', text: '都不选 = 不限分类' })),
        toggles('categories', data.categories, '分类')),
    ];
    if (data.regions.length > 1) {
      sections.push(h('fieldset', null,
        h('div', { class: 'row-between' }, h('span', { class: 'lbl', text: '地区' }), h('span', { class: 'hint', text: '都不选 = 不限地区' })),
        toggles('regions', data.regions, '地区')));
    }
    sections.push(dimensionsSection(d, cat), chipsSection(d, cat), moreSection(d));
    if (sel !== NEW && editable()) sections.push(deleteSection());
    if (!editable() && sel !== NEW) {
      const r = data.rules[sel];
      sections.unshift(h('p', { class: 'note', text: r.reason || data.reason || '这条规则只能在配置文件里改。' }));
    }
    fs.append(...sections);
    editorEl.replaceChildren(fs);
    if (fid) editorEl.querySelector(`[data-fid="${CSS.escape(fid)}"]`)?.focus();
  }

  function dimensionsSection(d, cat) {
    const scopeText = cat.scopes.map((s) => s.scope).join('、');
    const blocks = (d.dimensions || []).map((dm, di) => {
      const known = cat.dims.get(dm.key);
      const values = known ? [...known.values.entries()] : [];
      const extra = dm.values.filter((v) => !known?.values.has(v)).map((v) => [v, 0]);
      const opts = [...values, ...extra].map(([v, n]) => {
        const on = dm.values.includes(v);
        return h('button', {
          class: ['opt', n === 0 && 'ghost'], type: 'button', 'aria-pressed': String(on), 'data-fid': `dim:${dm.key}:${v}`,
          title: n === 0 ? '当前没有在售。新品还没上架时正常;若是写错了,这个取值永远不会命中。' : '',
          onclick: () => edit((x) => {
            const vs = x.dimensions[di].values;
            const i = vs.indexOf(v);
            if (i >= 0) vs.splice(i, 1);
            else vs.push(v);
          }),
        }, v, h('span', { class: 'c', text: n }));
      });
      const custom = h('input', { class: 'add-value', placeholder: '+ 其他取值', 'aria-label': `为 ${dm.key} 添加其他取值`, 'data-fid': `dimadd:${dm.key}` });
      custom.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter' || !custom.value.trim()) return;
        e.preventDefault();
        const v = custom.value.trim();
        edit((x) => { if (!x.dimensions[di].values.includes(v)) x.dimensions[di].values.push(v); });
      });
      return h('div', { class: 'dim' },
        h('div', { class: 'dim-head' },
          h('span', null, h('span', { class: 'mono', text: dm.key }), known?.legend ? h('span', { class: 'legend-txt', text: known.legend }) : null),
          h('button', {
            class: 'icon-btn', type: 'button', 'aria-label': `删除维度 ${dm.key}`,
            onclick: () => edit((x) => { x.dimensions.splice(di, 1); }),
          }, icon('close', 16))),
        h('div', { class: 'opts' }, opts, custom),
        known ? null : h('span', { class: 'hint', text: `当前在售商品里没有 ${dm.key} 这个维度:键名写错的话,这条规则永远不会命中。` }));
    });

    const used = new Set((d.dimensions || []).map((x) => x.key));
    const addBtn = h('button', { class: 'chip-add', type: 'button', 'aria-haspopup': 'dialog' }, '+ 添加维度');
    addBtn.addEventListener('click', () => {
      if (closePop) {
        closePop();
        closePop = null;
        return;
      }
      const choices = [...cat.dims.values()].filter((x) => !used.has(x.key));
      const custom = h('input', { class: 'input', placeholder: '或输入键名,回车添加', 'aria-label': '自定义维度键名' });
      custom.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter' || !custom.value.trim()) return;
        e.preventDefault();
        const k = custom.value.trim();
        closePop?.();
        closePop = null;
        if (!used.has(k)) edit((x) => { (x.dimensions || (x.dimensions = [])).push({ key: k, values: [] }); });
      });
      closePop = popover(addBtn, [
        h('div', null, h('h3', { text: '当前在售商品有这些维度' }),
          choices.length ? h('div', { class: 'opts' }, choices.map((c) => h('button', {
            class: 'opt', type: 'button',
            onclick: () => {
              closePop?.();
              closePop = null;
              edit((x) => { (x.dimensions || (x.dimensions = [])).push({ key: c.key, values: [] }); });
            },
          }, c.key, c.legend ? h('span', { class: 'c', text: c.legend }) : null))) : h('p', { class: 'hint', text: '都已经加上了。' })),
        custom,
      ], editorEl);
      custom.focus();
    });

    return h('fieldset', null,
      h('div', { class: 'row-between' },
        h('span', { class: 'lbl', text: '维度' }),
        h('span', { class: 'hint', text: scopeText ? `取值来自 ${scopeText} 当前在售 · 数字是件数` : '当前没有在售数据' })),
      h('span', { class: 'hint', text: '同一维度里选多个是「任一即可」,不同维度之间是「同时满足」。虚线框表示当前没有在售,但仍会保留在规则里。' }),
      blocks,
      h('div', null, addBtn));
  }

  function chipsSection(d, cat) {
    const chips = d.chips || [];
    const all = [...cat.chips.entries(), ...chips.filter((c) => !cat.chips.has(c)).map((c) => [c, 0])];
    const custom = h('input', { class: 'add-value', placeholder: '+ 其他芯片', 'aria-label': '添加其他芯片', 'data-fid': 'chipadd' });
    custom.addEventListener('keydown', (e) => {
      if (e.key !== 'Enter' || !custom.value.trim()) return;
      e.preventDefault();
      const v = custom.value.trim();
      edit((x) => { (x.chips || (x.chips = [])).includes(v) || x.chips.push(v); });
    });
    return h('fieldset', null,
      h('span', { class: 'lbl', text: '芯片' }),
      h('div', { class: 'opts' }, all.map(([c, n]) => h('button', {
        class: ['opt', n === 0 && 'ghost'], type: 'button', 'aria-pressed': String(chips.includes(c)), 'data-fid': `chip:${c}`,
        onclick: () => edit((x) => {
          const list = x.chips || (x.chips = []);
          const i = list.indexOf(c);
          if (i >= 0) list.splice(i, 1);
          else list.push(c);
        }),
      }, c, h('span', { class: 'c', text: n }))), custom),
      h('span', { class: 'hint', text: '芯片从标题解析,不做合法性校验:尚未发布的型号可以提前写上。' }));
  }

  function moreSection(d) {
    const num = (field, label, ph, step = '1') => {
      const id = `rule-${field}`;
      const input = h('input', {
        class: 'input', id, type: 'number', min: '0', step, inputmode: 'decimal', 'data-fid': field,
        placeholder: ph, value: d[field] ? String(d[field]) : '',
      });
      input.addEventListener('input', () => edit((x) => { x[field] = Number(input.value) || 0; }, { redraw: false }));
      return h('div', { class: 'field' }, h('label', { class: 'lbl', for: id, text: label }), input);
    };
    const title = h('input', {
      class: 'input mono', id: 'rule-title', 'data-fid': 'title', value: d.title_match || '',
      placeholder: '例如 Studio\\s*Display\\s*XDR', spellcheck: 'false', autocomplete: 'off',
    });
    title.addEventListener('input', () => edit((x) => { x.title_match = title.value; }, { redraw: false }));
    return h('div', { class: 'more' },
      num('min_price', '价格下限', '不限', 'any'),
      num('max_price', '价格上限', '不限', 'any'),
      num('min_cpu_cores', 'CPU 核心数下限', '不限'),
      num('min_gpu_cores', 'GPU 核心数下限', '不限'),
      num('min_memory_gb', '内存下限(GB)', '不限'),
      num('min_storage_gb', '存储下限(GB,1TB 填 1024)', '不限'),
      h('div', { class: 'field wide' }, h('label', { class: 'lbl', for: 'rule-title', text: '标题正则' }), title,
        h('span', { class: 'hint', text: '维度里没有的信息(颜色文案、表带)只能靠标题。跑在归一化后的标题上,空白建议写成 \\s*。' })),
      h('div', { class: 'field wide' }, h('span', { class: 'lbl', text: '推送方式' }),
        h('div', { class: 'opts' }, h('button', {
          class: 'opt', type: 'button', 'aria-pressed': String(Boolean(d.urgent)), 'data-fid': 'urgent',
          onclick: () => edit((x) => { x.urgent = !x.urgent; }),
        }, '重要警告')),
        h('span', { class: 'hint', text: '命中时 Bark 静音也会响,铃声循环 30 秒。留给最想要的那一款,需在 Bark App 里授予重要警告权限。' })));
  }

  function deleteSection() {
    const last = data.rules.length === 1;
    const btn = h('button', {
      class: ['btn', 'danger', armedDelete && 'armed'], type: 'button',
      onclick: () => {
        if (!armedDelete) {
          armedDelete = true;
          renderEditor();
          refresh();
          return;
        }
        save('delete');
      },
    }, armedDelete ? '确认删除' : '删除这条规则');
    const tips = [armedDelete ? '再点一次才会删除。' : '规则上方的说明注释会保留在文件里,不需要可以手动删。'];
    if (last) tips.push('这是最后一条规则:删掉之后,所选范围内的全部变动都会推送。');
    return h('div', { class: 'danger-zone' }, btn,
      armedDelete ? h('button', { class: 'btn', type: 'button', onclick: () => { armedDelete = false; renderEditor(); refresh(); } }, '取消') : null,
      h('span', { class: 'hint', text: tips.join(' ') }));
  }

  // ---------- 预览与 diff ----------

  const refresh = debounce(async () => {
    if (stopped || !data) return;
    const d = draft();
    const k = key();
    const reqs = [api('/api/rules/preview', { method: 'POST', body: { rule: d } }).catch((err) => ({ error: err.message }))];
    const op = armedDelete ? 'delete' : sel === NEW ? 'append' : isDirty(k) ? 'replace' : '';
    if (op && data.writable) {
      reqs.push(api('/api/rules/diff', {
        method: 'POST', body: { op, index: sel === NEW ? 0 : sel, rule: d, hash: data.hash },
      }).catch((err) => ({ error: err.message })));
    }
    const [p, df] = await Promise.all(reqs);
    if (stopped || key() !== k) return;
    pv = p;
    diff = df ? { ...df, op } : null;
    renderPreview();
    renderSave();
  }, 250);

  function renderPreview() {
    if (!pv) return;
    const base = pv.funnel?.[0]?.count || 0;
    const dark = h('div', { class: 'pv-dark' },
      h('div', null,
        h('span', { class: 'k', text: '当前在架可命中' }),
        h('div', { class: 'big num' }, pv.error ? '—' : fmtCount(pv.hits), h('small', { text: ' 件' })),
        h('span', { class: 'k', text: pv.scope ? `基于 ${pv.scope} 的最新一轮数据` : '规则所限的范围不在监控之内' })),
      pv.error ? h('p', { class: 'err', text: pv.error }) : h('div', { class: 'funnel' }, (pv.funnel || []).map((f) => {
        const fill = h('div', { class: ['fill', f.count === 0 && 'zero'] });
        fill.style.width = base ? `${Math.max(1, (f.count / base) * 100)}%` : '0';
        return h('div', { class: 'step' },
          h('div', { class: 'row' }, h('span', { text: f.label, title: f.label }), h('span', { text: fmtCount(f.count) })),
          h('div', { class: 'track' }, fill));
      })),
      h('p', { text: '逐条套用条件后剩下的件数。哪一步掉到 0,就是哪个条件写错了或暂时没货。' }));

    const parts = [dark];
    const d = draft();
    const noCond = !(d.dimensions || []).length && !(d.chips || []).length && !d.title_match &&
      !d.min_price && !d.max_price && !d.min_cpu_cores && !d.min_gpu_cores && !d.min_memory_gb && !d.min_storage_gb;
    if (!pv.error && noCond) {
      parts.push(h('p', { class: 'note', text: '这条规则还没有任何条件:范围内的每一次上架、降价、下架都会推送给你。' }));
    }
    if (!pv.error && pv.items.length) {
      parts.push(h('div', { class: 'card hits' },
        h('b', { text: pv.hits > pv.items.length ? `命中的商品(最便宜的 ${pv.items.length} 件)` : '命中的商品' }),
        pv.items.map((it) => h('div', { class: 'hit-item' },
          h('span', { class: 't', text: it.title }),
          h('div', { class: 'b' },
            h('span', { text: [it.scope, cap(it.memory), cap(it.storage)].filter(Boolean).join(' · ') }),
            h('span', { class: 'num', text: fmtPrice(it.price, it.symbol) }))))));
    }
    for (const m of pv.missing || []) {
      parts.push(h('p', { class: 'note', text: `另有 ${m.count} 件缺少 ${m.key},会被当作不匹配。按内存过滤时,开启 http.fill_missing_memory 可以补齐。` }));
    }
    const unseen = (pv.unseen || []);
    if (unseen.length) {
      parts.push(h('p', { class: 'note info', text: `当前没有在售:${unseen.join('、')}。新品还没上架时正常;如果是写错了,它们永远不会命中。` }));
    }
    previewEl.replaceChildren(...parts);
  }

  function renderSave() {
    const show = diff && (diff.lines || diff.error);
    saveEl.hidden = !show;
    if (!show) return;
    const lines = diff.error
      ? [h('div', { class: 'del', text: diff.error })]
      : diff.lines.map((l) => h('div', {
        class: l.op === '+' ? 'add' : l.op === '-' ? 'del' : l.op === '…' ? 'gap' : null,
        text: l.op === '…' ? '  …' : `${l.op} ${l.text}`,
      }));
    const changed = diff.lines ? diff.lines.filter((l) => l.op === '+' || l.op === '-').length : 0;
    const title = diff.op === 'delete' ? '删除这条规则' : diff.op === 'append' ? '新增一条规则' : `${changed} 行改动`;
    saveEl.replaceChildren(
      h('pre', { class: 'diff', 'aria-label': '配置文件的改动' }, lines),
      h('div', { class: 'side-info' },
        h('div', null,
          h('b', { text: title }),
          h('p', { class: 'hint', text: '只改写这一条规则所在的几行,文件里的注释、空行与 ${VAR} 引用原样保留。保存后从下一轮起生效,不用重启,也不会把已在架的商品当成新上架推送。' })),
        h('div', { class: 'actions' },
          h('button', {
            class: 'btn lg', type: 'button', disabled: saving,
            onclick: () => {
              drafts.delete(key());
              armedDelete = false;
              if (sel === NEW) sel = data.rules.length ? 0 : NEW;
              renderList();
              renderEditor();
              refresh();
            },
          }, '放弃'),
          h('button', {
            class: 'btn lg primary', type: 'button', disabled: saving || !!diff.error,
            onclick: () => save(diff.op),
          }, saving ? '正在保存…' : diff.op === 'delete' ? '确认删除' : `保存到 ${data.path.split('/').pop()}`))));
  }

  async function save(op) {
    if (saving) return;
    saving = true;
    renderSave();
    const d = draft();
    try {
      await api('/api/rules/save', {
        method: 'POST', body: { op, index: sel === NEW ? 0 : sel, rule: d, hash: data.hash },
      });
      toast(op === 'delete' ? '已删除,从下一轮起生效' : '已保存,从下一轮起生效');
      // 删除与新增会改变其余规则的序号,别处的草稿对不上号了,一并丢弃。
      if (op === 'replace') drafts.delete(key());
      else drafts.clear();
      armedDelete = false;
      if (op === 'append') sel = data.rules.length;
      if (op === 'delete') sel = Math.max(0, sel - 1);
      await load();
    } catch (err) {
      toast(err.status === 409 ? `${err.message}` : `保存失败:${err.message}`, { bad: true });
      if (err.status === 409) await load();
    } finally {
      saving = false;
      renderSave();
    }
  }

  // 从提醒页点「高级编辑」进来时带着 sel,直接选中那一条。
  const want = Number(params.get('sel'));
  if (params.has('sel') && Number.isInteger(want) && want >= 0) sel = want;
  load({ keepSel: params.has('sel') });
  return () => {
    stopped = true;
    closePop?.();
  };
}
