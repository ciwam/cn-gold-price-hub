# 金价查询 Web 应用 — 数据源与实现方案

> 调研日期：2026-12-06。所有标注「已验证」的接口均经实际请求测试通过；其余标注了置信度。
> 调研方式：6 个并行专项（交易所 / 银行金条 / 首饰金 / 回收价 / 聚合 API / 合规架构）。

## 一、结论先行

| 需求 | 推荐数据源 | 更新频率 | 验证状态 |
|---|---|---|---|
| 交易所实时金价 (SGE) | 新浪 `hq.sinajs.cn`（主）+ SGE 官网 XHR（备） | 交易时段 5s 轮询 | ✅ 已验证 |
| 期货/国际金价 (SHFE/伦敦金/COMEX) | 新浪 `nf_AU0` / `hf_XAU` / `hf_GC`，腾讯可作备份 | 60s 轮询（hf_* 上游延迟 ~15 分钟） | ✅ 已验证 |
| 银行投资金条价格 | 金投 jijinhao 接口（工/建/中/农/平安/浦发 6 家金条挂牌价，日更） | 日更（约 09:00-10:30） | ✅ 已验证 |
| 银行积存金/纸黄金（工行官方） | 工行 A00622（积存金，展示 ActivePrice）/ A00505（如意金积存，单位分）/ A00500（纸黄金） | 分钟级（60s 轮询） | ✅ 已验证 |
| 首饰品牌金价 | 周大福/六福/周六福官方 API（六福为盘中可变价）+ jijinhao 实时 code / huangjinjiage（其余品牌）→ 金投文章兜底 | 官方 API 30min 轮询；聚合日更 | ✅ 已验证 |
| 银行回收价 | **无公开接口** → 银行回购 = SGE Au99.99 − [10,30] 元/克区间估算；品牌回收 = 官方 API 精确价 | 日级 | ⚠️ 部分验证 |
| 一站式兜底 | `huangjinjiage.cn/jinrijinjia.html`（金店价/银行金条/回收价/国际行情四类数据） | 日更 + panjia2.js 实时 | ✅ 已验证 |

## 二、核心数据源明细

### 0. 产品定位与口径定义（钉死）

**产品定位**：v1 为公开上线的非经营性个人网站（个人 ICP 备案），面向中文用户的金价信息聚合展示，不提供交易功能；移动端优先的响应式单页（≤768px 单列卡片），纯中文；纯只读——无用户系统、无登录、无收藏、无价格提醒（v2 备选）。

**主锚品种**：全站「今日金价」头部大字、涨跌幅基准、回收估算公式 = **SGE Au99.99 最新价**（新浪 `gds_AU9999` 第 3 字段；涨跌幅基准 SGE 现货用昨收、沪金期货用昨结）。

**术语三分**（UI 文案区分）：**积存金赎回**（银行赎回积存份额）/ **银行回购**（银行买回实物金条）/ **品牌回收**（金店折现旧金，常要求换购）。买卖视角统一表述为「银行买入价（客户卖出所得）/ 银行卖出价（客户买入成本）」。

**工行四个数字的品种关系**（不可互比）：

| 数值 | 产品 | price_type |
|---|---|---|
| 812.86 | A00622 积存金 ActivePrice（RegPrice 803.89 为定投价，仅存档） | 银行积存金 |
| 828.15/807.86 | A00505 如意金**积存**买入/卖出价——**不是实物金条挂牌价** | 银行积存金 |
| 810.62/811.12 | A00500 账户贵金属（纸黄金） | 银行纸黄金 |
| 830.15 | jijinhao JO_78650 如意**金条**挂牌价 | 银行投资金条 |

> 原「工行金条三源互差 1 元」表述作废：A00505（积存）与 JO_78650（金条）是不同品种。同口径的聚合 vs 官方差 1-2 元仍成立。**银行金条价不区分克重规格**（已实测：cngold 表格无规格列、A00505 返回无克重字段，均为每银行一个元/克价）。

**夜盘/日盘时点差异（已实测钉死）**：新浪 AU9999=806.32（12-05 凌晨 02:30 夜盘收盘）vs SGE 官网 782.49（12-04 日盘收盘）是同一品种的时点差异——夜盘从 782.49 涨到 806.32。**要最新价用新浪（含夜盘），要日盘收盘基准用官网 `POST /graph/Dailyhq (instid=Au99.99)`**（返回 ['日期',开,收,低,高]）。

**六福回收 926 存疑**：比市场价 806 还高 120 元/克，疑似「以旧换新抵扣价」而非现金回购。盘中核实；若为换购抵扣改标 `品牌换购抵扣` 或不展示。周大福 784（价差 22 元）是正常现金回购口径。

### 2.1 交易所行情（新浪财经接口 — 最稳的一条通道）

一次请求可拿全部品种，免费无 key，需 GBK 解码 + `Referer: https://finance.sina.com.cn`：

```
https://hq.sinajs.cn/list=gds_AUTD,gds_AU9999,gds_AGTD,nf_AU0,hf_XAU,hf_GC
```

- `gds_*`：SGE 现货（Au(T+D)、Au99.99、Ag(T+D)），字段：买/卖/最新/开高低/时间/昨收/昨结/成交量
- `nf_AU0`：上期所沪金主力连续合约，含五档盘口
- `hf_XAU` / `hf_GC`：伦敦金现货 / COMEX 期货（美元/盎司），可能有 ~15 分钟延迟
- 实测参考值（2026-12-05 收盘）：AUTD 806.00、AU9999 806.32、沪金 807.78、伦敦金 $3794.92
- 已实测确认的代码细节：`gds_AU100G` 必须大写（小写返回空）；`gds_MAUTD` 有效（mAu(T+D)）；`gds_MAU` 无效勿用
- Referer 校验是 sina 系域级白名单（带其他域名同样 403），必须由服务端补头
- 注意：`hf_*` 为美元计价，换算元/克需汇率源（可顺带取新浪 `fx_susdcnh`）；高频调用会封 IP，服务端缓存 5-30 秒

