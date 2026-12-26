import { useEffect, useRef, useState } from "react";

interface HistoryPoint {
  trade_date: string;
  ts: string;
  price: number;
}

// last_ts 取最后一个点的 ts（辅助函数，避免 points 未定义时的空访问）。
function last_ts(points: HistoryPoint[]): string {
  return points[points.length - 1]?.ts ?? "";
}

// tipDate 悬停日期：历史日 K 显示「MM/DD」，当天分时点带时分「MM/DD HH:MM」
// （分时点与日 K 同一天时只有带时分才能区分位置）。
function tipDate(tradeDate: string, ts: string, lastTradeDate: string): string {
  const md = tradeDate.slice(5).replace("-", "/");
  if (tradeDate !== lastTradeDate) return md;
  const d = new Date(ts);
  if (isNaN(d.getTime())) return md;
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  return `${md} ${hh}:${mm}`;
}

const RANGES = [
  { days: 7, label: "7 天" },
  { days: 30, label: "30 天" },
  { days: 365, label: "1 年" },
] as const;

// Sparkline 纯 SVG 走势图（不加图表库）：折线 + 端点价 + 涨跌着色。
// 鼠标悬停/触摸时显示十字线与当日收盘价（pointer events，桌面与移动端一致）。
// symbols 多于一个时显示品种切换（第一个为默认 = 今日金价当前品种）。
export function Sparkline({ symbols }: { symbols: { symbol: string; name: string }[] }) {
  const [symbolIdx, setSymbolIdx] = useState(0);
  const symbol = symbols[symbolIdx] ?? symbols[0];
  const [days, setDays] = useState<number>(30);
  const [points, setPoints] = useState<HistoryPoint[] | null>(null);
  const [err, setErr] = useState(false);
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const svgRef = useRef<SVGSVGElement | null>(null);

  useEffect(() => {
    let cancelled = false;
    setPoints(null);
    setErr(false);
    setHoverIdx(null);
    // 429 时退避重试（与 usePoll 一致），最多 3 次
    const fetchHistory = async (attempt: number) => {
      try {
        const r = await fetch(`/api/prices/history?symbol=${encodeURIComponent(symbol.symbol)}&days=${days}`);
        if (r.status === 429 && attempt < 3) {
          setTimeout(() => {
            if (!cancelled) fetchHistory(attempt + 1);
          }, 1000 * 2 ** attempt);
          return;
        }
        if (!r.ok) throw new Error(String(r.status));
        const d = await r.json();
        if (!cancelled) setPoints(d.points ?? []);
      } catch {
        if (!cancelled) setErr(true);
      }
    };
    fetchHistory(0);
    return () => {
      cancelled = true;
    };
  }, [symbol.symbol, days]);

  const w = 700;
  const h = 180;
  const pad = { l: 8, r: 56, t: 12, b: 20 };

  if (err) return <div className="spark-empty">走势数据加载失败</div>;
  if (points == null) return <div className="spark-empty">加载中…</div>;
  if (points.length < 2) return <div className="spark-empty">历史数据不足（每日收盘将逐步累积）</div>;

  const prices = points.map((p) => p.price);
  // 循环求最值：Math.min(...prices) 在点数超 ~12.4 万时抛 RangeError（365 天视图）
  let min = Infinity;
  let max = -Infinity;
  for (const p of prices) {
    if (p < min) min = p;
    if (p > max) max = p;
  }
  const span = max - min || 1;
  // X 轴按真实时间分布（方案一）：日 K 点按天拉开，当天分时点自然挤在末段，
  // 避免「按点序均分」时同一天的几十个点把历史区间压扁
  const t0 = new Date(points[0].ts).getTime();
  const t1 = new Date(last_ts(points)).getTime();
  const spanT = t1 - t0 || 1;
  const xOf = (p: HistoryPoint) => {
    const t = new Date(p.ts).getTime();
    return pad.l + ((t - t0) / spanT) * (w - pad.l - pad.r);
  };
  const x = (i: number) => xOf(points[i]);
  const y = (p: number) => pad.t + (1 - (p - min) / span) * (h - pad.t - pad.b);

  const line = points.map((p, i) => `${i === 0 ? "M" : "L"}${x(i).toFixed(1)},${y(p.price).toFixed(1)}`).join(" ");
  // 面积填充路径：折线闭合到底边（渐变用，视觉上「托住」曲线）
  const area = `${line} L${x(points.length - 1).toFixed(1)},${h - pad.b} L${pad.l},${h - pad.b} Z`;
  const up = prices[prices.length - 1] >= prices[0];
  const color = up ? "var(--up)" : "var(--down)";
  const colorRaw = up ? "#d0342c" : "#0a8f4e"; // 渐变 stops 需字面量（CSS 变量在 SVG 渐变中不稳）
  const last = points[points.length - 1];
  const changePct = ((last.price - prices[0]) / prices[0]) * 100;
  // 网格线：3 条水平参考线（25%/50%/75% 高度），标注区间内的对应价位
  const gridLevels = [0.25, 0.5, 0.75].map((f) => ({
    y: pad.t + f * (h - pad.t - pad.b),
    price: min + (1 - f) * span,
  }));

  // 悬停点：指针位置 → 时间上最近的数据点（viewBox 坐标换算，preserveAspectRatio=none 拉伸下仍准确）
  const pickIdx = (clientX: number): number | null => {
    const svg = svgRef.current;
    if (!svg) return null;
    const rect = svg.getBoundingClientRect();
    if (rect.width === 0) return null;
    const vx = ((clientX - rect.left) / rect.width) * w;
    const t = t0 + ((vx - pad.l) / (w - pad.l - pad.r)) * spanT;
    // 二分找时间上最近的点（points 按 ts 升序）
    let lo = 0, hi = points.length - 1;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (new Date(points[mid].ts).getTime() < t) lo = mid + 1;
      else hi = mid;
    }
    const idx = lo;
    if (idx <= 0) return 0;
    if (idx >= points.length) return points.length - 1;
    const a = new Date(points[idx - 1].ts).getTime();
    const b = new Date(points[idx].ts).getTime();
    return t - a <= b - t ? idx - 1 : idx;
  };

  const onPointerMove = (e: React.PointerEvent<SVGSVGElement>) => {
    setHoverIdx(pickIdx(e.clientX));
  };

  const hover = hoverIdx != null ? points[hoverIdx] : null;
  // 气泡贴近左右边缘时内收，避免裁切
  const tipX = hover ? Math.min(Math.max(x(hoverIdx!), 40), w - pad.r - 40) : 0;
  return (
    <div className="spark">
      <div className="spark-header">
        {symbols.length > 1 ? (
          <div className="spark-ranges spark-symbols">
            {symbols.map((s, i) => (
              <button
                key={s.symbol}
                className={symbolIdx === i ? "active" : ""}
                onClick={() => setSymbolIdx(i)}
              >
                {s.name}
              </button>
            ))}
          </div>
        ) : (
          <span className="spark-name">{symbol.name}</span>
        )}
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
      <div className="spark-plot">
        <svg
          ref={svgRef}
          viewBox={`0 0 ${w} ${h}`}
          className="spark-svg"
          preserveAspectRatio="none"
          onPointerMove={onPointerMove}
          onPointerDown={onPointerMove}
          onPointerLeave={() => setHoverIdx(null)}
          onPointerUp={() => setHoverIdx(null)}
          onTouchStart={(e) => e.preventDefault()}
          style={{ touchAction: "none" }}
        >
          <defs>
            <linearGradient id="spark-fill" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={colorRaw} stopOpacity="0.16" />
              <stop offset="100%" stopColor={colorRaw} stopOpacity="0.01" />
            </linearGradient>
          </defs>
          {/* 面积渐变填充（在折线下方） */}
          <path d={area} fill="url(#spark-fill)" stroke="none" />
          {/* 折线：vector-effect 固定线宽，preserveAspectRatio=none 拉伸下不变形 */}
          <path d={line} fill="none" stroke={color} strokeWidth="2" vectorEffect="non-scaling-stroke" strokeLinejoin="round" strokeLinecap="round" />
          {/* 端点：外圈光晕 + 实心点（non-scaling r 用双层圆模拟） */}
          <circle cx={x(points.length - 1)} cy={y(last.price)} r="6" fill={colorRaw} opacity="0.15" />
          <circle cx={x(points.length - 1)} cy={y(last.price)} r="3.2" fill={colorRaw} stroke="#fff" strokeWidth="1.4" />

          {hover && (
            <g className="spark-cursor">
              <line
                x1={x(hoverIdx!)} y1={pad.t}
                x2={x(hoverIdx!)} y2={h - pad.b}
                stroke="rgba(20,20,16,0.35)" strokeWidth="1" strokeDasharray="2 3" vectorEffect="non-scaling-stroke"
              />
              <circle cx={x(hoverIdx!)} cy={y(hover.price)} r="7" fill={colorRaw} opacity="0.18" />
              <circle cx={x(hoverIdx!)} cy={y(hover.price)} r="4.2" fill={colorRaw} stroke="#fff" strokeWidth="1.6" />
            </g>
          )}
        </svg>
        {/* 文字层：HTML 绝对定位，不被 preserveAspectRatio=none 拉压变形 */}
        <div className="spark-overlay">
          {/* 水平网格线 + 价位标注（HTML 层不受拉伸） */}
          {gridLevels.map((g, i) => (
            <div key={i}>
              <div className="spark-gridline" style={{ top: `${(g.y / h) * 100}%` }} />
              <span className="spark-label muted" style={{ top: `${(g.y / h) * 100}%` }}>
                {g.price.toFixed(0)}
              </span>
            </div>
          ))}
          <span
            className="spark-label last"
            style={{ top: `${(y(last.price) / h) * 100}%`, color }}
          >
            {last.price.toFixed(2)}
          </span>
          <span
            className="spark-label muted"
            style={{ top: `${(y(max) / h) * 100}%` }}
          >
            最高 {max.toFixed(2)}
          </span>
          <span
            className="spark-label muted"
            style={{ top: `${(y(min) / h) * 100}%` }}
          >
            最低 {min.toFixed(2)}
          </span>
          {hover && (
            <div
              className="spark-tip"
              style={{
                left: `${(tipX / w) * 100}%`,
                top: 0,
                transform: `translateX(-50%) ${hoverIdx !== null && hoverIdx > points.length / 2 ? "" : ""}`,
              }}
            >
              <div className="spark-tip-price">{hover.price.toFixed(2)}</div>
              <div className="spark-tip-date">{tipDate(hover.trade_date, hover.ts, last.trade_date)}</div>
            </div>
          )}
        </div>
      </div>
      <div className="spark-footer">
        <span>{points[0].trade_date} ~ {last.trade_date}</span>
        <span className={up ? "up" : "down"}>
          区间 {up ? "+" : ""}{changePct.toFixed(2)}%
        </span>
      </div>
    </div>
  );
}
