# GitHub Actions + GitHub Pages

Actions 定时同步 AtCoder 的公开历史赛果，Pages 发布与 Go 服务相同的压缩数据接口和油猴脚本。浏览器按比赛开赛时间从快照和增量重建完整 APerf 字典。

## 首次启用

1. 把本仓库完整推送到自己的 GitHub **公开仓库**，默认分支使用 `main`。
2. 打开 **Settings → Pages → Build and deployment → Source**，选择 **GitHub Actions**。
3. 打开 **Actions**，如果是 Fork，先允许本仓库运行工作流。
4. 选择 **Sync and deploy Pages → Run workflow**，保持 `results_only` 默认未勾选并运行。
5. 等待首次同步和部署完成，打开该次运行的 **github-pages** 地址。
6. 在 Pages 首页点击 **安装油猴脚本**，禁用其他版本，再刷新 AtCoder 榜单。

不需要填写个人 API Token。工作流使用 GitHub 自带的 `GITHUB_TOKEN`，同步任务申请仓库内容写入权限，部署任务申请 Pages 和 OIDC 权限。若组织策略禁用 Actions、Pages 或令牌写入，需要仓库管理员开放相应权限。

部署地址通常为：

```text
https://你的用户名.github.io/仓库名/
```

安装地址为：

```text
https://你的用户名.github.io/仓库名/ac-predictor-better.user.js
```

工作流从 GitHub Pages 配置读取实际网址，自动写入脚本的数据源、更新地址和仓库子路径。已安装的 Pages 旧版可通过原安装地址自动更新。若在 Pages 设置中绑定自定义域名，重新运行工作流后从新地址安装。

## 同步频率和首次耗时

默认在每小时第 **7、22、37、52 分钟（UTC）**触发，约每 15 分钟一次。首次同步可能较慢，单次同步最多运行 240 分钟；较大的用户历史请求量可能需要多次运行。

已抓取的赛果和状态存放在独立的 **`predictor-state` 分支**，后续运行从该分支恢复，不依赖容易过期的 Actions 缓存。达到超时或上游发生错误时，会尽量保存已完成进度，并让工作流失败，保持原来的 Pages 发布不变。重新运行即可继续。

第一次尚未形成可用状态时，失败任务不会发布空站点。上游只是在等待某些尚未发布的赛果时，正常同步可以发布现有完整数据，首页显示待同步数量。

GitHub 定时任务可能排队、延迟或被跳过，不能保证严格每 15 分钟更新；公开仓库长期无活动时也可能被 GitHub 暂停定时工作流。需要时可手动运行，查看 Actions 日志和 Pages 首页的生成时间。脚本发现数据超过两小时未更新会显示提醒。

手动选择 `results_only` 会跳过额外的公开用户历史查询，速度更快，但触及表现分上限的选手可能使用截断后的分数。此选项仅作用于该次运行。要补齐已缓存的分数，可以按下文重抓所需范围。

## 重新抓取历史赛果

AtCoder 发布重算结果后，打开 **Actions → Sync and deploy Pages → Run workflow**，填写 `refresh_from`。按照从 ABC430 起重算的公告，填写 `abc430`，并将 `refresh_through` 留空。需要限定结束时间时，可以填写结束比赛 ID 或日本时间日期（`YYYY-MM-DD`）。两端都包含，按比赛开赛时间选取，范围内已结束且达到赛果等待时间的 Rated Algorithm 比赛会重新请求官方赛果。保持 `results_only` 未勾选可以继续补查上限分数。

重抓会以最新赛果替换受影响比赛的缓存，并从历史重建 APerf。被官方赛果移除的用户记录也会随之删除。如果其中一场抓取失败，现有数据继续使用，已经抓到的赛果会随同步状态保存。用相同输入再次运行该工作流即可续抓。定时工作流继续执行常规增量同步。

## 数据格式与预测机制

发布目录只有以下几类文件：

```text
index.html                            # 数据状态与脚本安装入口
manifest                              # 格式版本、生成时间、比赛目录和数据索引
data/<内容 SHA-256>.gz                # 压缩快照和历史增量
ac-predictor-better.user.js            # 自动配置当前 Pages 地址的通用脚本
ac-predictor-better-pages.user.js      # 供已安装的 Pages 旧版自动更新
.nojekyll
```

`manifest` 和压缩包内部使用 JSON 序列化。增量以历史赛果分组，两个部署的脚本都使用 `/manifest` 和 `/data/<哈希>.gz`。

Algorithm 和 Heuristic 分开存储。每 64 场已同步赛果组成一个增量块，每 128 场保存一份累计快照，最后再保存最新快照。快照保留每个用户的加权总和与权重，浏览器继续使用同样的 `0.9` 递推公式。

读取某场比赛时，脚本只使用**结束时间严格早于该场开赛时间**的历史成绩，选择最近的可用快照，再补算增量。不会把当前比赛、结束时间恰好相同或重叠比赛的成绩泄漏进赛前 APerf。近期比赛通常只需读取一份最新快照；历史比赛可能需要加载额外的增量块。

最终得到完整用户字典，赛中加入榜单的老用户可以直接匹配；字典中没有的新用户使用比赛默认 APerf。清单每 60 秒检查一次，数据内容未变时不重复下载大快照。网络异常可提示并暂用本页 10 分钟内的数据。

需要支持 `fetch`、`DecompressionStream` 的现代浏览器，推荐当前版本 Chrome、Edge 或 Firefox，以及 Tampermonkey。Pages 提供 HTTPS 与静态跨域读取。

## 本地导出和检查

先准备完整的同步数据：

```sh
go build -o build/ac-predictor .
./build/ac-predictor sync -data ./data
./build/ac-predictor export-pages -data ./data -out ./_site \
  -base-url https://你的用户名.github.io/仓库名
```

`export-pages` 要求输出目录不存在或为空，防止旧文件被意外发布。再次导出时使用新的空目录。Windows 把程序路径替换为对应的 `.exe`。

```sh
go test ./...
node --test userscripts/dataset.test.cjs
node --test scripts/state-store.test.cjs
```

浏览器重建测试直接读取 Go 导出的压缩数据，并与真实 HTTP 接口计算结果对照，覆盖快照边界、历史增量、同一结束时间、重叠比赛、不同比赛类型和新用户默认值。

## 限制和故障排查

- Pages 不运行后台 Go 服务，不能在用户请求时抓取 AtCoder；数据更新取决于 Actions 成功同步和部署。
- GitHub 托管运行器如果被 AtCoder 限流或拒绝，工作流会报错并保留旧站点。检查日志、等待后重试，不会自动绕过上游限制。
- 删除 `predictor-state` 分支会丢失增量进度；后续任务需要重新全量同步。不要把该分支设置为默认分支，也不要合并回 `main`。
- 工作流串行运行，避免两个同步任务相互覆盖；不主动取消正在运行的同步。人工强制取消时，未提交的进度可能丢失。
- 数据超过两小时未更新时，检查定时任务是否暂停、令牌写权限、源站请求错误和 Pages 部署状态。
- Pages 发布体积受平台限制。本项目将单个压缩文件限制在 95 MiB 以下，工作流将站点总大小限制在 950 MB 以下；超过时会停止发布并保留旧站点。
- 同步使用 Actions 时间、状态分支占用仓库存储；用量按 GitHub 当前套餐和规则计算。