备选/兜底（注意：腾讯无 SGE 品种代码，只能兜国际盘；SGE 现货的兜底是 SGE 官网 XHR）：
- **腾讯** `https://qt.gtimg.cn/q=hf_XAU,hf_GC`：免 Referer，但无 SGE 品种（返回 `none_match`），只做国际盘备份
- **东方财富** `push2.eastmoney.com/api/qt/ulist.np/get?secids=118.AUTD,118.AU9999,113.aum`（JSON、字段全；但海外网络实测频繁被重置，境内服务器可能可用，需重试+容错）
- **SGE 官网 XHR** `https://www.sge.com.cn/graph/quotations`（POST instid=Au99.99，分钟级时间序列，需 Referer + X-Requested-With；akshare 的 `spot_realtime_sge()` 同源）
- **不可用**：goldprice.org（403）、exchangerate.host（需 key）、metals.live（下线）、聚 juhe.cn 黄金接口（已下线，勿信旧教程）

### 2.2 银行投资金条

**工商银行（最大发现 — 国内唯一公开到这个程度的银行）**，免登录、免签名、免 Cookie，JSON：

```
POST https://mybank.icbc.com.cn/servlet/AsynGetDataServlet
```

| tranCode | 内容 | 实测 |
|---|---|---|
| `A00622` | 积存金实时价：ActivePrice / RegPrice / 赎回价 SellPrice / 当日高低 | 812.86 元/克 |
| `A00505` | 如意金积存买入/卖出价（单位为分，÷100） | 买入 828.15 |
| `A00500&Area_code=0200` | 账户贵金属（纸黄金）买卖价 | 买 810.62 / 卖 811.12 |

**招商银行**：接口存在但**签名强制（已实测）**——不带签名返回 HTTP 200 + 业务错误 `{"code":"CFN0495","message":"appId不能为空！"}`，签名算法已从其前端 umi.js 逆向钉死：`Signature = Base64(SM4-ECB(key=UTF8('c4SpSZx9&pQr9tc8'), plaintext=UTF8(appId+'|'+Timespan)))`，appId=`LB50.22_CmbGold`（需 header：appId、Timespan 毫秒时间戳、Signature，另加 X-B3-BusinessId）。**v1 不实现**（私有签名随时可换，维护成本高），招行金条价 v1 不展示（与交行/中信/邮储同等对待），官方接口列入 v2。

**其余各银行（中行/建行/农行/平安/浦发等）→ 金投 jijinhao 聚合接口**（一次请求多代码）：

```
https://api.jijinhao.com/history/quotejs.htm?codes=JO_78650,JO_78649,JO_78648,JO_321178&currentPage=1&pageSize=1
Referer: https://www.cngold.org/
```

- 实测：工行如意金条 830.15、中行 818.58、建行龙鼎 830.50、农行传世之宝 830.32（元/克）
- **银行覆盖以实测为准（仅 6 家）**：工行 JO_78650、建行 JO_78648、中行 JO_78649、农行 JO_321178、平安 JO_78656、浦发 JO_94699，另有中国黄金 JO_78646、上金所金条 JO_78651。招行（仅旧页静态 code 235 高赛尔）、交行、中信、邮储、民生在这套接口里**无实时 code**——招行价走其官方接口或金投文章，其余行暂不展示
- **返回顺序不按请求顺序排列**，必须按返回项的 code 字段（q124）匹配，不能按数组下标取值
- **页面 codes 列表混有大量已停更的废弃 code**（沪金主力停在 2019、粤贵银 2017 等），聚合时必须按 q59 时间戳过滤新鲜度；JO_60374（沪金主力）已失效勿用
- 品牌相关 code 实测语义：JO_56037 = 周大福**金条价**（1003），不是零售足金价（零售走 pageData.do）；**JO_42658 = 老凤祥铂金价（550），不是黄金**，老凤祥足金走 pageData.do(brandId=2881)；周生生金条 JO_56045、六福金条 JO_56041、周六福金条 JO_42656、菜百金条 JO_42645、老庙 JO_42637、高赛尔 JO_52681
- `realtime/quotejs.htm` 变体还覆盖 SGE 品种（JO_9753 黄金T+D、JO_71 Au9999）——**覆盖面最广的单一接口**
- 代码清单从 `https://www.cngold.org/img_date/bank_gold.html` 页面的 `class="JO_xxx"` 批量提取
- 银行金条价为日更（每日上午）；纸黄金类为日终价
- 另有品牌历史接口：`https://www.cngold.org/sgapp/price/gold/pageData.do?brandId=2880`（2880 周大福/2881 老凤祥/2887 周生生/2882 周六福/2883 六福/2884 菜百/2885 老庙/2886 金至尊，含数万条历史）。注意：返回是 `var json = [...]` JS 赋值需去前缀；`priceUnit` 是字符串 `"null"`；**香港产品单位是港元/两（司马两 37.429g），与内地元/克同表混排，展示必须区分**
- 京东金融 XHR（`api.jdjygold.com/gw2/generic/produTools/h5/m/getGoldPrice?goldCode=CZB-JCJ`）：**浙商银行**积存金实时价（免 key 免头，实测 805.31，tradeDateTime 为无时区 LocalDateTime 需按北京时间解析），可作银行档备用源

**已确认不可用**：建行 XML（数据停在 2024-12-19）、农行 GoldInfoV2（404）、中行官网（只剩外汇报价）。

### 2.3 首饰品牌金价

