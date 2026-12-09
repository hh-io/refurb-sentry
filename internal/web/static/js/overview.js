// 运行状态:在架数、自上次日报以来的变动、规则命中、各抓取范围的健康状况与最近变动。
// 数字口径与日报一致,两者本来就是同一件事的两种看法:日报推到手机,这里随时看。
import { api, h, emptyState, fmtPrice, fmtAmount, fmtClock, fmtDate, fmtCount, fmtDuration, toDate } from './lib.js';

const KIND = {
  listed: ['上架', 'k-listed'],
  drop: ['降价', 'k-drop'],
  rise: ['涨价', 'k-mute'],
  delisted: ['下架', 'k-delisted'],
};
const STATUS = { ok: 'k-ok', warn: 'k-warn', bad: 'k-bad', pending: 'k-mute' };
const REFRESH_MS = 15000;

const cap = (v) => (v ? v.replace(/(\d)(gb|tb)$/i, (_, d, u) => d + u.toUpperCase()) : '');

export function mount(view) {
  const sub = h('p', { text: '正在读取运行状态…' });
  const right = h('div', { class: 'head-right' });
  const kpis = h('section', { class: 'kpis', 'aria-label': '关键数字' });
  const events = h('div', { class: 'card events' });
  const scopes = h('div', { class: 'card scopes' });
  view.append(
    h('header', { class: 'page-head' }, h('div', null, h('h1', { text: '运行状态' }), sub), right),
    kpis,
    h('section', { class: 'ov' }, events, scopes),
  );

  let timer = null;
  let ctrl = null;
  let stopped = false;

  async function load() {
    ctrl?.abort();
    ctrl = new AbortController();
    let st;
    try {
      st = await api('/api/status', { signal: ctrl.signal });
    } catch (err) {
      if (err.name === 'AbortError') return;
      kpis.replaceChildren();
      events.replaceChildren(emptyState('读取运行状态失败', err.message));
      scopes.replaceChildren();
      return;
    } finally {
      // 切页时请求被中止也会走到这里,不能再排下一次,否则离开页面后还在后台轮询。
      if (!stopped) timer = setTimeout(load, REFRESH_MS);
    }
    render(st);
  }

  function render(st) {
    const regions = st.by_region.map((r) => r.region).join(' · ');
    sub.textContent = `监控 ${regions || '—'} 共 ${st.scopes.length} 个范围,每 ${st.interval_sec} 秒一轮` + (st.dry_run ? '(试运行,不推送也不写文件)' : '');

    const last = st.last_round;
    right.replaceChildren(...(last ? [
      h('span', { class: 'muted' }, '上一轮 ', h('span', { class: 'mono', text: fmtClock(last.at, { seconds: true }) }), ` 完成,用时 ${(last.took_ms / 1000).toFixed(1)} 秒`),
      roundTag(last),
    ] : [h('span', { class: 'tag k-mute', text: '首轮进行中' })]));

    const c = st.counters;
    const total = c.listed + c.price_drop + c.delisted;
    const since = c.since ? `自 ${fmtDate(c.since)} ${fmtClock(c.since)} 起` : '自启动以来';
    const kpi = (k, v, d) => h('div', { class: 'card kpi' }, h('span', { class: 'k', text: k }), v, d);
    const summary = !st.daily_summary ? '日报已关闭'
      : st.last_summary_at ? `日报 ${st.daily_summary} · 上次 ${fmtDate(st.last_summary_at)} 送达` : `日报 ${st.daily_summary} · 尚未发送`;
    kpis.replaceChildren(
      kpi('在架商品', h('span', { class: 'v num', text: fmtCount(st.in_stock) }),
        h('span', { class: 'd', text: st.by_region.map((r) => `${r.region} ${fmtCount(r.count)}`).join(' · ') || '—' })),
      kpi(`变动(${since})`, h('span', { class: 'v num', text: fmtCount(total) }),
        h('div', { class: 'd tags' },
          h('span', { class: 'tag k-listed', text: `上架 ${c.listed}` }),
          h('span', { class: 'tag k-drop', text: `降价 ${c.price_drop}` }),
          h('span', { class: 'tag k-delisted', text: `下架 ${c.delisted}` }))),
      kpi('在架命中规则', h('span', { class: 'v num', text: st.rules_empty ? '全部' : fmtCount(st.rule_hits) }),
        h('span', {
          class: 'd',
          text: st.rules_empty ? '没有配置规则,所选范围内的变动都会推送'
            : st.rule_counts.length ? st.rule_counts.map((r) => `${r.name} ×${r.count}`).join(' · ')
              : '当前没有在架商品命中任何规则',
        })),
      kpi(`已推送(${since})`, h('span', { class: 'v num', text: fmtCount(c.pushed) }),
        h('span', { class: 'd', text: `${st.channels.join('、') || '无渠道'} · ${summary}` })),
    );

    renderEvents(st);
    renderScopes(st);
  }

  function renderEvents(st) {
    const rows = (st.recent || []).map((ev) => {
      const [label, cls] = KIND[ev.kind];
      const at = toDate(ev.at);
      const today = new Date().toDateString() === at.toDateString();
      const meta = [ev.scope, cap(ev.memory), cap(ev.storage)].filter(Boolean).join(' · ');
      const changed = ev.kind === 'drop' || ev.kind === 'rise';
      return h('div', { class: 'ev' },
        h('span', { class: 't' }, (ev.approx ? '≤' : '') + fmtClock(at), today ? null : h('small', { text: fmtDate(at) })),
        h('span', { class: ['tag', cls], text: label }),
        h('div', { class: 'body' },
          h('span', { class: 'title', text: ev.title, title: ev.title }),
          h('div', { class: 'meta' },
            h('span', { text: meta }),
            ev.archive_only ? h('span', { text: '仅归档' }) : null,
            ev.rules.length ? h('span', { class: 'hit', text: `命中「${ev.rules.join('」「')}」` }) : null)),
        h('div', { class: 'price' },
          h('span', { class: 'num', text: fmtPrice(ev.price, ev.symbol) }),
          changed ? h('s', { text: fmtAmount(ev.old_price) }) : null));
    });
    let body = rows;
    if (!st.history_enabled) body = [emptyState('历史档案已关闭', '最近变动取自历史档案,开启 history.enabled 后才会显示。')];
    else if (!rows.length) body = [emptyState('还没有变动', '首轮只建立基线,之后的上架、调价、下架会出现在这里。')];
    events.replaceChildren(
      h('div', { class: 'card-head' }, h('h2', { text: '最近变动' }), h('a', { href: '#/history', text: '查历史价格' })),
      ...body);
  }

  function renderScopes(st) {
    const rows = st.scopes.map((sc) => h('div', { class: 'sc', title: sc.last_err || '' },
      h('span', { class: 'name' }, sc.scope, sc.archive_only ? h('small', { text: '仅归档' }) : null),
      h('span', { class: 'num', text: fmtCount(sc.in_stock) }),
      h('span', { class: ['tag', STATUS[sc.status]] }, h('span', { class: 'dot' }), sc.label)));
    scopes.replaceChildren(
      h('div', { class: 'card-head' }, h('h2', { text: '抓取范围' }), h('span', { text: '在架 · 状态' })),
      ...rows,
      h('p', { class: 'card-foot', text: '抓取失败绝不判定为下架:失败的范围原样保留上一次的商品。连续空结果攒满 3 轮才认定真的清空,在此之前只提示。' }));
  }

  load();
  return () => {
    stopped = true;
    clearTimeout(timer);
    ctrl?.abort();
  };
}

