# 部署指南（linux-amd64）

## 1. 构建

```bash
./deploy/dev.sh build
# 产物: dist/gold-price-hub-linux-amd64.tar.gz（内含单二进制 gold-price-hub）
```

## 2. 服务器安装

```bash
# 创建非特权用户与目录
sudo useradd -r -s /usr/sbin/nologin goldprice
sudo mkdir -p /opt/gold-price-hub
sudo tar -xzf gold-price-hub-linux-amd64.tar.gz -C /opt/gold-price-hub
cd /opt/gold-price-hub

# 可选：放一份 config.yaml（不带则全用默认值，见方案 §七）
# 服务默认读 ./deploy/config.yaml，放别处时用 -config 指定
# 首次手动跑一次确认能启动（Ctrl-C 退出）
sudo -u goldprice ./gold-price-hub
```

## 3. systemd 服务

```bash
sudo cp deploy/gold-price-hub.service /etc/systemd/system/
# 若部署路径不是 /opt/gold-price-hub，先改 service 文件里的路径
sudo systemctl daemon-reload
sudo systemctl enable --now gold-price-hub
sudo systemctl status gold-price-hub
```

日志：`journalctl -u gold-price-hub -f`，同时应用自身按天写 `logs/app-YYYYMMDD.log`
（每日 00:05 自动 gzip 前一日日志，保留 90 天；价格 JSONL 同步归档）。

## 4. 数据与备份

- SQLite：`data/gold.db`（WAL）
- 每日 00:10 自动快照到 `data/backups/gold-YYYYMMDD.db`，保留 30 天
- 异地备份（v2）：自行加 rsync/rclone 把 `data/backups/` 推到对象存储

## 5. 反向代理（可选）

nginx 示例（`X-Forwarded-For` 必须挂，限流按首 IP 计）：

```nginx
server {
    listen 80;
    server_name your-domain.example;
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header Host $host;
    }
}
```

## 6. 健康检查 / 监控

```bash
curl -s http://127.0.0.1:8080/api/health   # {"ok":true,"db":true}，不计入限流
```

钉钉告警：config.yaml 里 `alerts.dingtalk_webhook` 填机器人 webhook 即启用
（抓取失败、sanity 拒绝、DB 异常时推送，同类 10 分钟去重）。

## 7. 境内部署后待办

- 实测东财接口：config.yaml 设 `upstreams.eastmoney: true` 重启，观察
  `journalctl | grep chain` 是否有降级/恢复日志；不可达则移除该行（默认关）
- **ICP 备案**：个人非经营性备案，周期 1-4 周，域名需先实名；备案期间可先用
  IP:8080 访问测试
- 周一交易时段核对：SGE 刷新率、AU100G 实时性、开盘跳变 vs sanity 3% 阈值
