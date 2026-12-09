// 价格页的走势图:每个尺寸一条线,纵轴是当天在架过的最低标价。
//
// 某天一件都不在架时线断开,而不是连成一条斜线:那几天根本没有价格,连起来等于编出数据。
// 线的颜色按尺寸在机型里的次序固定分配,切换尺寸筛选不会让剩下的线换色。
import { h, s, fmtPrice, fmtAmount, niceStep } from './lib.js';

const DEFAULT_H = 220;
const PAD = { top: 12, right: 76, bottom: 26, left: 56 };
const DAY = 86400000;

const parseDay = (d) => {
  const [y, m, dd] = d.split('-').map(Number);
  return new Date(y, m - 1, dd).getTime();
};
const fmtDay = (t) => {
  const d = new Date(t);
  return `${d.getMonth() + 1}/${d.getDate()}`;
};

// series: [{ label, slot, points: [{ day, low, count }] }],slot 是 0 起的固定色槽。
// width 是容器的实际宽度:按它定 viewBox,文字就不会随屏幕变宽而一起放大。height 给侧栏里的小图用。
export function trendChart(series, { symbol, width = 720, height = DEFAULT_H }) {
  const W = Math.max(280, Math.round(width));
  const H = height;
  const all = series.flatMap((x) => x.points);
  if (!all.length) return null;
  const days = all.map((p) => parseDay(p.day));
  const t0 = Math.min(...days);
  const t1 = Math.max(Math.max(...days), t0 + 6 * DAY);
  const lows = all.map((p) => p.low);
  let lo = Math.min(...lows);
  let hi = Math.max(...lows);
  if (hi === lo) {
    lo -= 50000;
    hi += 50000;
  }
  const step = niceStep(hi - lo, 3);
  lo = Math.floor(lo / step) * step;
  hi = Math.ceil(hi / step) * step;

  const x = (t) => PAD.left + ((t - t0) / (t1 - t0)) * (W - PAD.left - PAD.right);
  const y = (v) => PAD.top + (1 - (v - lo) / (hi - lo)) * (H - PAD.top - PAD.bottom);

  const grid = [];
  for (let v = lo; v <= hi + 1; v += step) {
    grid.push(s('line', { class: 'gridline', x1: PAD.left, x2: W - PAD.right, y1: y(v), y2: y(v) }));
    grid.push(s('text', { x: PAD.left - 8, y: y(v) + 4, 'text-anchor': 'end', text: fmtAmount(v) }));
  }
  const ticks = [];
  const span = Math.round((t1 - t0) / DAY);
  const every = Math.max(1, Math.ceil(span / 6));
  for (let i = 0; i <= span; i += every) {
    const t = t0 + i * DAY;
    ticks.push(s('text', { x: x(t), y: H - 6, 'text-anchor': 'middle', text: fmtDay(t) }));
  }

  const multi = series.length > 1;
  const lines = [];
  const ends = [];
  for (const sr of series) {
    const pts = sr.points.map((p) => ({ t: parseDay(p.day), v: p.low }));
    let d = '';
    pts.forEach((p, i) => {
      const gap = i === 0 || p.t - pts[i - 1].t > DAY * 1.5;
      d += `${gap ? 'M' : 'L'}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`;
    });
    lines.push(s('path', { class: `tl s${sr.slot}`, d }));
    // 孤立的单日没有线段可画,补一个点,否则那一天的价格在图上看不见。
    pts.forEach((p, i) => {
      const prev = i > 0 && p.t - pts[i - 1].t <= DAY * 1.5;
      const next = i < pts.length - 1 && pts[i + 1].t - p.t <= DAY * 1.5;
      if (!prev && !next) lines.push(s('circle', { class: `tp s${sr.slot}`, cx: x(p.t), cy: y(p.v), r: 4 }));
    });
    const last = pts[pts.length - 1];
    if (multi && last) ends.push({ y: y(last.v), x: x(last.t), label: sr.label });
  }
  // 线尾直接标注尺寸,离得太近时往下错开,免得叠在一起。
  ends.sort((a, b) => a.y - b.y);
  for (let i = 1; i < ends.length; i++) if (ends[i].y - ends[i - 1].y < 14) ends[i].y = ends[i - 1].y + 14;
  const labels = ends.map((e) => s('text', { class: 'end', x: e.x + 8, y: e.y + 4, text: e.label }));

  const cross = s('line', { class: 'cross', y1: PAD.top, y2: H - PAD.bottom, hidden: true });
  const svg = s('svg', { viewBox: `0 0 ${W} ${H}`, role: 'img', 'aria-label': '每日最低在架价走势' },
    grid, s('line', { class: 'baseline', x1: PAD.left, x2: W - PAD.right, y1: H - PAD.bottom, y2: H - PAD.bottom }),
    ticks, lines, labels, cross);
  const tip = h('div', { class: 'tip', hidden: true });
  const plot = h('div', { class: 'plot' }, svg, tip);

  const byDay = series.map((sr) => new Map(sr.points.map((p) => [parseDay(p.day), p])));
  plot.addEventListener('pointermove', (ev) => {
    const box = svg.getBoundingClientRect();
    const vx = ((ev.clientX - box.left) / box.width) * W;
    if (vx < PAD.left || vx > W - PAD.right) {
      cross.setAttribute('hidden', '');
      tip.hidden = true;
      return;
    }
    const t = t0 + Math.round(((vx - PAD.left) / (W - PAD.left - PAD.right)) * span) * DAY;
    cross.removeAttribute('hidden');
    cross.setAttribute('x1', x(t));
    cross.setAttribute('x2', x(t));
    tip.replaceChildren(
      h('b', { text: fmtDay(t) }),
      ...series.map((sr, i) => {
        const p = byDay[i].get(t);
        return h('div', { class: 'row' },
          h('span', { class: `sw s${sr.slot}` }),
          h('span', { text: sr.label || '最低价' }),
          h('span', { class: 'num', text: p ? fmtPrice(p.low, symbol) : '无货' }),
          p ? h('span', { class: 'muted', text: `${p.count} 件` }) : null);
      }));
    tip.hidden = false;
    const px = (x(t) / W) * box.width;
    Object.assign(tip.style, { left: `${Math.min(px + 12, box.width - tip.offsetWidth)}px`, top: '8px' });
  });
  plot.addEventListener('pointerleave', () => {
    cross.setAttribute('hidden', '');
    tip.hidden = true;
  });

  const legend = multi
    ? h('div', { class: 'legend' }, series.map((sr) => h('span', null, h('span', { class: `sw s${sr.slot}` }), sr.label)))
    : null;
  return h('figure', { class: 'chart trend' }, legend, plot);
}
