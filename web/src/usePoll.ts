import { useEffect, useRef, useState } from "react";
import type { PricesResponse, SessionResponse } from "./types";

// usePoll 自适应轮询：间隔由 /api/session 驱动（交易时段 5s / 非交易 60s），
// 429 时指数退避至多 60s（方案 §四 契约），请求失败保留旧数据 + 断连标记。
export function usePoll() {
  const [prices, setPrices] = useState<PricesResponse | null>(null);
  const [session, setSession] = useState<SessionResponse | null>(null);
  const [offline, setOffline] = useState(false);
  const backoffRef = useRef(1); // 退避倍数（秒），失败翻倍至 60

  useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout>;

    const tick = async () => {
      try {
        const [pr, se] = await Promise.all([
          fetch("/api/prices").then((r) => {
            if (r.status === 429) throw Object.assign(new Error("429"), { limited: true });
            if (!r.ok) throw new Error(String(r.status));
            return r.json() as Promise<PricesResponse>;
          }),
          fetch("/api/session").then((r) => {
            if (!r.ok) throw new Error(String(r.status));
            return r.json() as Promise<SessionResponse>;
          }),
        ]);
        if (cancelled) return;
        setPrices(pr);
        setSession(se);
        setOffline(false);
        backoffRef.current = 1;
        timer = setTimeout(tick, Math.max(pr.poll_interval, se.poll_interval) * 1000);
      } catch (e) {
        if (cancelled) return;
        setOffline(true);
        // 所有失败（429/5xx/网络错误）统一指数退避：不回写倍数的话
        // delay 恒为 2s，服务故障时每个客户端都变成 2s 重试风暴
        backoffRef.current = Math.min(backoffRef.current * 2, 60);
        timer = setTimeout(tick, backoffRef.current * 1000);
      }
    };
    tick();
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, []);

  return { prices, session, offline };
}
