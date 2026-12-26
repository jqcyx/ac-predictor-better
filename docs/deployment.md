# 部署到自己的服务器或平台

Go 服务支持 Windows、Linux、macOS 和 Docker。部署位置需要能够访问 AtCoder，并提供持久可写的数据目录。自动同步实例应只有一个。

Go 服务与 [GitHub Actions + Pages](github-pages.md) 提供相同的压缩数据接口和油猴脚本。打开部署后的首页即可安装。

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
4. 绑定自己的域名并启用 HTTPS。
5. 设置启动命令 `/usr/local/bin/ac-predictor serve -data /data -listen 0.0.0.0:8080 -base-url https://predictor.example.com`，将示例域名换成实际访问地址。

只接受平台 `PORT` 环境变量时，启动命令可设为 `sh -c 'exec /usr/local/bin/ac-predictor serve -data /data -listen 0.0.0.0:${PORT:-8080} -base-url https://predictor.example.com'`。

不能保留磁盘数据的平台，以及只支持静态网页或短时函数的平台，不适合直接运行这个同步服务。不要开启多个写入相同数据目录的副本。

## Linux / macOS 原生部署

安装 Go 1.23 或更新版本：

```sh
go build -trimpath -o build/ac-predictor .
./build/ac-predictor sync -data ./data
./build/ac-predictor serve -data ./data -listen 127.0.0.1:8080
```

生产环境用自己的进程管理工具保持运行；工作目录、数据路径使用固定位置。需要直接对外监听时使用 `-listen 0.0.0.0:8080`，IPv6 可使用 `-listen '[::]:8080'`。浏览器内接入 AtCoder 页面必须使用 HTTPS。

## HTTPS 与反向代理

可以用 Nginx、Caddy 或托管平台的 HTTPS 反向代理。此时用 `-base-url` 指定浏览器可访问的 HTTPS 地址，包含部署所用的子路径。使用子路径时，反向代理应去掉路径前缀再转发到 Go 服务。也可以让 Go 服务直接提供 HTTPS：

```sh
./build/ac-predictor serve -data ./data -listen '0.0.0.0:8443' \
  -cert ./tls/fullchain.pem -key ./tls/privkey.pem
```

部署完成后，打开外部地址的首页检查安装链接和数据状态。

## 数据与故障恢复

- 持久化整个 `data` 目录，包括 `state.gob` 和 `results/`，备份时最好先停服务。
- Go 服务根据历史赛果生成压缩数据，存放在系统临时目录。临时目录需要可写，并为当前和上一版数据留出空间。
- 服务默认每 15 分钟同步，赛后 20 分钟开始取赛果；上游尚未发布时会在后续轮次重试。
- 较早赛果延迟发布时，会按比赛结束时间重新计算。
- 同步与历史查询共享处理位置，繁忙时历史接口返回 HTTP 503 和 `Retry-After: 2`，稍后重试。
- `sync.lock` 避免同时写入。只有在确认原进程已退出、没有其他更新实例时，才移除陈旧锁。
- 不包含用户登录账号，不需要向服务提供 AtCoder 密码。若上游限流或拦截，请等待并检查日志，不要降低请求间隔强行重试。
