import { useEffect, useState } from "react";

interface HistoryPoint {
  trade_date: string;
  ts: string;
  price: number;
}

const RANGES = [
  { days: 7, label: "7 天" },
  { days: 30, label: "30 天" },
  { days: 365, label: "1 年" },
] as const;

// Sparkline 纯 SVG 走势图（不加图表库）：折线 + 端点价 + 涨跌着色。
export function Sparkline({ symbol, name }: { symbol: string; name: string }) {
  const [days, setDays] = useState<number>(30);
  const [points, setPoints] = useState<HistoryPoint[] | null>(null);
  const [err, setErr] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setPoints(null);
    setErr(false);
    fetch(`/api/prices/history?symbol=${encodeURIComponent(symbol)}&days=${days}`)
      .then((r) => (r.ok ? r.json() : Promise.reject(r.status)))
      .then((d) => {
        if (!cancelled) setPoints(d.points ?? []);
      })
      .catch(() => {
        if (!cancelled) setErr(true);
      });
    return () => {
      cancelled = true;
    };
  }, [symbol, days]);

  const w = 700;
  const h = 180;
  const pad = { l: 8, r: 56, t: 12, b: 20 };

  if (err) return <div className="spark-empty">走势数据加载失败</div>;
  if (points == null) return <div className="spark-empty">加载中…</div>;
  if (points.length < 2) return <div className="spark-empty">历史数据不足（每日收盘将逐步累积）</div>;

  const prices = points.map((p) => p.price);
  const min = Math.min(...prices);
  const max = Math.max(...prices);
  const span = max - min || 1;
  const x = (i: number) => pad.l + (i / (points.length - 1)) * (w - pad.l - pad.r);
  const y = (p: number) => pad.t + (1 - (p - min) / span) * (h - pad.t - pad.b);

  const line = points.map((p, i) => `${i === 0 ? "M" : "L"}${x(i).toFixed(1)},${y(p.price).toFixed(1)}`).join(" ");
  const up = prices[prices.length - 1] >= prices[0];
  const color = up ? "var(--up)" : "var(--down)";
  const last = points[points.length - 1];
  const changePct = ((last.price - prices[0]) / prices[0]) * 100;

  return (
    <div className="spark">
      <div className="spark-header">
        <span className="spark-name">{name}</span>
        <div className="spark-ranges">
          {RANGES.map((r) => (
            <button
              key={r.days}
              className={days === r.days ? "active" : ""}
              onClick={() => setDays(r.days)}
            >
              {r.label}
            </button>
          ))}
        </div>
      </div>
      <svg viewBox={`0 0 ${w} ${h}`} className="spark-svg" preserveAspectRatio="none">
        <path d={line} fill="none" stroke={color} strokeWidth="1.8" />
        <circle cx={x(points.length - 1)} cy={y(last.price)} r="3" fill={color} />
        <text x={w - pad.r + 6} y={y(last.price) + 4} className="spark-label" fill={color}>
          {last.price.toFixed(2)}
        </text>
        <text x={w - pad.r + 6} y={y(min) + 4} className="spark-label muted">
          {min.toFixed(2)}
        </text>
        <text x={w - pad.r + 6} y={y(max) + 4} className="spark-label muted">
          {max.toFixed(2)}
        </text>
      </svg>
      <div className="spark-footer">
        <span>{points[0].trade_date} ~ {last.trade_date}</span>
        <span className={up ? "up" : "down"}>
          区间 {up ? "+" : ""}{changePct.toFixed(2)}%
        </span>
      </div>
    </div>
  );
}
