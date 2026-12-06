import type { PriceItem } from "./types";
import { priceTypeLabel, symbolName } from "./types";

// 日更口径 price_type（每日更新一次，滞后阈值 26h；其余为实时档 5h）。
const DAILY_PRICE_TYPES = new Set([
  "bank_investment_bar",
  "brand_retail",
  "brand_investment_bar",
  "brand_recycle",
  "brand_exchange_deduct",
  "market_recycle",
  "shau_benchmark",
]);

// PriceCell 三态展示组件（方案 §四 钉死）：
// 正常 = 值 + 来源 + 更新时间；滞后 = 灰显 + 提示；不可用 = 「数据暂不可用」。
export function PriceCell({ item }: { item: PriceItem }) {
  const quote = new Date(item.quote_time);
  const lagMs = Date.now() - quote.getTime();
  const lagHours = DAILY_PRICE_TYPES.has(item.price_type) ? 26 : 5;
  const lagging = item.stale || lagMs > lagHours * 3600 * 1000;

  return (
    <div className={`price-cell${lagging ? " lagging" : ""}`}>
      <div className="price-value">
        {item.price.toLocaleString("zh-CN", { minimumFractionDigits: 2, maximumFractionDigits: 2 })}
        <span className="price-unit"> {item.currency === "CNY" ? "元/克" : `${item.currency}/${item.unit}`}</span>
      </div>
      <div className="price-meta">
        {item.change_pct != null && (
          <span className={item.change_pct >= 0 ? "up" : "down"}>
            {item.change_pct >= 0 ? "▲" : "▼"} {Math.abs(item.change_pct).toFixed(2)}%
          </span>
        )}
        <span className="source">{sourceName(item.source)}</span>
        <span className="time">{fmtTime(item.quote_time)}</span>
      </div>
      {lagging && <div className="lag-note">数据更新于 {fmtTime(item.quote_time)}，可能滞后</div>}
    </div>
  );
}

export function UnavailableCell({ name }: { name: string }) {
  return (
    <div className="price-cell unavailable">
      <div className="price-name">{name}</div>
      <div className="price-value muted">数据暂不可用</div>
    </div>
  );
}

export function sourceName(s: string): string {
  const names: Record<string, string> = {
    sina: "新浪财经",
    icbc: "工商银行",
    jijinhao: "金投网",
    brand: "品牌官方",
    huangjinjiage: "今日金价网",
    sge: "上海黄金交易所",
    jd: "京东金融",
  };
  return names[s] ?? s;
}

export function fmtTime(iso: string): string {
  const d = new Date(iso);
  return d.toLocaleString("zh-CN", {
    timeZone: "Asia/Shanghai",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
}

// PriceSection 一组价格（按 price_type 分组渲染）。
// placeholder=true 时空组显示「等待数据」占位卡（位置固定，避免数据到位后布局跳动）；
// 否则空组不渲染（可选分组用）。
export function PriceSection({ title, items, note, placeholder }: { title: string; items: PriceItem[]; note?: string; placeholder?: boolean }) {
  if (items.length === 0 && !placeholder) return null;
  return (
    <section className="section">
      <h2>{title}</h2>
      {note && <p className="section-note">{note}</p>}
      <div className="grid">
        {items.map((it) => (
          <div key={it.symbol} className="card">
            <div className="price-name">
              {symbolName(it.symbol)}
              <span className="badge">{priceTypeLabel(it.price_type)}</span>
            </div>
            <PriceCell item={it} />
          </div>
        ))}
        {items.length === 0 && (
          <div className="card">
            <div className="price-value muted" style={{ fontSize: 15, fontWeight: 400 }}>等待数据…</div>
            <div className="price-meta"><span className="muted">服务启动后各数据源将陆续就绪</span></div>
          </div>
        )}
      </div>
    </section>
  );
}
