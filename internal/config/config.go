package config

import (
	"flag"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Server struct {
	Addr    string `yaml:"addr"`
	BaseURL string `yaml:"base_url"`
}

type Poll struct {
	SGE   time.Duration `yaml:"sge"`
	Intl  time.Duration `yaml:"intl"`
	ICBC  time.Duration `yaml:"icbc"`
	Brand time.Duration `yaml:"brand"`
}

type Alerts struct {
	DingtalkWebhook string        `yaml:"dingtalk_webhook"`
	MinInterval     time.Duration `yaml:"min_interval"`
}

type RecycleEstimate struct {
	Bank  [2]float64 `yaml:"bank"`
	Brand [2]float64 `yaml:"brand"`
}

type Config struct {
	Server          Server          `yaml:"server"`
	DataDir         string          `yaml:"data_dir"`
	LogDir          string          `yaml:"log_dir"`
	Poll            Poll            `yaml:"poll"`
	FrontendPoll    time.Duration   `yaml:"frontend_poll"`
	Alerts          Alerts          `yaml:"alerts"`
	RecycleEstimate RecycleEstimate `yaml:"recycle_estimate"`
	HolidaysPath    string          `yaml:"-"` // -holidays 命令行参数
}

func defaults() Config {
	return Config{
		Server:  Server{Addr: ":8080"},
		DataDir: "./data",
		LogDir:  "./logs",
		Poll: Poll{
			SGE:   5 * time.Second,
			Intl:  60 * time.Second,
			ICBC:  60 * time.Second,
			Brand: 30 * time.Minute,
		},
		FrontendPoll: 5 * time.Second,
		Alerts:       Alerts{MinInterval: 10 * time.Minute},
		RecycleEstimate: RecycleEstimate{
			Bank:  [2]float64{10, 30},
			Brand: [2]float64{10, 25},
		},
	}
}

// Load 三级覆盖：defaults → config.yaml → 环境变量 → 命令行参数。
func Load(args []string) (*Config, error) {
	cfg := defaults()

	fs := flag.NewFlagSet("gold-price-hub", flag.ContinueOnError)
	configPath := fs.String("config", "deploy/config.yaml", "配置文件路径")
	addr := fs.String("addr", "", "HTTP 监听地址（覆盖 config，如 :23039）")
	dataDir := fs.String("data-dir", "", "SQLite 数据目录（覆盖 config）")
	logDir := fs.String("log-dir", "", "日志目录（覆盖 config）")
	holidays := fs.String("holidays", "holidays.json", "交易日历（节假日）JSON 路径")
	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("解析命令行参数: %w", err)
	}

	if b, err := os.ReadFile(*configPath); err == nil {
		if err := yaml.Unmarshal(b, &cfg); err != nil {
			return nil, fmt.Errorf("解析 %s: %w", *configPath, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取 %s: %w", *configPath, err)
	}

	applyEnv(&cfg)

	if *addr != "" {
		cfg.Server.Addr = *addr
	}
	if *dataDir != "" {
		cfg.DataDir = *dataDir
	}
	if *logDir != "" {
		cfg.LogDir = *logDir
	}
	cfg.HolidaysPath = *holidays

	// 运行时校验：非正周期会让 time.NewTicker panic 杀死进程（nohup 无守护），
	// 必须启动时 fail-fast
	for name, d := range map[string]time.Duration{
		"poll.sge":      cfg.Poll.SGE,
		"poll.intl":     cfg.Poll.Intl,
		"poll.icbc":     cfg.Poll.ICBC,
		"poll.brand":    cfg.Poll.Brand,
		"frontend_poll": cfg.FrontendPoll,
	} {
		if d <= 0 {
			return nil, fmt.Errorf("配置校验失败: %s 必须 > 0，当前为 %v", name, d)
		}
	}
	return &cfg, nil
}

// applyEnv 环境变量覆盖，GPH_ 前缀，下划线对应层级，如 GPH_DATA_DIR、GPH_ALERTS_DINGTALK_WEBHOOK。
func applyEnv(cfg *Config) {
	if v := os.Getenv("GPH_SERVER_ADDR"); v != "" {
		cfg.Server.Addr = v
	}
	if v := os.Getenv("GPH_SERVER_BASE_URL"); v != "" {
		cfg.Server.BaseURL = v
	}
	if v := os.Getenv("GPH_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := os.Getenv("GPH_LOG_DIR"); v != "" {
		cfg.LogDir = v
	}
	if v := os.Getenv("GPH_FRONTEND_POLL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.FrontendPoll = d
		}
	}
	if v := os.Getenv("GPH_ALERTS_DINGTALK_WEBHOOK"); v != "" {
		cfg.Alerts.DingtalkWebhook = v
	}
	for i, key := range []string{"GPH_POLL_SGE", "GPH_POLL_INTL", "GPH_POLL_ICBC", "GPH_POLL_BRAND"} {
		if v := os.Getenv(key); v != "" {
			if d, err := time.ParseDuration(v); err == nil {
				switch i {
				case 0:
					cfg.Poll.SGE = d
				case 1:
					cfg.Poll.Intl = d
				case 2:
					cfg.Poll.ICBC = d
				case 3:
					cfg.Poll.Brand = d
				}
			}
		}
	}
}