function roundWords(r) {
  const map = {
    quiet: ['k-ok', '本轮无变化'],
    change: ['k-ok', `本轮 ${r.events} 处变动`],
    rollback: ['k-warn', '未送达,已回滚'],
    failed: ['k-bad', r.failed.length ? `${r.failed.join('、')} 抓取失败` : '本轮失败'],
  };
  return map[r.outcome] || ['k-mute', r.outcome];
}

export function roundTag(r) {
  const [cls, text] = roundWords(r);
  return h('span', { class: ['tag', cls], title: r.err || '' }, h('span', { class: 'dot' }), text);
}

// sideStatus 刷新顶栏右侧的运行状态,由 app.js 定时调用。
export function sideStatus(el, st, meta, error) {
  if (error) {
    el.replaceChildren(h('div', { class: 'state bad' }, h('span', { class: 'dot' }), '连不上 refurb-sentry'),
      h('div', { text: error }));
    return;
  }
  const next = st.next_round ? Math.max(0, Math.round((toDate(st.next_round) - Date.now()) / 1000)) : null;
  const countdown = next === null ? '首轮进行中' : next === 0 ? '即将开始下一轮' : `下一轮约 ${Math.floor(next / 60)}:${String(next % 60).padStart(2, '0')} 后`;
  const last = st.last_round;
  // replaceChildren 会把 null 当成文本 "null" 插进去,先滤掉。
  el.replaceChildren(...[
    h('div', { class: ['state', last?.outcome === 'failed' && 'bad'] }, h('span', { class: 'dot' }),
      `${st.dry_run ? '试运行' : '运行中'} · ` + (Date.now() - toDate(st.started) < 60000 ? '刚启动' : `已运行 ${fmtDuration(Date.now() - toDate(st.started))}`)),
    h('span', { text: countdown }),
    last ? h('span', { text: `上轮 ${fmtClock(last.at)} · ${(last.took_ms / 1000).toFixed(1)}s · ${roundWords(last)[1]}` }) : null,
    h('span', { text: meta.auth ? '口令访问' : '仅本机访问' }),
  ].filter(Boolean));
}
