# ac-predictor-better 中文版

基于 ac-predictor-zh 2.0.12.6 修改，保留原作者、MIT 许可和主要榜单功能。来源与许可见 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)。

## 安装

1. 浏览器安装 Tampermonkey（油猴）或兼容的脚本管理器。
2. 打开 Go 服务或 GitHub Pages 站点的首页，点击 **安装油猴脚本**。
3. 禁用此前安装的其他 ac-predictor 脚本，再刷新 AtCoder 榜单。

普通、虚拟和扩展榜单使用同一脚本。安装链接返回的脚本已填入站点地址。仓库中的 `ac-predictor-better.user.js` 是 Go 服务和 Pages 导出共用的模板。

## 赛时行为

- 从 `/manifest` 读取比赛目录和数据索引，从 `/data/<哈希>.gz` 读取压缩快照和增量，按开赛时间重建完整 APerf 字典。
- 赛中才加入榜单的老用户可以直接查字典。未收录的用户使用比赛默认 APerf，Algorithm 通常为 1200，Heuristic 为 1000。历史比赛沿用相应规则，分数为 0 的记录会保留。
- 脚本合并同一比赛的并发请求，每 60 秒检查数据清单。该场比赛的数据未变化时，继续使用已重建的字典。
- 临时网络错误会重试。有最近 10 分钟内的数据时，脚本会提示并暂用，缺少有效数据时会报错。数据超过两小时未更新时会显示提醒。

APerf 取决于部署站点已同步的公开赛果。首次同步和各部署方式见 [项目说明](../README.md)。

## 验证

`node --test userscripts/dataset.test.cjs` 验证跨部署数据一致性、安装地址、缓存、重试和历史重建结果。`node --check userscripts/ac-predictor-better.user.js` 检查脚本语法。
