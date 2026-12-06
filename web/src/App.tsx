import { usePoll } from "./usePoll";
import type { PriceItem } from "./types";
import { symbolName } from "./types";
import { PriceSection, fmtTime, sourceName } from "./components";

export default function App() {
  const { prices, session, offline } = usePoll();
  const items = prices?.items ?? [];

  // 头部主锚：优先 SGE.AU9999；非交易时段（如周末）无该值时降级到
  // 工行积存金或任意一条，避免误显示「加载中」（方案 §2.0 主锚 + 降级）
  const headline =
    items.find((i) => i.symbol === "SGE.AU9999") ??
    items.find((i) => i.symbol === "BANK.ICBC.ACC") ??
    items[0];
  const headlineIsAnchor = headline?.symbol === "SGE.AU9999";
  const intl = items.filter((i) => i.price_type === "intl" || i.symbol === "SHFE.AU0");
  const sgeRest = items.filter((i) => i.price_type === "exchange_base" && i.symbol !== "SGE.AU9999");
  const shau = items.filter((i) => i.price_type === "shau_benchmark");
  const bankBars = items.filter((i) => i.price_type === "bank_investment_bar");
  const bankOthers = items.filter((i) => i.price_type === "bank_accumulation" || i.price_type === "bank_paper_gold");
  const brandRetail = items.filter((i) => i.price_type === "brand_retail");
  const brandBars = items.filter((i) => i.price_type === "brand_investment_bar");
  const brandRecycle = items.filter((i) => i.price_type === "brand_recycle" || i.price_type === "brand_exchange_deduct");
  const marketRecycle = items.filter((i) => i.price_type === "market_recycle");

  return (
    <div className="app">
      {offline && <div className="offline-bar">连接中断，正在重试…（显示最后数据）</div>}

      {/* 头部：主锚 SGE Au99.99 */}
      <header className="headline">
        <h1>今日金价</h1>
        {prices ? (
          headline ? (
            <>
              <div className="headline-price">
                {headline.price.toLocaleString("zh-CN", { minimumFractionDigits: 2 })}
                <span className="unit"> 元/克</span>
                {headline.change_pct != null && (
                  <span className={headline.change_pct >= 0 ? "up" : "down"}>
                    {" "}
                    {headline.change_pct >= 0 ? "▲" : "▼"}
                    {Math.abs(headline.change_pct).toFixed(2)}%
                  </span>
                )}
              </div>
              <div className="headline-meta">
                {headlineIsAnchor ? "黄金 9999（Au99.99）" : symbolName(headline.symbol)} ·{" "}
                {sourceName(headline.source)} · 更新于 {fmtTime(headline.quote_time)}
                {!headlineIsAnchor && " · 交易时段将切换为 Au99.99"}
              </div>
            </>
          ) : (
            <div className="headline-price muted">暂无数据</div>
          )
        ) : (
          <div className="headline-price muted">加载中…</div>
        )}
        <div className={`market-status ${session?.market_open ? "open" : "closed"}`}>
          {session?.market_open ? "● 交易中" : `○ 已收盘${session?.next_open ? ` · 下次开盘 ${fmtTime(session.next_open)}` : ""}`}
        </div>
      </header>

      <PriceSection title="国际行情" items={intl} note="美元/盎司，上游行情约 15 分钟延迟" />
      <PriceSection title="上金所行情" items={[...sgeRest, ...shau]} />

      <PriceSection
        title="银行投资金条"
        items={bankBars}
        note="银行每日上午更新挂牌价；不区分克重规格，以银行网点实际挂价为准"
      />
      <PriceSection title="银行积存金 / 纸黄金" items={bankOthers} note="积存金赎回与纸黄金买卖为不同业务，买入价即客户卖出所得" />

      <PriceSection
        title="品牌零售挂牌"
        items={brandRetail}
        note="品牌挂牌价为总部指导价，门店实际成交通常低 10-30 元/克（克减活动），以门店为准"
      />
      <PriceSection title="品牌投资金条" items={brandBars} />
      <PriceSection title="品牌回收 / 换购" items={brandRecycle} note="现金回收与换购抵扣为不同口径" />
      <PriceSection title="市场回收参考" items={marketRecycle} note="来源为市场综合报价，仅供参考" />

      <footer className="footer">
        <p>数据来源：{sources(items)} · 价格仅供参考，非投资建议，以各银行/品牌营业网点实际挂价为准</p>
        {prices && <p>页面更新于 {fmtTime(prices.updated_at)}</p>}
      </footer>
    </div>
  );
}

function sources(items: PriceItem[]): string {
  const set = new Set(items.map((i) => sourceName(i.source)));
  return [...set].join("、") || "—";
}
