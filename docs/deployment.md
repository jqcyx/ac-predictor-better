# 部署到自己的服务器或平台

本项目是长期运行的 Go 服务，支持 Windows、Linux、macOS，以及专门构建的 Padavan MIPS 设备。部署位置需要能够访问 AtCoder，并提供持久可写的数据目录。自动同步实例应只有一个。

不想运行长期服务时，使用 [GitHub Actions + Pages 版本](github-pages.md)。两者采用同样的完整用户字典和新用户默认 APerf 机制；服务版已移除 `.json` 兼容接口，请安装新版脚本。

## Docker / Compose

需要 Docker Engine 或 Docker Desktop 与 Compose 插件。在仓库目录运行：

```sh
docker compose build
docker compose run --rm predictor sync -data /data
docker compose up -d
docker compose logs -f predictor
```

首次同步耗时较长；数据保存在命名卷 `predictor-data`，服务监听本机 `127.0.0.1:8080`。反向代理与 Docker 在同一台宿主机时，将域名代理到该地址。若代理也运行在容器中，可将其加入同一 Compose 网络并使用 `predictor:8080`。

初次同步因网络问题返回非零时可重跑，已经缓存的赛果会复用。确认数据目录已有 `state.gob` 并检查同步日志后启动服务。不要在服务运行时对同一数据目录再执行写入式 `sync`。

停止服务保留数据：

```sh
docker compose down
```

`docker compose down -v` 会删除数据卷，需要重新初始化。更新源码后执行 `docker compose up -d --build`，数据卷保持不变。

Docker 镜像默认非 root 运行；使用宿主机绑定目录替代命名卷时，应让容器 UID 10001 能写入该目录。

## 支持 Docker 的托管平台

1. 选择本仓库的 `Dockerfile` 构建。
2. 挂载持久磁盘到 `/data`，开放容器端口 `8080`。
3. 在平台的控制台或一次性任务中先执行 `/usr/local/bin/ac-predictor sync -data /data`。
4. 使用默认启动命令，或显式设置 `/usr/local/bin/ac-predictor serve -data /data -listen 0.0.0.0:8080`。
5. 绑定自己的域名并启用 HTTPS，然后修改油猴脚本的服务地址。

只接受平台 `PORT` 环境变量时，启动命令可设为 `sh -c 'exec /usr/local/bin/ac-predictor serve -data /data -listen 0.0.0.0:${PORT:-8080}'`。本程序自身不读取 `PORT`，必须通过 `-listen` 传入。

不能保留磁盘数据的平台，以及只支持静态网页或短时函数的平台，不适合直接运行这个同步服务。不要开启多个写入相同数据目录的副本。

## Linux / macOS 原生部署

安装 Go 1.23 或更新版本：

```sh
go build -trimpath -o build/ac-predictor .
./build/ac-predictor sync -data ./data
./build/ac-predictor serve -data ./data -listen 127.0.0.1:8080
```

生产环境用自己的进程管理工具保持运行；工作目录、数据路径使用固定位置。需要直接对外监听时使用 `-listen 0.0.0.0:8080`，IPv6 可使用 `-listen '[::]:8080'`。浏览器内接入 AtCoder 页面必须使用 HTTPS。

## HTTPS 与 Cloudflare

可以用 Nginx、Caddy 或平台提供的 HTTPS 反向代理。也可以让 Go 服务直接提供 HTTPS：

```sh
./build/ac-predictor serve -data ./data -listen '[::]:8443' \
  -cert ./tls/origin.pem -key ./tls/origin.key
```

Cloudflare 代理配置示例：

1. 将自己的子域名 A 或 AAAA 记录指向服务器地址，开启代理。
2. 配置覆盖该域名的源站证书，将 SSL/TLS 模式设为 Full (strict)。
3. 源站使用 8443 时，可用 `https://域名:8443/aperfs/比赛ID` 访问；要省略端口，为该主机名创建回源端口 8443 的 Origin Rule。
4. 确保源站防火墙允许所需端口，代理没有拦截 AtCoder 页面的跨域数据请求。
5. 动态 IPv6 环境使用 DDNS 更新自己的 AAAA 记录。DNS 令牌只需目标区域的 DNS 编辑与区域读取权限。

源站证书用于 Cloudflare 回源，浏览器不一定直接信任。私钥、API 令牌和实际设备配置都不应加入仓库。此仓库不含作者路由器的专用配置。

## Padavan / 小米路由器 3

建议在电脑先完成 `sync`，再复制完整 `data` 目录到路由器 U 盘。在 Windows 上构建：

```powershell
powershell -ExecutionPolicy Bypass -File .\build-padavan.ps1
```

该脚本生成 Linux MIPS 小端软浮点静态程序，兼容已实测的 Padavan Linux 3.4.113。它通过构建 overlay 修正 Go 1.26.0 旧内核系统调用回退所需的 MIPS `ENOSYS` 值，不修改本机 Go 安装。

在路由器 U 盘的数据目录旁运行：

```sh
chmod +x ./ac-predictor-padavan
GOMAXPROCS=1 GOGC=50 GOMEMLIMIT=35MiB ./ac-predictor-padavan serve \
  -data ./data -listen '[::]:8443' -cert ./origin.pem -key ./origin.key
```

缺少系统 CA 时，用 `SSL_CERT_FILE` 指定公共 CA 证书包，供程序访问 AtCoder。`GOMEMLIMIT` 是软限制，实际占用应以设备监测为准。普通 Docker 镜像不适用于此类旧内核 MIPS 路由器。

## 数据与故障恢复

- 持久化整个 `data` 目录，包括 `state.gob` 和 `results/`，备份时最好先停服务。
- 服务默认每 15 分钟同步，赛后 20 分钟开始取赛果；上游尚未发布时会在后续轮次重试。
- 较早赛果延迟发布时，会按比赛结束时间重新计算。
- 同步与历史查询共享处理位置，繁忙时历史接口返回 HTTP 503 和 `Retry-After: 2`，稍后重试。
- `sync.lock` 避免同时写入。只有在确认原进程已退出、没有其他更新实例时，才移除陈旧锁。
- 不包含用户登录账号，不需要向服务提供 AtCoder 密码。若上游限流或拦截，请等待并检查日志，不要降低请求间隔强行重试。
