// 价格页与提醒页共用的规格表述:取值的展示形式、机型分组,以及「提醒条件」与规则之间的互转。
//
// 提醒条件是规则的一个子集(一个机型 + 尺寸、芯片、核心数与容量下限、价格上限、其余维度的取值),
// 换算只在这里写一次:价格页据它生成要写进配置的规则,提醒页据它判断一条规则能不能用价格页编辑。
// 命中与否一律由服务端规则引擎计算,这里不做任何匹配。

// 维度键名由 /api/catalog 的 keys 给出(只在 Go 里登记一处),页面拿到数据后先调用 useKeys。
export const K = { model: '', size: '', memory: '', storage: '', color: '' };
export function useKeys(keys) {
  Object.assign(K, keys);
}

// 下拉框的候选容量。只列已出现过的取值不够:用户想要的档位可能从没上架过。
const MEMORY_LADDER = [8, 16, 18, 24, 32, 36, 48, 64, 96, 128, 192, 256, 512];
const STORAGE_LADDER = [256, 512, 1024, 2048, 4096, 8192, 16384];

export const fmtCap = (v) => (v ? v.replace(/(\d)(gb|tb)$/i, (_, d, u) => d + u.toUpperCase()) : '');
export const fmtSize = (v) => (v ? v.replace(/^(\d+(?:\.\d+)?)inch$/i, '$1 英寸') : '');

// gbOf 与 apple.CapacityGB 同一口径:1TB 计 1024GB。
export function gbOf(v) {
  const m = /^(\d+)\s*(gb|tb)$/i.exec(String(v || '').trim());
  if (!m) return 0;
  return Number(m[1]) * (m[2].toLowerCase() === 'tb' ? 1024 : 1);
}

export function fmtGB(gb) {
  return gb >= 1024 && gb % 1024 === 0 ? `${gb / 1024}TB` : `${gb}GB`;
}

// capacityOptions 合并已出现过的取值与常见档位,从小到大。
export function capacityOptions(kind, seen) {
  const set = new Set(kind === 'memory' ? MEMORY_LADDER : STORAGE_LADDER);
  for (const v of seen) if (v > 0) set.add(v);
  return [...set].sort((a, b) => a - b);
}

// 机型分组:Mac 按形态归类,其余按分类。没登记的 Mac 机型落进「其他 Mac」,不会消失。
const GROUPS = [
  { label: 'Mac 笔记本', models: ['macbookair', 'macbookpro', 'macbookneo'] },
  { label: 'Mac 台式机', models: ['imac', 'macmini', 'macstudio', 'macpro'] },
  { label: '显示器', models: ['display'] },
];
const CATEGORY_LABELS = { mac: '其他 Mac', watch: 'Apple Watch', ipad: 'iPad', iphone: 'iPhone', appletv: 'Apple TV', airpods: 'AirPods', homepod: 'HomePod', accessories: '配件' };

export function groupLabel(category, model) {
  if (category === 'mac') {
    for (const g of GROUPS) if (g.models.includes(model)) return g.label;
  }
  return CATEGORY_LABELS[category] || category;
}

export function groupRank(category, model) {
  if (category === 'mac') {
    const i = GROUPS.findIndex((g) => g.models.includes(model));
    if (i >= 0) return i;
  }
  return GROUPS.length + Object.keys(CATEGORY_LABELS).indexOf(category) + 1;
}

// normalizeChip 把手输的芯片名整理成标题解析出的写法("m6 pro" → "M6 Pro")。
export function normalizeChip(raw) {
  const m = /^\s*m\s*(\d+)\s*(pro|max|ultra)?\s*$/i.exec(raw || '');
  if (!m) return '';
  return `M${m[1]}${m[2] ? ' ' + m[2][0].toUpperCase() + m[2].slice(1).toLowerCase() : ''}`;
}

export function blankConds() {
  return { sizes: [], chips: [], cpu: 0, gpu: 0, mem: 0, sto: 0, maxPrice: 0, dims: {} };
}

export function hasConds(c) {
  return c.sizes.length || c.chips.length || c.cpu || c.gpu || c.mem || c.sto || c.maxPrice ||
    Object.values(c.dims).some((v) => v.length);
}

// toRule 把提醒条件写成规则。只监控一个地区时不写 regions:以后在配置里加地区,规则不必跟着改。
export function toRule({ name, region, category, model, conds, multiRegion }) {
  const dims = [{ key: K.model, values: [model] }];
  if (conds.sizes.length) dims.push({ key: K.size, values: [...conds.sizes] });
  for (const [k, vs] of Object.entries(conds.dims)) if (vs.length) dims.push({ key: k, values: [...vs] });
  return {
    name,
    regions: multiRegion ? [region] : [],
    categories: [category],
    dimensions: dims,
    chips: [...conds.chips],
    min_cpu_cores: conds.cpu, min_gpu_cores: conds.gpu,
    min_memory_gb: conds.mem, min_storage_gb: conds.sto,
    title_match: '', min_price: 0, max_price: conds.maxPrice,
  };
}