**官方 API 三家已验证（最可靠的一手数据，均免鉴权）**：

| 品牌 | URL | 实测 (2026-12-06) |
|---|---|---|
| 周大福 | `https://api2.ctfmall.com/gateway/ctfmall-common2-server/common/ctfTodayGoldPriceNew?timestamp=<ms>` | 零售 1137 / 回收 784 元/克；**投资金有两个子类：工艺金章金条 1003 / 投资黄金 879，解析必须按 displayName 区分** |
| 六福 | `https://www.lukfook.com/api/goldprice/page` | 零售 1164.8 / 回收 926 / 换购 966.1；周日仍在实时刷新（record_date 到分钟级） |
| 周六福 | `https://mrg-yun.zlf.cn/admin/goldPrice/getPub` | 足金999 1132 / 999.9 1142 |

**硬规则（实测交叉验证得出）：品牌零售价一律官方 API 优先，聚合站只覆盖无官方接口的品牌。** 反例：huangjinjiage 报六福 1135 vs 六福官方 1164.8，差近 30 元（聚合滞后）；工行金条三源互差 1 元（官方 828.15 / huangjinjiage 829.15 / jijinhao 830.15）——聚合站与官方可有 ±1-2 元误差，同屏展示必须带各自来源和时间戳。

**其余品牌（老凤祥/周生生/老庙/周大生/菜百/潮宏基/谢瑞麟/水贝）→ 聚合（首选 huangjinjiage，兜底金投文章）**：

- **品牌零售价也有实时 code（已实测钉死）**：jijinhao realtime 接口 `codes=JO_42660,JO_56040`（周大福足金零售 1137）、`JO_42625/JO_56048`（周生生 1137）、`JO_42634`（老庙 1136），q63=现价、q59=时间。code 清单在各品牌页 JS 的 `joCode` 明文数组中（如 `cngold.org/matter/zhoudafu/`）。**JO_71 已确认 = Au9999**（q68='Au9999'，值/时间戳与新浪 gds_AU9999 完全同源）
- **首选** `https://www.huangjinjiage.cn/jinrijinjia.html`：静态 HTML 四类数据（金店价/银行金条/回收价/国际行情），GET + `curl -L` + UTF-8。其金店表 = 各品牌当日挂牌价转载；「今日金价 810」类数字为市场综合参考价（≈SGE±5 元），不与品牌挂牌混排
- **panjia2.js 偏移已校准（已实测钉死）**：60s 源码定义 `今日金价 start:1 / 黄金_9999 start:53 / 黄金_T+D start:57 / 伦敦金 start:25 / 纽约金 start:33`，取值规则 `sell=list[start], today=list[start+1], high=+2, low=+3`。实测 idx53-56 = Au9999 的昨收/最高/开/最低（与新浪逐一相等），idx57-60 = Au(T+D) 对应四值——**偏移定义与我们实测一致，无冲突**（早前「对不上」是拿错时点对比所致）。需 `curl -L`（http 301 → https）
- **兜底** 金投网品牌频道每日文章：`m.cngold.org/home/lm47/`（周大福 lm47、老凤祥 lm48、菜百 lm49、周生生 lm71、六福 lm72、老庙 lm74、周六福 lm76），正文有结构化 `<table>`
- 周生生官网被 Akamai 拦（403）；老庙接口 404；老凤祥/周大生/菜百官网无金价 → 全走聚合

### 2.4 回收价格（最难的一块 — 没有公开接口）

- **银行回购价无公开 API**：工行只在 App/公众号；建行需网银登录；招行是 SPA 壳；平安官网无。**行业现状就是封闭的**
- **可行方案（钉死）**：**银行回购 = 区间展示**，初始 `SGE Au99.99 最新价 − [10, 30] 元/克`（银行为 [10,30]、品牌现金回收为 [10,25]，按 price_type 分档而非全站一个区间）；UI 文案「回收参考 776~796 元/克（估算），误差可达 ±5 元/克，以银行实际报价为准」。**品牌回收 = 精确价**（官方 API 自带），与银行估算区间分组展示、不跨组排序。校准：每日抓金投回收文章后自动反推价差重算 [X,Y]，每周人工复核
- **参考值来源**：金投网回收栏目 `https://www.cngold.org/matter/huangjinhuishou/`，每日 9:30-14:30 发文（综合回收价 / 金店回收价 / 水贝回收价三类），解析正文表格；其页面侧栏数据有错乱，只取正文。**抓取时刻钉死：每日 11:00 与 15:00 各抓一次**（10:30 单次会漏 14:30 发文）；告警线 = 当日 15:30 未更新
- **校准口径修正**：金投「综合回收价 795」是金店/市场渠道口径，**不用于校验银行回购公式**，单独作为「市场综合回收参考」展示；银行档价差在拿到银行 App 实价前保持 [10,30] 标注「未实测」；品牌档用周大福 784（价差 22）等官方回收价校准
- 官方一手：周大福（784，现金回购）API 自带；六福 926 口径待核实（见 §2.0）
- 水贝市场无任何公开 API，只能靠金投网每日文章

> **回收价估算的校准闭环（审核补充）**：落地做法：① UI 展示「回收参考区间 = SGE 价 − [X, Y]」而非某行精确价；② 金投文章每日反推价差自动校准（分银行/金店/水贝三档）；③ 品牌档用官方回收价（周大福 784）作锚点；④ UI 标注「估算，误差可达 ±N 元/克」（N = 最近 7 日 |估算中点−文章实际价| 最大值取整，初值 5）。

## 三、合规要点（重要）

