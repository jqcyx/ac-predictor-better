# ac-predictor-better 中文版

基于 ac-predictor-zh 2.0.12.6 修改，保留原作者、MIT 许可和主要榜单功能。来源与许可见仓库根目录的 `THIRD_PARTY_NOTICES.md`。

## 安装

1. 浏览器安装 Tampermonkey（油猴）或兼容的脚本管理器。
2. 打开 https://atc.jqcyx.qzz.io/ac-predictor-better.user.js 并确认安装；也可将本目录同名文件完整粘贴到新建脚本中。
3. 禁用旧版 ac-predictor / ac-predictor-zh，避免两个脚本同时修改榜单。
4. 刷新 AtCoder 榜单。普通、虚拟和扩展榜单均使用同一 APerf 服务。

## 赛时行为

- 从 `/aperfs/{比赛ID}` 拉取服务中该场开赛前的完整用户 APerf 字典，不是只按已经出现在榜单中的用户建立数据。
- 赛中才加入榜单的老用户直接命中字典，无需等待该场用户列表重新发布。
- 未收录的新用户使用原脚本的比赛默认 APerf：2025-11-01 之后的 Algorithm 通常为 1200，Heuristic 为 1000；历史比赛沿用相应规则。
- 保留分数为 0 的有效记录；缺失值、非数值及原型属性不作为用户 APerf。
- 60 秒内复用本页完整字典并合并并发请求；之后重新请求服务。
- 服务繁忙或短时网络失败最多请求 3 次。若本页已有 10 分钟内的字典，提示并暂用；没有有效数据时显示错误，不会静默把所有老用户当成新用户。
- 比赛目录由自己的 `/contests` 提供，不依赖旧站 `contest-details.json`。服务仍需同步到该比赛元信息后才能提供对应 APerf。
- 修复原版 `Cache.has` 的过期条件，榜单缓存能够正常失效。

APerf 来源于服务已同步的历史赛果。尚未同步的新历史赛果不会被脚本凭空补齐；服务默认每 15 分钟同步，赛后 20 分钟开始查询赛果。

## 验证

`node --test userscripts/service.test.cjs` 检查新用户默认值、赛中加入的老用户、零分、并发请求、60 秒刷新、503 重试、10 分钟降级期限、非法数据及比赛默认规则。`node --check userscripts/ac-predictor-better.user.js` 检查完整脚本语法。

公开安装地址、比赛目录和 APerf 接口均已通过 HTTPS 实测。尚未在用户浏览器内实测油猴安装和榜单渲染。

## 自建服务

将脚本中的 `predictorService` 改为自己的 HTTPS 域名，并相应修改头部 `@downloadURL`、`@updateURL`。完整部署方法见仓库的 `docs/deployment.md`。脚本由 Go 程序构建时嵌入，修改脚本后需要重新构建服务。

## GitHub Actions + Pages 版

按 `docs/github-pages.md` 开启工作流，在发布的 Pages 首页安装 `ac-predictor-better-pages.user.js`。它由同一份榜单代码生成，替换为静态压缩数据读取器，自动配置自己的 Pages 地址。`pages-provider.js` 是生成组件，不是可单独安装的完整油猴脚本。

Pages 数据每轮成功发布后更新，清单每 60 秒检查一次；历史增量在浏览器按比赛开赛时间计算，与 Go 服务使用相同公式。无需为赛中才加入榜单的用户更新参赛者文件。Pages 版与服务版都只支持新版机制；路由器服务的旧 `.json` 接口已移除。