// fromRule 尝试把一条规则读成提醒条件。读不了的(标题正则、价格下限、跨分类、没限定机型……)
// 返回 reason,提醒页据此改走高级编辑。按取值枚举的内存 / 存储会换算成「最小那一档及以上」,
// 这会放宽规则,所以在 notes 里写明,由用户在保存前看到。
// KNOWN 是 fromRule 读得懂的规则字段。规则引擎日后加了字段而这里没跟上时,用了新字段的规则
// 会被交给高级编辑,而不是在价格页上保存时把那个条件悄悄丢掉。
const KNOWN = new Set(['name', 'regions', 'categories', 'dimensions', 'chips', 'min_cpu_cores', 'min_gpu_cores',
  'min_memory_gb', 'min_storage_gb', 'title_match', 'min_price', 'max_price']);
const isSet = (v) => (Array.isArray(v) ? v.length > 0 : Boolean(v));

export function fromRule(rule, regions) {
  const fail = (reason) => ({ ok: false, reason });
  const unknown = Object.keys(rule).find((k) => !KNOWN.has(k) && isSet(rule[k]));
  if (unknown) return fail(`用了价格页不认识的字段 ${unknown}`);
  if (rule.title_match) return fail('用了标题正则');
  if (rule.min_price) return fail('设了价格下限');
  if ((rule.categories || []).length !== 1) return fail('没有限定在一个分类');
  if ((rule.regions || []).length > 1) return fail('同时限定了多个地区');
  const region = (rule.regions || [])[0] || (regions.length === 1 ? regions[0] : '');
  if (!region) return fail('监控了多个地区,规则却没有限定地区');
  const dims = rule.dimensions || [];
  const model = dims.find((d) => d.key === K.model);
  if (!model || model.values.length !== 1) return fail('没有限定在一个机型');

  const conds = blankConds();
  const notes = [];
  conds.chips = [...(rule.chips || [])];
  conds.cpu = rule.min_cpu_cores || 0;
  conds.gpu = rule.min_gpu_cores || 0;
  conds.mem = rule.min_memory_gb || 0;
  conds.sto = rule.min_storage_gb || 0;
  conds.maxPrice = rule.max_price || 0;
  for (const d of dims) {
    if (d.key === K.model) continue;
    if (d.key === K.size) {
      conds.sizes = [...d.values];
    } else if (d.key === K.memory || d.key === K.storage) {
      const gbs = d.values.map(gbOf);
      if (gbs.some((g) => !g)) return fail(`${d.key} 里有认不出的容量`);
      const lo = Math.min(...gbs);
      const field = d.key === K.memory ? 'mem' : 'sto';
      conds[field] = Math.max(conds[field], lo);
      notes.push(`原规则的${d.key === K.memory ? '内存' : '存储'}是逐个列出的取值(${d.values.map(fmtCap).join('、')}),这里换成了「${fmtGB(lo)} 及以上」,以后出现的更高档位也会命中。`);
    } else {
      conds.dims[d.key] = [...d.values];
    }
  }
  return { ok: true, region, category: rule.categories[0], model: model.values[0], conds, notes };
}

// describe 把规则写成一组可读的短语,提醒页的卡片用。legend 把维度键翻成上游给的中文名。
export function describe(rule, { modelLabel, legend, symbol }) {
  const out = [];
  const dims = rule.dimensions || [];
  const model = dims.find((d) => d.key === K.model);
  if (model) out.push(model.values.map(modelLabel).join(' / '));
  else if ((rule.categories || []).length) out.push(`分类 ${rule.categories.join(' / ')}`);
  else out.push('全部分类');
  if ((rule.regions || []).length) out.push(`地区 ${rule.regions.join(' / ')}`);
  for (const d of dims) {
    if (d.key === K.model) continue;
    if (d.key === K.size) out.push(d.values.map(fmtSize).join(' / '));
    else out.push(`${legend(d.key)} ${d.values.map(fmtCap).join(' / ')}`);
  }
  if ((rule.chips || []).length) out.push(`芯片 ${rule.chips.join(' / ')}`);
  if (rule.min_cpu_cores) out.push(`CPU ≥ ${rule.min_cpu_cores} 核`);
  if (rule.min_gpu_cores) out.push(`GPU ≥ ${rule.min_gpu_cores} 核`);
  if (rule.min_memory_gb) out.push(`内存 ≥ ${fmtGB(rule.min_memory_gb)}`);
  if (rule.min_storage_gb) out.push(`存储 ≥ ${fmtGB(rule.min_storage_gb)}`);
  if (rule.min_price && rule.max_price) out.push(`价格 ${symbol}${rule.min_price} – ${rule.max_price}`);
  else if (rule.max_price) out.push(`价格 ≤ ${symbol}${rule.max_price.toLocaleString('en-US')}`);
  else if (rule.min_price) out.push(`价格 ≥ ${symbol}${rule.min_price.toLocaleString('en-US')}`);
  if (rule.title_match) out.push(`标题匹配 /${rule.title_match}/`);
  return out;
}