1. **SGE 官方红线**：上金所《行情产品服务》明确「未经许可不得传播、经营、使用交易所交易信息」，实时行情展示类授权给了彭博/万得/同花顺/东财等 19 家。个人自用/演示走新浪接口风险低；**若公开商用，应接入已授权机构的数据或申请授权**（86-021-33128725）
2. **ICP 备案（审核补充）**：既然 M4 计划部署境内服务器，域名 ICP 备案是强制的（个人站也强制，周期 1-4 周，**需提前启动，直接影响上线时间**），并区分非经营性/经营性备案
3. **聚合数据二次传播（审核补充）**：大量抓金投网/huangjinjiage 的数据再对外展示属于二次传播，这些站的数据版权未评估。商用时应优先官方一手源（品牌官方 API、工行官方接口），聚合源仅作兜底
4. 银行/品牌页面均标注「价格仅供参考，以营业网点挂价为准」→ 应用内必须：标注每个价格的数据来源 + 更新时间 + 免责声明（「非投资建议」）
5. **自家 API 防滥用（审核补充）**：`/api/prices` 需按 IP 限流（`golang.org/x/time/rate`，如 1 req/s/IP）+ 缓存兜底，否则 5s 轮询 × N 用户会把压力传导到新浪/工行、连累本机 IP 被上游封。限流打在缓存前，列入 M2
6. 控制频率（交易所 ≥3-5 秒/次、聚合站每日 1 次）、服务端统一出口（加 Referer/UA）、前端不直连上游
7. 非官方接口随时可能改：做好降级链路（按品种分链，见下节）

## 四、架构设计

数据按源分档（轮询周期已钉死）：

```
┌─ 实时档（仅交易时段）───────────────────────┐
│  SGE 现货+沪金（新浪）      每 5s            │
│  国际盘 hf_XAU/hf_GC（新浪）每 60s（上游~15min延迟）│
│  工行 A00622/A00505        每 60s（分钟级） │
│  品牌官方 API（三家）       每 30min（六福盘中可变）│
└──────────────┬──────────────────────────────┘
               ▼
     进程内缓存（sync.Map + 锁，不引入 Redis）
     fetcher 周期主动刷新，API 只读缓存
     stale 判定 = 3×抓取周期（15s）
               ▼
┌─ 日更档（cron Asia/Shanghai）────────────────┐
│  jijinhao 批量 codes      每日 10:30 + 14:00 补抓│
│  huangjinjiage 四类数据   每日 10:30          │
│  金投回收文章             每日 11:00 + 15:00  │
│  → 幂等键 (source,symbol,trade_date) 当日成功跳过│
└──────────────┬──────────────────────────────┘
               ▼
   REST API：/api/prices + /api/prices/history + /api/session
               ▼
   前端：HTTP 轮询（SSE 列入 v2）
   交易时段 5s / 非交易时段 60s（由 /api/session 驱动）
   实时区（交易所/国际盘）+ 日更区（银行金条/品牌金/回收）
```

要点：
- **前端不直连任何上游接口**（CORS + IP 暴露 + 反爬），全部走自家 API
- **降级链按品种分链（已钉死）**：SGE 现货 新浪 → SGE 官网 XHR（单品种 POST）→ 东财 118.*（境内实测后定去留）；国际盘 新浪 → 腾讯；期货 新浪 → 东财，东财不可用时退「空值+stale」。触发 = 主源连续 3 次失败；恢复探测 = 主源每 5 分钟探一次、连续 2 次成功切回；上游请求超时统一 5s（新浪/腾讯 3s）
- **数据校验 sanity 层**：`Validate(pp) error` 统一在入库前调用——价格 ∈ (100, 5000) 元/克；与上一有效值偏离超 **3%**（工行/jijinhao 日更源放宽到 5%，开盘首笔豁免）拒绝入库并告警；jijinhao 按返回 code（q124）匹配而非下标、按 q59 过滤废弃 code（新鲜度阈值：日更源 26h、实时源 10min；q59 缺失/为 0 → 丢弃 + warn，累计 3 次告警）；跨品牌合理性检查：品牌回收价彼此差 >50 元/克告警
- **三态展示（钉死）**：① 正常 = 值 + 来源 + 更新时间；② 滞后 = 显示最后有效值灰显 +「数据更新于 HH:mm，可能滞后」（实时源 >5min、日更源 >24h 未更新）；③ 不可用 = 显示「数据暂不可用」，不渲染数值（滞后持续 >1h（实时）/>48h（日更），或 sanity 拒绝入库）
- **交易日历（钉死）**：仅约束交易所实时档（品牌/银行日更区不依赖）。JSON schema：`[{"date":"2027-01-01","name":"元旦","markets":["sge","shfe"]}]`；夜盘按交易日组织。收盘兜底：交易时段内连续 10 分钟价格与时间戳均未推进 → 判定收盘。节假日表逐年人工维护（每年 11 月底国务院发布次年安排后更新）
- **trade_date 判定规则（钉死）**：所有 naive 时间按 Asia/Shanghai 解释；`00:00 ≤ t < 03:00 → 次一交易日；03:00-09:00 → 前一交易日；周五 20:00 后 → 下周一`；周末抓到的数据 trade_date 取源内时间戳日期，另存 `fetched_at`
- **时区**：定时器显式 `time.LoadLocation("Asia/Shanghai")`；存储统一 UTC，展示层转 CST
- **口径标签 price_type 枚举（钉死）**：`exchange_base`（SGE 现货）/ `futures`（沪金）/ `intl`（伦敦金/COMEX）/ `bank_investment_bar`（银行金条）/ `bank_accumulation`（银行积存金，含京东浙商）/ `bank_paper_gold`（银行纸黄金）/ `brand_retail`（品牌零售，纯度变体用 symbol 区分如 `BRAND.CTF.RETAIL.999.9`）/ `brand_investment_bar`（品牌金条，工艺 1003 与投资 879 用 symbol 区分）/ `brand_recycle`（品牌现金回收）/ `brand_exchange_deduct`（品牌换购抵扣）/ `market_recycle`（市场综合回收，子类 综合/金店/水贝）/ `recycle_estimate`（回收估算区间）/ `shau_benchmark`（上海金基准价）
- **symbol 规范命名（钉死）**：`{market}.{instrument}[.{variant}]`，如 `SGE.AU9999`、`SGE.AUTD`、`SHFE.AU0`、`XAU.USD`、`BANK.ICBC.BAR`、`BANK.ICBC.ACC`、`BRAND.CTF.RETAIL`；每 fetcher 的「上游 code → 规范 symbol」映射表进附录；v1 静态配置 code 白名单，不动态抓页面提取
- **DB DDL（钉死）**：
  ```sql
  CREATE TABLE prices(source TEXT, symbol TEXT, price_type TEXT, weight INT DEFAULT 0,
    price REAL, currency TEXT, unit TEXT, quote_time TEXT, trade_date TEXT,
    updated_at TEXT, PRIMARY KEY(source, symbol, price_type, weight));
  CREATE INDEX idx_prices_type ON prices(price_type);
  CREATE TABLE price_history(source TEXT, symbol TEXT, price_type TEXT,
    trade_date TEXT, ts TEXT, price REAL, PRIMARY KEY(source,symbol,price_type,ts));
  CREATE INDEX idx_hist_sym ON price_history(symbol, trade_date);
  CREATE TABLE source_health(source TEXT PRIMARY KEY, last_success_at TEXT,
    consecutive_fails INT);  -- 重启可恢复，告警依赖它
  ```
  单写连接 + `busy_timeout=5000ms` + WAL；实时档 history 快照周期 60s（去重：同 symbol 同价格同分钟跳过；盘后 10 分钟价格无变化则停写）
