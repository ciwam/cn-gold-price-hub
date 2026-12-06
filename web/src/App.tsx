import { useEffect, useState } from "react";
import { usePoll } from "./usePoll";
import type { PriceItem } from "./types";
import { symbolName } from "./types";
import { PriceSection, fmtTime, sourceName } from "./components";
import { Sparkline } from "./Sparkline";

interface RecycleEstimateRow {
  kind: string;
  lo: number;
  hi: number;
  note: string;
}

interface RecycleResponse {
  anchors: Record<string, number>;
  ranges: RecycleEstimateRow[];
  as_of: string;
}

export default function App() {
  const { prices, session, offline } = usePoll();
  const [recycle, setRecycle] = useState<RecycleResponse | null>(null);
  const items = prices?.items ?? [];

  // 回收估算随轮询一起刷新
  useEffect(() => {
    fetch("/api/recycle-estimate")
      .then((r) => (r.ok ? r.json() : null))
      .then(setRecycle)
      .catch(() => {});
  }, [prices?.updated_at]);

  // 头部主锚：优先建设银行龙鼎金条（活跃数据或其最后值，滞后时灰显标注）；
  // 无建行数据时退到 SGE.AU9999 及其它国内克价品种。
  // 兜底白名单：换购抵扣/回收/国际盘(USD)等口径不能当「今日金价」展示。
  const HEADLINE_FALLBACK_TYPES = new Set([
    "exchange_base",
    "bank_investment_bar",
    "shau_benchmark",
  ]);
  // 建行可能有两个源（金投/今日金价网），取报价时间最新的一条
  const ccbRows = items
    .filter((i) => i.symbol === "BANK.CCB.BAR")
    .sort((a, b) => b.quote_time.localeCompare(a.quote_time));
  const headline =
    ccbRows[0] ??
    items.find((i) => i.symbol === "SGE.AU9999") ??
    items.find((i) => HEADLINE_FALLBACK_TYPES.has(i.price_type) && i.currency === "CNY" && !i.stale);
  const headlineIsAnchor = headline?.symbol === "SGE.AU9999";
  const intl = items.filter((i) => i.price_type === "intl" || i.symbol === "SHFE.AU0");
  const sgeRest = items.filter((i) => i.price_type === "exchange_base" && i.symbol !== "SGE.AU9999");
  const shau = items.filter((i) => i.price_type === "shau_benchmark");
  const bankBars = items.filter((i) => i.price_type === "bank_investment_bar");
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
              <div className={`headline-price${headline.stale ? " muted" : ""}`}>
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
                {headline.stale && " · 数据可能滞后"}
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

      {/* 走势图（M3）：默认展示「今日金价」当前品种，可切换到上金所 Au99.99 日 K（7天/30天/1年） */}
      <section className="section">
        <h2>金价走势</h2>
        <p className="section-note">
          {headlineIsAnchor ? "上海黄金交易所 Au99.99 每日收盘价（官方日 K）" : "默认品种为「今日金价」当前展示的价格，可切换到上海黄金交易所 Au99.99"}
        </p>
        <div className="card">
          <Sparkline
            symbols={[
              ...(headline && !headlineIsAnchor ? [{ symbol: headline.symbol, name: symbolName(headline.symbol) }] : []),
              { symbol: "SGE.AU9999", name: "上海金 Au99.99" },
            ]}
          />
        </div>
      </section>

      <PriceSection title="国际行情" items={intl} note="美元/盎司，上游行情约 15 分钟延迟" placeholder />
      <PriceSection title="上金所行情" items={[...sgeRest, ...shau]} placeholder />

      <PriceSection
        title="银行投资金条"
        items={bankBars}
        note="银行每日上午更新挂牌价；不区分克重规格，以银行网点实际挂价为准"
        placeholder
      />
      <PriceSection
        title="品牌零售挂牌"
        items={brandRetail}
        note="品牌挂牌价为总部指导价，门店实际成交通常低 10-30 元/克（克减活动），以门店为准"
        placeholder
      />
      <PriceSection title="品牌投资金条" items={brandBars} placeholder />
      {/* 回收 / 换购：品牌精确价 + 银行/品牌回购估算区间（银行无公开接口，SGE−价差估算） */}
      <PriceSection title="品牌回收 / 换购" items={brandRecycle} note="现金回收与换购抵扣为不同口径" placeholder />
      <PriceSection title="市场回收参考" items={marketRecycle} note="来源为市场综合报价，仅供参考" placeholder />
      <section className="section">
        <h2>银行回购参考</h2>
        <p className="section-note">
          银行回购无公开报价，按「上金所 Au99.99 − 回收价差」估算
          {recycle?.anchors["SGE.AU9999"] != null && (
            <>（锚点 {recycle.anchors["SGE.AU9999"].toFixed(2)} 元/克）</>
          )}
        </p>
        {recycle && recycle.ranges.length > 0 ? (
          <div className="grid">
            {recycle.ranges.filter((r) => r.kind === "bank").map((r) => (
              <div className="card" key={r.kind}>
                <div className="price-name">
                  工行等银行回购
                  <span className="badge">估算</span>
                </div>
                <div className="price-value">
                  {r.lo.toFixed(2)} ~ {r.hi.toFixed(2)}
                  <span className="price-unit"> 元/克</span>
                </div>
                <div className="price-meta">
                  <span className="muted">误差可达 ±5 元/克，以银行实际报价为准</span>
                </div>
              </div>
            ))}
          </div>
        ) : (
          <div className="card muted" style={{ padding: 14, fontSize: 13 }}>
            暂无可用的回购估算（等待 Au99.99 报价）
          </div>
        )}
      </section>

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
