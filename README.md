# ac-predictor-better

轻量的 AtCoder APerf 数据服务与中文油猴脚本。在比赛中预测 Performance 和 Rating 变化，支持 **GitHub Actions + Pages**，也支持 Windows、Linux、macOS、Docker 和 Padavan MIPS 路由器。

服务提供**该场比赛开始前的完整用户 APerf 字典**。赛中才加入榜单的老用户可以立即匹配，未收录的新用户使用该比赛的默认 APerf，不需要等待重新发布参赛者列表。

## 直接使用

已提供 HTTPS 服务：`https://atc.jqcyx.qzz.io`。

1. 安装 [Tampermonkey](https://www.tampermonkey.net/) 或兼容的脚本管理器。
2. **[点击安装 ac-predictor-better 中文版](https://atc.jqcyx.qzz.io/ac-predictor-better.user.js)**。
3. 禁用旧版 ac-predictor / ac-predictor-zh，避免重复修改榜单。
4. 刷新 AtCoder 比赛榜单。

普通、虚拟参赛和扩展榜单均支持。安装链接若只显示代码，可把 [`userscripts/ac-predictor-better.user.js`](userscripts/ac-predictor-better.user.js) 的完整内容复制到新建脚本中。公开服务运行在个人设备上，长期使用也可以按下文自行部署。

## 主要功能

- 使用 Go 标准库实现，没有第三方 Go 运行依赖。
- 自动读取比赛目录和公开历史赛果，默认每 15 分钟增量同步。
- Algorithm 与 Heuristic 分开计算，历史表现按 0.9 衰减加权。
- 返回完整用户字典，支持 gzip 和 AtCoder 跨域读取。
- 仅支持新版脚本：服务版使用无后缀 `/aperfs/{contest}`，不再保留旧 `.json` 接口。
- Actions + Pages 版定时同步并发布压缩数据，无需服务器或路由器。
- 提供 `/contests` 比赛目录和自带的油猴脚本安装接口。
- 比赛开始前的数据按时间截取，历史赛果延迟到达后可以重新计算。
- 油猴脚本具有 60 秒缓存、并发请求合并、繁忙重试和有时限的旧数据回退。

## 无需服务器：GitHub Actions + Pages

1. 将项目推送到自己的公开仓库，默认分支使用 `main`。
2. 在 **Settings → Pages → Source** 选择 **GitHub Actions**。
3. 在 **Actions** 手动运行 **Sync and deploy Pages**。
4. 首次部署成功后，打开 Pages 首页安装专用油猴脚本，禁用其他版本。

后续默认约每 15 分钟同步，历史状态存放在 `predictor-state` 分支。脚本自动使用自己的 Pages 地址，按开赛时间从完整历史计算 APerf，新用户使用默认值。站点不生成每场比赛的 `.json` 文件，仅支持新版脚本。

**[完整启用步骤与数据机制 →](docs/github-pages.md)**。Actions 定时执行可能延迟；Pages 版不会在浏览器请求时实时抓取数据。首次全量同步可能需要多次运行，已完成的进度会保存。

## 自建：从源码运行

需要 **Go 1.23 或更新版本**。Node.js 22 或更新版本仅用于运行油猴脚本测试，服务本身不需要 Node.js。

克隆仓库并进入目录后，先构建，再同步初始数据。首次同步通常需要数十分钟或更久，可以中断后重跑，已有赛果缓存会复用。

**Linux / macOS：**

```sh
go build -trimpath -o build/ac-predictor .
./build/ac-predictor sync -data ./data
./build/ac-predictor serve -data ./data -listen 127.0.0.1:8080
```

**Windows PowerShell：**

```powershell
go build -trimpath -o build/ac-predictor.exe .
.\build\ac-predictor.exe sync -data .\data
.\build\ac-predictor.exe serve -data .\data -listen 127.0.0.1:8080
```

打开 `http://127.0.0.1:8080/contests` 检查服务，或查询对应比赛：

```sh
curl http://127.0.0.1:8080/aperfs/abc486
```

服务默认只监听本机。生产部署可以在前面放置 HTTPS 反向代理；需要在容器或其他主机访问时，使用 `-listen 0.0.0.0:8080`。AtCoder 页面运行于 HTTPS，油猴脚本的数据服务也应提供 HTTPS。

## 自建：Docker Compose

需要 Docker 和 Compose：

```sh
docker compose build
docker compose run --rm predictor sync -data /data
docker compose up -d
```

初始同步完成后再启动服务。数据保存在 `predictor-data` 命名卷，对本机开放 `127.0.0.1:8080`。首次同步中途遇到网络错误时，可以重跑同步命令。

```sh
docker compose logs -f predictor
docker compose down
```

`down` 保留数据，`down -v` 会删除数据卷。不要同时让多个进程更新同一个数据目录。托管平台部署需提供持久可写的 `/data`，容器端口为 `8080`。

更多内容见 **[部署指南](docs/deployment.md)**，包括其他 Docker 平台、HTTPS、Cloudflare、动态 IPv6、Padavan 构建及故障恢复。

## 使用自己的域名

部署完成后，编辑 [`userscripts/ac-predictor-better.user.js`](userscripts/ac-predictor-better.user.js)：

```js
const predictorService = "https://your-domain.example";
```

再将脚本头部的 `@downloadURL`、`@updateURL` 改为自己域名的 `/ac-predictor-better.user.js`；`@namespace` 可一起改为自己的项目地址。修改后重新构建 Go 程序，因为安装脚本会在构建时嵌入二进制。

服务 URL 示例：

| 路径 | 用途 |
| --- | --- |
| `/aperfs/abc486` | ABC486 开赛前的完整 APerf 字典 |
| `/contests` | 比赛目录、开赛时间、比赛类型和 rated 范围 |
| `/ac-predictor-better.user.js` | 安装或更新中文油猴脚本 |

服务版 APerf 返回 `{"UserScreenName": 1234.56}`，未知比赛和旧 `.json` 接口返回 404；根路径 `/` 没有首页，返回 404 正常。历史重算繁忙时可能返回 503 和 `Retry-After: 2`。Pages 版使用自己的压缩数据清单与专用脚本，不提供这些动态服务接口。

## 赛时数据与计算规则

脚本按榜单用户名从完整字典取值。用户在赛中才出现在榜单，并不会影响查询；未收录的新用户使用比赛默认值。目前 Algorithm 比赛通常为 **1200**，Heuristic 为 **1000**，历史比赛沿用原脚本的相应规则。

脚本 60 秒内复用完整字典，过期后重新请求；临时错误最多请求 3 次。若当前页面已取得 10 分钟内的数据，会显示警告并临时使用；没有有效旧数据时显示错误，不会静默把所有老用户当作新人。详见 [脚本说明](userscripts/README.md)。

APerf 使用服务已经同步的历史赛果，并非每次打开榜单都逐个抓取所有人的历史。尚未发布或尚未同步的赛果不会凭空补齐。比赛元信息也需要先同步到服务，才能查询该比赛。

优先使用 `InnerPerformance`。Algorithm 赛果只有截断后的 `Performance` 时，服务会对触及上限的选手查询公开历史，并复用、缓存结果。公开历史缺失时使用已公布的截断值，并在日志中统计。

可通过 `-results-only` 关闭额外的用户历史请求。离线导入也只使用本地赛果中的分数；已缓存的截断结果会保留，若需重新补齐，可使用新的数据目录同步。

## 常用参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-data` | `data` | 状态及赛果缓存目录，必须持久化 |
| `-listen` | `127.0.0.1:8080` | `serve` 监听地址 |
| `-sync-interval` | `15m` | `serve` 自动同步间隔，`0` 关闭自动同步 |
| `-result-delay` | `20m` | 赛后等待多久开始查询赛果 |
| `-request-interval` | `2s` | 请求 AtCoder 的最小间隔 |
| `-cert` / `-key` | 空 | HTTPS 证书与私钥，必须同时指定 |
| `-results-only` | `false` | 只使用比赛赛果，不额外查询公开用户历史 |
| `-full` | `false` | `sync` 完整扫描历史比赛目录 |

运行 `serve -h` 或 `sync -h` 可查看全部选项。导入已有比赛目录与赛果：

```sh
./build/ac-predictor sync -data ./data \
  -catalog ./contest-details.json -results-dir ./results
```

赛果文件命名为 `<比赛ID>.json`。启用自动同步的服务与 `sync` 不能同时写同一个数据目录，程序用 `sync.lock` 防止冲突。

## 开发与检查

```sh
go test ./...
go vet ./...
node --check userscripts/ac-predictor-better.user.js
node --test userscripts/service.test.cjs
node --test userscripts/pages.test.cjs
node --test scripts/state-store.test.cjs
```

GitHub Actions 在 Windows、Linux 和 macOS 检查构建与测试，并在 Linux 构建 Docker 镜像。Pages 重建测试与 Go 接口结果逐项对照；状态分支测试验证同步进度保存和恢复。测试使用本地假数据，不会全量抓取 AtCoder。

```text
.
├── *.go                       # 同步、数据引擎、HTTP 服务和测试
├── userscripts/               # 油猴脚本、测试和使用说明
├── docs/deployment.md          # 跨平台部署指南
├── docs/github-pages.md        # Actions + Pages 启用与数据说明
├── scripts/                    # Pages 脚本生成及同步进度保存
├── build-padavan.ps1           # Padavan MIPS 构建
├── Dockerfile / compose.yaml   # 容器部署
└── .github/workflows/ci.yml    # 自动检查
```

运行数据、账户信息、API 令牌、证书私钥、本机部署记录和构建产物不包含在仓库中。

## 许可与致谢

本项目采用 [MIT License](LICENSE)。油猴脚本基于 [zyx201207/ac-predictor-zh](https://github.com/zyx201207/ac-predictor-zh) 2.0.12.6，后者基于 [key-moon/ac-predictor](https://github.com/key-moon/ac-predictor) 2.0.12；保留原作者署名与许可。第三方声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

本项目与 AtCoder 无隶属关系。APerf 和 rating 预测供参考，最终成绩以 AtCoder 官方结果为准。