- **API 契约（钉死）**：时间统一 ISO8601 带 +08:00；涨跌幅无基准返回 null（前端显示「--」）。
  ```
  GET /api/prices → {"updated_at":"...+08:00","poll_interval":5,"items":[
    {"symbol":"SGE.AU9999","price_type":"exchange_base","price":806.00,
     "currency":"CNY","unit":"g","source":"sina","quote_time":"...+08:00",
     "stale":false,"change_pct":null}]}
  GET /api/prices/history?symbol=SGE.AU9999&days=7|30|365
  GET /api/session → {"market_open":false,"poll_interval":60,"next_open":"..."}
  错误：{"error":{"code":"rate_limited","message":"..."}}（429 带 Retry-After）
  ```
  限流：`x/time/rate` 每 IP 1 qps + burst 5，键取 X-Forwarded-For 首个 IP（无则 RemoteAddr）；前端 429 指数退避至多 60s 显示「更新延迟」，请求失败保留旧数据 + 断连角标
- **单位换算（钉死）**：换算集中在 fetcher 出口；DB 存原始口径（currency+unit）+ 换算后 `price_cny_per_g`；A00505 ÷100；司马两 ÷37.429×汇率；价格 REAL 保留 2 位小数。美元换算公式：`元/克 = 美元价 ÷ 31.1035 × fx_susdcnh`（v1 国际盘只展示美元原值不做换算；汇率入库不上 UI）
- **多源仲裁（钉死）**：primary/verify 映射——SGE 现货（新浪 / SGE 官网 XHR，verify 每 5min）、国际盘（新浪 / 腾讯，同频）、品牌零售（官方 API / 金投文章，verify 每日）、银行金条（jijinhao / huangjinjiage，verify 每日）。**>10 元告警仅适用于同口径主备源**；品牌零售不参与仲裁（官方优先，聚合只做新鲜度校验）；容差：交易所 ±0.5 元、银行 ±2 元、品牌 ±30 元，超差告警不静默
- **监控告警（钉死）**：阈值——实时源 last_success >5min、日更源（银行/品牌）当日 14:30 未更新、回收文章当日 15:30 未更新即告警；「骤降」= 同源当日产出条数 < 昨日同窗的 50%；告警通道 = **钉钉 webhook**（Server酱/Bark 备选）
- **目录布局（钉死）**：以二进制所在目录为工作目录（支持 `-data-dir` / `-log-dir` 参数覆盖）：
  ```
  <bin_dir>/
  ├── gold-price-hub        # 可执行文件
  ├── data/                 # SQLite 数据库（gold.db + WAL/SHM）
  │   └── backups/          # 每日 .backup 快照（保留 30 天）
  └── logs/                 # 应用日志 + 价格 JSONL 日志
  ```
- **SQLite 备份（钉死）**：每日 `sqlite3 .backup` 快照写入 `data/backups/gold-YYYYMMDD.db`（保留 30 天自动清理；v2 需异地时再推对象存储）；JSONL 追加日志 = PricePoint JSON + fetched_at，写入 `logs/prices-YYYYMMDD.jsonl`，先写日志成功后写 DB（日志失败仅告警不阻断）
- **日志归档（钉死）**：应用日志（zap/slog，格式 `logs/app-YYYYMMDD.log`）与 JSONL 价格日志均按天滚动；每日 00:05 的 cron 任务把**前一日**日志 gzip 压缩为 `.gz`（`app-20261205.log` → `app-20261205.log.gz`），压缩后保留 90 天自动清理
- **监控与运维参数表（钉死）**：连续失败 N=3；恢复探测 X=5min；偏离阈值 3%（日更源 5%）；sanity 上限 5000、下限 100；收盘判定 10 分钟未推进；q59 新鲜度 日更 26h/实时 10min；缓存 stale 15s；history 快照 60s
- **明确不做（v1 范围控制，钉死）**：白银 `gds_AGTD` 顺带抓取但不入库不展示（铂金暂无已验证数据源，v2 立项前需单独调研）；美元金不换算展示（v2 备选）；SSE（v2 备选）；Redis（单实例不需要）；天行数据（触发条件：新浪月内 ≥2 次长时间故障再评估）；60s 自部署仅限 M1 开发期对照数据用，不进生产链路，M2 前拆除；招行签名接口（v2）
- **补充数据源（审核建议）**：上海金基准价 SHAU——SGE 官网 `https://www.sge.com.cn/sjzx/shanghaiAuAuto?start_date=...`（GET，服务端直出 HTML 表格：交易日期/合约 SHAU/场次 早盘|午盘/轮次/价格，无鉴权免签名，实测 2026-12-04 午盘 782.49）；仲裁锚点取 10:15 上午基准价；SGE 官方历史回填 ≥1 年（`/graph/Dailyhq` 日 K JSON 更易解析）
- 品牌挂牌价口径注明：「总部指导价，门店实际成交通常低 10-30 元/克（克减活动），本站不采集门店价」

