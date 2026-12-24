# 部署指南（linux-amd64）

## 0. 一键部署（推荐）

```bash
export SSHPASS=<远程服务器密码>
./deploy/dev.sh deploy
```

流程：清理缓存 → 本地构建打包 → 上传远程（tmp 原子切换，旧版保留 3 份）→
优雅重启 → 健康检查（/api/health）→ 清理缓存。

远程主机配置在本地未跟踪文件 `deploy/host.local.sh`（不入库，防公网仓库
泄露 IP/用户/端口；历史提交中的 IP 建议更换服务器或重写历史后轮换）：

```bash
# deploy/host.local.sh
SSH_HOST="qing@<服务器IP>"
SSH_PORT=<SSH端口>
```

目录 `/opt/cn-gold-price-hub`，服务监听
`28090`（对外经 nginx 反代 `23039` → `127.0.0.1:28090`，反代挂 X-Forwarded-For）。

其它远程操作：

```bash
./deploy/dev.sh deploy    # 部署（构建+上传+重启+健康检查）
```

查看远程日志/状态可手动 ssh：

```bash
ssh -p <SSH端口> <user>@<服务器IP> "tail -50 /opt/cn-gold-price-hub/logs/server.log"
ssh -p <SSH端口> <user>@<服务器IP> "curl -s http://localhost:28090/api/health"
```

## 1. 仅构建

```bash
./deploy/dev.sh build
# 产物: deploy/dist/gold-price-hub-linux-amd64.tar.gz（内含单二进制 gold-price-hub）
```

## 2. 服务器安装（手动方式）

```bash
# 创建非特权用户与目录
sudo useradd -r -s /usr/sbin/nologin goldprice
sudo mkdir -p /opt/cn-gold-price-hub
sudo tar -xzf gold-price-hub-linux-amd64.tar.gz -C /opt/cn-gold-price-hub
cd /opt/cn-gold-price-hub

# 可选：放一份 config.yaml（不带则全用默认值，见方案 §七）
# 服务默认读 ./deploy/config.yaml，放别处时用 -config 指定
# 首次手动跑一次确认能启动（Ctrl-C 退出）
sudo -u goldprice ./gold-price-hub -config config.yaml -data-dir data -log-dir logs
```

## 3. systemd 服务（可选，远程部署脚本用 nohup 亦可）

```bash
sudo cp deploy/gold-price-hub.service /etc/systemd/system/
# 若部署路径不是 /opt/cn-gold-price-hub，先改 service 文件里的路径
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

## 5. 反向代理

远程已由 nginx 反代：`23039`（对外）→ `127.0.0.1:28090`（服务），
配置在 `/opt/nginx/conf/conf.d/23039_cn-gold-price-hub.http`。
`X-Forwarded-For` 必须挂（限流按首 IP 计）。新增类似项目时参考：

```nginx
server {
    listen 23039;
    server_name localhost;
    location / {
        proxy_pass http://127.0.0.1:28090;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
    }
}
```

## 6. 健康检查 / 监控

```bash
curl -s http://127.0.0.1:28090/api/health   # {"ok":true,"db":true}，不计入限流
# 对外走 nginx: curl -s http://<服务器IP>:23039/api/health
```

钉钉告警：config.yaml 里 `alerts.dingtalk_webhook` 填机器人 webhook 即启用
（抓取失败、sanity 拒绝、DB 异常时推送，同类 10 分钟去重）。

## 7. 境内部署后待办

- 实测东财接口：config.yaml 设 `upstreams.eastmoney: true` 重启，观察
  `journalctl | grep chain` 是否有降级/恢复日志；不可达则移除该行（默认关）
- **ICP 备案**：个人非经营性备案，周期 1-4 周，域名需先实名；备案期间可先用
  IP:23039 访问测试（nginx 已反代）
- 周一交易时段核对：SGE 刷新率、AU100G 实时性、开盘跳变 vs sanity 3% 阈值
