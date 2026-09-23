// 日志:最近若干轮的结果色条 + 本次启动以来的日志尾巴。
// 日志只存在进程内存里,重启即清空;完整日志仍在 docker logs / journald / launchd 那边。
import { api, h, icon, emptyState, fmtClock, toDate } from './lib.js';

const POLL_MS = 2000;
const STATUS_MS = 15000;
const LEVELS = ['全部', 'INFO', 'WARN', 'ERROR'];
const OUTCOME = {
  quiet: '无变化',
  change: '有变化',
  rollback: '未送达,已回滚',
  failed: '有范围抓取失败',
};

// 消息与属性之间以第一个「 key=」为界,属性部分用暗色显示,读起来先看到那句话。
const ATTR_RE = /\s[\w.]+=/;

export function mount(view, { meta }) {
  let lines = [];
  let after = 0;
  let level = '全部';
  let query = '';
  let paused = false;
  let dropped = false;
  let stopped = false;
  let logTimer = null;
  let statusTimer = null;

  const roundsEl = h('section', { class: 'card rounds', 'aria-label': '最近若干轮' });
  const body = h('div', { class: 'term-body', tabindex: '0', 'aria-label': '日志内容', 'aria-live': 'off' });
  const note = h('div', { class: 'term-note', hidden: true });
  const segBtns = LEVELS.map((lv) => h('button', {
    type: 'button', 'aria-pressed': String(lv === level),
    onclick: () => {
      level = lv;
      for (const b of segBtns) b.setAttribute('aria-pressed', String(b.dataset.lv === lv));
      draw(true);
    },
    'data-lv': lv,
  }, lv));
  const search = h('input', { class: 'input', id: 'log-q', type: 'search', placeholder: '搜索,例如 scope=CN/mac' });
  search.addEventListener('input', () => {
    query = search.value.trim().toLowerCase();
    draw(true);
  });
  const pauseBtn = h('button', { class: 'btn', type: 'button' });
  const setPause = (v) => {
    paused = v;
    pauseBtn.replaceChildren(icon(paused ? 'play' : 'pause', 14), paused ? '继续滚动' : '暂停滚动');
    if (!paused) body.scrollTop = body.scrollHeight;
  };
  pauseBtn.addEventListener('click', () => setPause(!paused));
  setPause(false);
  // 用户往上翻看时自动停住,翻回底部再继续跟随,不必先去点「暂停」。
  body.addEventListener('scroll', () => {
    const atBottom = body.scrollHeight - body.scrollTop - body.clientHeight < 24;
    if (atBottom === paused) setPause(!atBottom);
  });

  const live = h('span', { class: 'tag k-ok lg' }, h('span', { class: 'dot' }), '实时');
  view.append(
    h('header', { class: 'page-head' },
      h('div', null, h('h1', { text: '日志' }),
        h('p', { text: '本次启动以来的日志,只存在内存里,重启即清空。完整日志仍在 docker logs / journalctl / launchd 的日志文件里。' })),
      live),
    roundsEl,
    h('section', { class: 'term', 'aria-label': '日志' },
      h('div', { class: 'term-bar' },
        h('div', { class: 'seg', role: 'group', 'aria-label': '日志级别' }, segBtns),
        h('label', { for: 'log-q', class: 'sr-only', text: '搜索日志' }), search,
        pauseBtn),
      note, body),
  );

  function visible(l) {
    if (level !== '全部' && l.level !== level) return false;
    return !query || `${l.time} ${l.level} ${l.text}`.toLowerCase().includes(query);
  }

  function lineEl(l) {
    const m = ATTR_RE.exec(l.text);
    const msg = m ? l.text.slice(0, m.index) : l.text;
    const kv = m ? l.text.slice(m.index) : '';
    return h('div', { class: ['ln', l.level] },
      h('span', { class: 'tm', text: l.time }),
      h('span', { class: ['lv', `lv-${l.level}`], text: l.level }),
      h('span', { class: 'tx' }, msg, kv ? h('span', { class: 'kv', text: kv }) : null));
  }

  function updateCounts() {
    const counts = { WARN: 0, ERROR: 0 };
    for (const l of lines) if (l.level in counts) counts[l.level]++;
    for (const b of segBtns) {
      const lv = b.dataset.lv;
      b.textContent = counts[lv] ? `${lv} ${counts[lv]}` : lv;
    }
  }

  // draw(true) 整体重绘(改了筛选条件),否则只追加新行。
  function draw(full, fresh = []) {
    if (full) {
      const shown = lines.filter(visible);
      body.replaceChildren(...(shown.length ? shown.map(lineEl)
        : [emptyState(lines.length ? '没有匹配的日志' : '还没有日志', lines.length ? '换个级别或关键词试试。' : '')]));
    } else {
      if (fresh.length && body.querySelector('.empty')) body.replaceChildren();
      body.append(...fresh.filter(visible).map(lineEl));
      // 前端也只留和后端一样多的行,不然开着页面过几天,DOM 会一直长下去。
      while (body.childElementCount > lines.length) body.firstElementChild.remove();
    }
    note.hidden = !dropped;
    note.textContent = '有一部分日志在两次刷新之间被挤出了缓冲区,中间可能有缺口。';
    updateCounts();
    if (!paused) body.scrollTop = body.scrollHeight;
  }

  async function poll() {
    try {
      const res = await api(`/api/logs?after=${after}`);
      if (res.next < after) {
        // 进程重启过:序号从头开始,旧的行全部作废,下一次轮询从头取。
        lines = [];
        after = 0;
        dropped = false;
        draw(true);
        return;
      }
      const first = after === 0;
      dropped = dropped || res.dropped;
      after = res.next;
      lines = lines.concat(res.lines);
      if (lines.length > res.max) lines = lines.slice(lines.length - res.max);
      draw(first, res.lines);
      live.className = 'tag k-ok lg';
      live.lastChild.textContent = '实时';
    } catch (err) {
      live.className = 'tag k-bad lg';
      live.lastChild.textContent = err.message.length > 24 ? '已断开' : err.message;
    } finally {
      if (!stopped) logTimer = setTimeout(poll, POLL_MS);
    }
  }

  async function loadRounds() {
    try {
      const st = await api('/api/status');
      renderRounds(st.rounds, st.interval_sec);
    } catch (err) {
      roundsEl.replaceChildren(emptyState('读取轮次失败', err.message));
    } finally {
      if (!stopped) statusTimer = setTimeout(loadRounds, STATUS_MS);
    }
  }

  function renderRounds(rounds, interval) {
    const counts = { change: 0, rollback: 0, failed: 0 };
    for (const r of rounds) if (r.outcome in counts) counts[r.outcome]++;
    const span = rounds.length ? Math.round((rounds.length * interval) / 60) : 0;
    const label = `最近 ${rounds.length} 轮` + (span ? ` · 约 ${span >= 60 ? `${Math.floor(span / 60)} 小时 ${span % 60} 分` : `${span} 分钟`}` : '');
    const bars = rounds.map((r) => h('span', {
      class: ['bar', r.outcome],
      title: `${fmtClock(r.at, { seconds: true })} ${OUTCOME[r.outcome] || r.outcome}` +
        (r.events ? `,${r.events} 处变动、${r.matched} 条命中规则` : '') +
        (r.failed.length ? `,失败:${r.failed.join('、')}` : '') + (r.err ? `\n${r.err}` : ''),
    }));
    const ticks = [];
    // 轮数太少时几个刻度会落在同一分钟,重复的时间只是噪音。
    if (rounds.length >= 8) {
      const idx = [0, Math.floor(rounds.length / 3), Math.floor((rounds.length * 2) / 3), rounds.length - 1];
      for (const i of idx) ticks.push(h('span', { text: fmtClock(toDate(rounds[i].at)) }));
    }
    // 原生 replaceChildren 会把 null 当成文字 "null" 插进去,不像 h() 会跳过,所以先滤掉。
    roundsEl.replaceChildren(...[
      h('div', { class: 'top' },
        h('b', { text: label }),
        h('span', { class: 'legend' }, Object.entries(OUTCOME).map(([k, v]) =>
          h('span', null, h('span', { class: ['bar', 'legend-sw', k] }), v)))),
      rounds.length
        ? h('div', {
          class: 'bars', role: 'img',
          'aria-label': `${label}:${counts.change} 轮有变化,${counts.rollback} 轮回滚,${counts.failed} 轮有范围抓取失败`,
        }, bars)
        : h('p', { class: 'muted', text: '首轮还没跑完。' }),
      ticks.length ? h('div', { class: 'bars-axis' }, ticks) : null,
    ].filter(Boolean));
  }

  draw(true);
  poll();
  loadRounds();
  return () => {
    stopped = true;
    clearTimeout(logTimer);
    clearTimeout(statusTimer);
  };
}