技术栈（已定）：**Go + React + SQLite**。

- **Go 后端**（单二进制部署简单）：net/http + goroutine 定时抓取（实时档 `time.Ticker`，日更档 `robfig/cron`）；每来源一个 fetcher（`internal/fetcher/sina.go` / `icbc.go` / `jijinhao.go` / `huangjinjiage.go` / `brand.go`（三家官方 API）/ `sge.go` / `tencent.go` / `eastmoney.go` / `jd.go`），统一接口：

  ```go
  type PricePoint struct {
      Source, Symbol, PriceType string
      Price                     float64
      Currency, Unit            string // 原始口径
      QuoteTime                 time.Time
      TradeDate                 string // 业务日期，按 §2.0 规则判定
      FetchedAt                 time.Time
  }
  type Fetcher interface {
      Name() string
      Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error)
  }
  ```

  分层：退避/限流 = Fetcher 包装层（decorator）；sanity = 统一 `Validate(pp) error`；降级链 = 外层 registry 按品种编排
- **SQLite**（`modernc.org/sqlite` 纯 Go 驱动，免 CGO）：DDL 见上节，WAL 模式
- **React 前端**（Vite + TS）：移动端优先响应式；Go `embed` 打包，单二进制部署
- GBK 解码用 `golang.org/x/text/encoding/simplifiedchinese`；JSONP/JS 变量格式（新浪、jijinhao）用正则提取后再 `json.Unmarshal`
- **M1 验收标准（钉死）**：新浪 6 品种、工行 3 tranCode、jijinhao 8 code、huangjinjiage 三表各抽 1 行，与源页面数值一致

## 五、风险与坑（实测得出）

| 坑 | 说明 |
|---|---|
| 新浪接口必须带 Referer | 已实测确认 403；且是 sina 系域级白名单（带其他域名也拒）；GBK 编码需转码；字段按位置解析无文档 |
| 代码大小写敏感 | `gds_AU100G` 大写才有值，小写返回空；`gds_MAUTD` 有效、`gds_MAU` 无效 |
| 腾讯无 SGE 品种 | `sg_Au9999` 等返回 `none_match`，腾讯只能兜国际盘（hf_XAU/hf_GC，免 Referer，数值与新浪一致） |
| jijinhao 返回顺序不保证 | 必须按返回 code 匹配，不能按下标；页面 code 清单混有停更 5-9 年的废弃 code，必须按 q59 过滤 |
| 金投 code 语义陷阱 | JO_42658 是老凤祥**铂金**不是黄金；JO_56037 是周大福**金条**不是零售足金 |
| pageData.do 格式陷阱 | `var json = [...]` 需去前缀；`priceUnit` 是字符串 "null"；香港产品是港元/两（37.429g/两）与元/克混排 |
| 工行 A00505 单位是分 | buyprice=82815 是 828.15 元/克，直接用会放大 100 倍；响应无时间戳字段 |
| 东方财富从海外 IP 频繁被重置 | 若部署境内服务器可能可用，值得实测 |
| 建行 XML 停更于 2024-12-19 | 不要用 |
| 金投网页面侧栏数据错乱 | 同一品种显示两个数，解析只取正文表格 |
| huangjinjiage.cn 是 HTTP 301 跳转 | 需 curl -L；实际编码 UTF-8（60s 源码按 GB2312 是过时写法）。panjia2 偏移已校准（见 §2.3） |
| 金十 sge.json 更新滞后 3 周 | 最新只到 2026-11-13，只适合历史回溯（2014 年起 2951 个交易日），不可作近期行情 |
| SGE graph/quotations 响应结构 | 价格在 `data` 字段非 `prices`；盘后部分点为 0 需过滤；分钟线从夜盘 20:00 起跨日 |
| 招行签名 key 可能更换 | 从其前端 umi.js 可再逆向；非核心源，可弃 |
| 交易日 vs 周末 | 验证当天为周日，接口返回最近交易日（12-04/05）数据属正常；周一开盘需实测盘中刷新频率 |
| 品牌价源偶发断更 | 金投网六福频道断更过；三态展示处理（见 §四） |
| 聚合与官方有 ±1-2 元误差 | 同口径聚合 vs 官方差 1-2 元；六福聚合滞后官方近 30 元 → 品牌价一律官方优先，同屏必带来源和时间戳 |
| SGE delaystr 字段时间异常 | graph/quotations 的 delaystr 显示比北京时间超前，不可依赖，以数据行内时间戳为准 |
| 新浪返回内含时间戳字段 | gds_* 第 7 段=时间、第 13 段=日期，可作数据新鲜度校验与 trade_date 判定 |
| 品牌零售实时 code 需维护 | JO_42660/56040（周大福零售）等清单在各品牌页 joCode 数组中，需列入附录映射表 |

