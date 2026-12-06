package fetcher

import (
	"strings"
	"testing"
	"time"
)

// 真实响应片段（2026-12-05 收盘实测），用作解析 fixture。
const sinaSample = `var hq_str_gds_AUTD="806.00,0,806.00,806.22,808.40,779.00,02:29:34,781.73,784.80,10016,2.00,3.00,2026-12-05,黄金延期";
var hq_str_gds_AU9999="806.32,0,796.11,809.98,809.00,779.00,02:30:00,782.49,786.50,13654,10.00,1.00,2026-12-05,沪金99";
var hq_str_nf_AU0="黄金连续,023000,784.800,810.900,780.660,0.000,807.700,807.780,807.780,0.000,802.340,3,4,161980.000,289002,沪,黄金,2026-12-05,1,,,,,,,,,799.323,807.660,9,807.620,3,807.500,1,807.240,3,808.020,2,808.100,10,808.160,4,808.200,10";
var hq_str_hf_XAU="3794.92,3733.270,3794.92,3795.27,3795.52,3630.55,05:55:00,3733.27,3735.00,0,0,0,2026-12-05,伦敦金（现货黄金）";
`

func TestSinaParseFields(t *testing.T) {
	m := sinaVarRe.FindAllStringSubmatch(sinaSample, -1)
	if len(m) != 4 {
		t.Fatalf("应解析出 4 个变量, got %d", len(m))
	}
	byCode := map[string]string{}
	for _, x := range m {
		byCode[x[1]] = x[2]
	}

	// gds_AU9999: 最新价 idx0, 时间 idx6, 日期 idx12
	f := strings.Split(byCode["gds_AU9999"], ",")
	if f[0] != "806.32" {
		t.Errorf("AU9999 最新价 = %q", f[0])
	}
	qt, err := time.ParseInLocation("2006-01-02 15:04:05", f[12]+" "+f[6], Cst)
	if err != nil || qt.Format("2006-01-02 15:04:05") != "2026-12-05 02:30:00" {
		t.Errorf("AU9999 报价时间解析 = %v err=%v", qt, err)
	}

	// nf_AU0: 最新价 idx8, 时间 idx1(HHMMSS), 日期 idx17
	f = strings.Split(byCode["nf_AU0"], ",")
	if f[8] != "807.780" {
		t.Errorf("沪金最新价 = %q", f[8])
	}
	if f[1] != "023000" {
		t.Errorf("沪金时间 = %q", f[1])
	}
	if f[17] != "2026-12-05" {
		t.Errorf("沪金日期 = %q", f[17])
	}

	// hf_XAU
	f = strings.Split(byCode["hf_XAU"], ",")
	if f[0] != "3794.92" {
		t.Errorf("伦敦金最新价 = %q", f[0])
	}
}

func TestSinaSymbolTable(t *testing.T) {
	// 附录 A 关键映射存在性
	for _, sym := range []string{"SGE.AU9999", "SGE.AUTD", "SHFE.AU0", "XAU.USD", "XAU.GC"} {
		if _, ok := sinaSymbols[sym]; !ok {
			t.Errorf("缺少 %s 映射", sym)
		}
	}
	if sinaSymbols["SGE.AU9999"].priceIdx != 0 || sinaSymbols["SHFE.AU0"].priceIdx != 8 {
		t.Error("价格下标应与实测一致：gds_* idx0、nf_* idx8")
	}
}
