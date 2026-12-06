export interface PriceItem {
  symbol: string;
  price_type: string;
  price: number;
  currency: string;
  unit: string;
  source: string;
  quote_time: string;
  stale: boolean;
  change_pct: number | null;
}

export interface PricesResponse {
  updated_at: string;
  poll_interval: number;
  items: PriceItem[];
}

export interface SessionResponse {
  market_open: boolean;
  poll_interval: number;
  next_open: string;
}

// price_type → 中文分组标签（方案 §四 口径体系）
export const PRICE_TYPE_LABELS: Record<string, string> = {
  exchange_base: "交易所基准",
  futures: "期货",
  intl: "国际行情",
  bank_investment_bar: "银行投资金条",
  bank_accumulation: "银行积存金",
  bank_paper_gold: "银行纸黄金",
  brand_retail: "品牌零售挂牌",
  brand_investment_bar: "品牌投资金条",
  brand_recycle: "品牌回收",
  brand_exchange_deduct: "品牌换购",
  market_recycle: "市场回收参考",
  recycle_estimate: "回收估算",
  shau_benchmark: "上海金基准价",
};

export function priceTypeLabel(t: string): string {
  return PRICE_TYPE_LABELS[t] ?? t;
}

// 品种显示名（symbol → 中文）
const SYMBOL_NAMES: Record<string, string> = {
  "SGE.AU9999": "黄金 9999（Au99.99）",
  "SGE.AUTD": "黄金延期 Au(T+D)",
  "SGE.AU100G": "Au100g",
  "SGE.MAUTD": "迷你黄金延期 mAu(T+D)",
  "SHFE.AU0": "沪金主力连续",
  "XAU.USD": "伦敦金（现货）",
  "XAU.GC": "COMEX 纽约黄金",
  "BANK.ICBC.ACC": "工行积存金",
  "BANK.ICBC.ACCUM": "工行如意金积存",
  "BANK.ICBC.PAPER": "工行账户黄金（纸黄金）",
  "BANK.CZB.ACC": "浙商银行积存金",
  "BANK.ICBC.BAR": "工商银行 如意金条",
  "BANK.CCB.BAR": "建设银行 龙鼎金条",
  "BANK.BOC.BAR": "中国银行 金条",
  "BANK.ABC.BAR": "农业银行 传世之宝",
  "BANK.PINGAN.BAR": "平安银行 和谐平安金条",
  "BANK.SPDB.BAR": "浦发银行 投资金条",
  "BANK.CHINAGOLD.BAR": "中国黄金 投资金条",
  "BRAND.CTF.RETAIL": "周大福 足金饰品",
  "BRAND.CTF.BAR.CRAFT": "周大福 工艺金章金条",
  "BRAND.CTF.INVEST": "周大福 投资黄金",
  "BRAND.CTF.RECYCLE": "周大福 足金回购",
  "BRAND.LKF.RETAIL": "六福 足金饰品",
  "BRAND.LKF.RECYCLE": "六福 回收",
  "BRAND.LKF.EXCHANGE": "六福 换购",
  "BRAND.ZLF.RETAIL.999": "周六福 足金999",
  "BRAND.ZLF.RETAIL.9999": "周六福 足金999.9",
  "BRAND.CSS.RETAIL": "周生生 足金饰品",
  "BRAND.LM.RETAIL": "老庙黄金",
  "BRAND.LFX.RETAIL": "老凤祥",
  "BRAND.CB.RETAIL": "菜百首饰",
  "BRAND.CTD.RETAIL": "周大生",
  "RECYCLE.MARKET.GENERAL": "足金回收（市场综合）",
  "RECYCLE.MARKET.K22": "22K 金回收",
  "RECYCLE.MARKET.K18": "18K 金回收",
  "SGE.SHAU": "上海金基准价 SHAU",
};

export function symbolName(s: string): string {
  return SYMBOL_NAMES[s] ?? s;
}