## 六、建议实施路线

1. **M1 — 数据层原型**（先跑通再建站）：7 个 fetcher（新浪 / 工行 / jijinhao / huangjinjiage / 品牌官方 API×1 模块 / SGE 官网 / 京东金融），带 sanity 校验 + 退避限流（Fetcher decorator），定时抓取落库 + JSONL 日志，按验收标准命令行验证
2. **M2 — API + 简单前端**：按契约实现 /api/prices、/api/session + 单页展示（实时区 + 日更区 + 三态展示 + 来源标注 + 免责声明）+ 自家 API 按 IP 限流
3. **M3 — 完善体验**：走势图（7 天/30 天/1 年三档；SGE 官方历史回填 ≥1 年，`/graph/Dailyhq` 按天粒度）、涨跌幅、回收价区间估算面板（金投文章每日校准）、非交易时段状态（交易日历 + 节假日表）、上海金基准价 SHAU
4. **M4 — 生产化**：部署境内服务器（顺便实测东财接口，不可用则从降级链移除）、按品种降级链 + 恢复探测、监控告警（钉钉 webhook）、SQLite 每日备份、**启动 ICP 备案**（提前启动，周期 1-4 周）

## 七、配置与部署（钉死）

**配置文件**：`config.yaml`（放二进制目录，YAML；代码里 `envsubst` 式默认值兜底，配置缺失也能启动）：
```yaml
server:
  addr: ":8080"
  base_url: ""            # 反代后用于生成外链，可空
data_dir: "./data"
log_dir: "./logs"
poll:
  sge: 5s                 # 实时档 SGE+沪金
  intl: 60s               # 国际盘
  icbc: 60s               # 工行
  brand: 30m              # 品牌官方 API
frontend_poll: 5s         # 由 /api/session 下发
alerts:
  dingtalk_webhook: ""    # 空 = 不告警，只记日志
  min_interval: 10m       # 同类告警去重间隔
recycle_estimate:
  bank: [10, 30]          # 校准前初始价差区间
  brand: [10, 25]
upstreams:                # 各 fetcher 的 code 白名单（symbol 映射见附录 A）
  sina: [SGE.AUTD, SGE.AU9999, SHFE.AU0, XAU.USD, XAU.GC]
  ...
```

**部署形态**：单二进制 + 同目录 config.yaml + data/ + logs/；Linux systemd 服务（`Restart=always`，`After=network-online.target`）；无反代时直接 `:8080`，有反代时 nginx/caddy 挂 `X-Forwarded-For`。健康检查 `GET /api/health` → `{"ok":true,"db":true,"last_fetch":{"sina":"..."}}`（供监控探测，不计入限流）。

**优雅退出**：SIGTERM/SIGINT → 停止 ticker/cron → flush JSONL → `DB.Close()`（WAL checkpoint）→ 退出，超时 10s 强制。启动时：自动 `mkdir data logs`、跑迁移（DDL 版本表 `schema_migrations`）、补抓当日未完成的日更任务（按幂等键判断）。

**进程配置加载顺序**：config.yaml → 环境变量（`GPH_` 前缀，如 `GPH_ALERTS_DINGTALK_WEBHOOK`）→ 命令行参数，后者覆盖前者。

## 八、前端页面结构（v1，单页）

```
┌─────────────────────────────┐
│ 头部：今日金价（主锚 SGE.AU9999）│
│  大字 806.00 元/克 ±涨跌%       │
│  更新时间 + 交易状态（交易中/已收盘）│
├─────────────────────────────┤
│ 实时区（交易时段自动刷新）        │
│  SGE 现货卡片组：AUTD/AU9999    │
│  沪金主力 / 伦敦金 / COMEX      │
│  （伦敦金标 $/oz + 延迟标注）     │
├─────────────────────────────┤
│ 银行区（日更）                  │
│  金条价表格：6 家银行 + 中国黄金    │
│  工行积存金/纸黄金（分组小卡片）    │
├─────────────────────────────┤
│ 品牌区（日更/半日更）             │
│  零售挂牌 / 投资金条 两个 Tab     │
│  每行：品牌名 价格 涨跌 更新时间    │
├─────────────────────────────┤
│ 回收区                        │
│  银行回购参考区间（估算，标注）    │
│  品牌现金回收（精确价）           │
│  市场综合回收参考                │
├─────────────────────────────┤
│ 走势图（M3）：SGE.AU9999 7天/30天/1年│
├─────────────────────────────┤
│ 页脚固定：数据来源列表 + 更新时间    │
│ 免责声明「非投资建议，以官方挂价为准」│
└─────────────────────────────┘
```

组件规范：所有价格组件统一三态（正常/滞后灰显/不可用占位）；≤768px 单列；卡片式布局；颜色约定：涨红跌绿（中国市场惯例）。

## 九、待周一（2026-12-07）盘中验证清单

以下事项需在交易时段实测后回填方案：

1. **盘中刷新频率实测**：新浪 gds_*（确认秒级还是分钟级推进）、工行 A00622/A00505（确认 60s 轮询是否合适）
2. **AU100g 盘中验证**：`gds_AU100G` 交易时段是否有值
3. **SGE 官网 XHR 全品种**：graph/quotations 的 instid 传 `Au(T+D)` 等带括号品种是否可用（决定其兜底覆盖面）
4. **东财接口境内可达性**：部署环境实测 118.* secids（决定期货降级链去留）
5. **六福回收 926 口径**：对照其官网页面文案确认是现金回购还是换购抵扣
6. **开盘跳变测试**：开盘瞬间上游价与周五收盘的跳变应 < sanity 阈值 3%，验证阈值合理性（夜盘大涨后日盘开盘可能贴阈值）

## 附录 A：symbol 映射表（上游 code → 规范 symbol）

| 规范 symbol | 上游 code | 来源 | price_type | 说明 |
|---|---|---|---|---|
| `SGE.AUTD` | `gds_AUTD` / `JO_9753` | 新浪 / jijinhao | exchange_base | 黄金 T+D |
| `SGE.AU9999` | `gds_AU9999` / `JO_71` | 新浪 / jijinhao | exchange_base | **主锚品种** |
| `SGE.AU100G` | `gds_AU100G` | 新浪 | exchange_base | 100g 金，盘中待验 |
| `SGE.MAUTD` | `gds_MAUTD` | 新浪 | exchange_base | mAu(T+D) |
| `SGE.AGTD` | `gds_AGTD` | 新浪 | （v1 不展示） | 白银 T+D，仅抓取 |
| `SHFE.AU0` | `nf_AU0` / `JO_165732` | 新浪 / jijinhao | futures | 沪金主力连续 |
| `XAU.USD` | `hf_XAU` | 新浪/腾讯 | intl | 伦敦金 $/oz |
| `XAU.GC` | `hf_GC` | 新浪/腾讯 | intl | COMEX $/oz |
| `BANK.ICBC.BAR` | `JO_78650` | jijinhao | bank_investment_bar | 工行如意金条 |
| `BANK.CCB.BAR` | `JO_78648` | jijinhao | bank_investment_bar | 建行龙鼎金条 |
| `BANK.BOC.BAR` | `JO_78649` | jijinhao | bank_investment_bar | 中行金条 |
| `BANK.ABC.BAR` | `JO_321178` | jijinhao | bank_investment_bar | 农行传世之宝 |
| `BANK.PINGAN.BAR` | `JO_78656` | jijinhao | bank_investment_bar | 和谐平安金条 |
| `BANK.SPDB.BAR` | `JO_94699` | jijinhao | bank_investment_bar | 浦发投资金条 |
| `BANK.CHINAGOLD.BAR` | `JO_78646` | jijinhao | bank_investment_bar | 中国黄金投资金条 |
| `BANK.ICBC.ACC` | `A00622` | 工行 | bank_accumulation | 积存金（展示 ActivePrice） |
| `BANK.ICBC.ACCUM` | `A00505` | 工行 | bank_accumulation | 如意金积存（÷100） |
| `BANK.ICBC.PAPER` | `A00500&Area_code=0200` | 工行 | bank_paper_gold | 纸黄金（人民币账户金） |
| `BANK.CZB.ACC` | `goldCode=CZB-JCJ` | 京东金融 | bank_accumulation | 浙商积存金 |
| `BRAND.CTF.RETAIL` | `ctfTodayGoldPriceNew` 足金零售 / `JO_42660`,`JO_56040` | 周大福官方 / jijinhao | brand_retail | 零售挂牌 |
| `BRAND.CTF.BAR.CRAFT` | 官方 API 工艺金章金条 1003 / `JO_56037` | 周大福官方 / jijinhao | brand_investment_bar | 工艺金条 |
| `BRAND.CTF.INVEST` | 官方 API 投资黄金 879 | 周大福官方 | brand_investment_bar | 投资黄金 |
| `BRAND.CTF.RECYCLE` | 官方 API 足金回购 784 | 周大福官方 | brand_recycle | 现金回收 |
| `BRAND.LKF.RETAIL` | lukfook `GoldS` / `JO_56041`(金条) | 六福官方 / jijinhao | brand_retail | 1164.8 |
| `BRAND.LKF.RECYCLE` | lukfook `GoldB` | 六福官方 | brand_recycle | **926 口径待核实** |
| `BRAND.LKF.EXCHANGE` | lukfook `GoldT` | 六福官方 | brand_exchange_deduct | 换购 966.1 |
| `BRAND.ZLF.RETAIL.999` | zlf `getPub` 足金999 | 周六福官方 | brand_retail | 1132 |
| `BRAND.ZLF.RETAIL.9999` | zlf `getPub` 足金999.9 | 周六福官方 | brand_retail | 1142 |
| `BRAND.CSS.RETAIL` | `JO_42625` / `JO_56048` | jijinhao | brand_retail | 周生生 |
| `BRAND.LFX.RETAIL` | `JO_42658`(铂金)除外，黄金走 pageData.do(brandId=2881) | 金投 | brand_retail | 老凤祥 |
| `BRAND.LM.RETAIL` | `JO_42634` | jijinhao | brand_retail | 老庙 |
| `BRAND.CB.RETAIL` | `pageData.do(brandId=2884)` | 金投 | brand_retail | 菜百 |
| `RECYCLE.MARKET.GENERAL` | 金投回收文章·综合 | 网页解析 | market_recycle | 市场综合回收参考 |
| `RECYCLE.MARKET.STORE` | 金投回收文章·金店 | 网页解析 | market_recycle | 金店回收 |
| `RECYCLE.MARKET.SHUIBEI` | 金投回收文章·水贝 | 网页解析 | market_recycle | 水贝回收 |
| `RECYCLE.ESTIMATE.BANK` | 计算值 | 内部 | recycle_estimate | SGE−[10,30] 区间 |
| `SGE.SHAU` | shanghaiAuAuto 早盘 10:15 价 | SGE 官网 | shau_benchmark | 上海金基准价 |

> jijinhao 通用字段对照：`q124=code`、`q63=现价`、`q1=最新价`、`q59=更新时间戳`（含日期）、`q70=涨跌`、`q68=品种名`。响应外壳 `var quot_str=[...]`，去前缀正则 `^var\s+\w+\s*=\s*`；pageData.do 外壳 `var json=[...];`。
