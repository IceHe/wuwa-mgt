# 给 Windows 端 Codex 的 WWA 联调说明

请把手动日常与计划任务接入同一个上报器。每个账号每次运行生成一个 GUID，保存在本地持久队列中。每次有确认进度或状态变化就写入完整快照，先落盘再发送。崩溃时由监控进程或下次启动恢复最后确认的快照，递增 Revision 并上报 process_exit。收到成功响应后核对 account_id、abbr 与本地绑定。

PUT https://mgt.icehe.life/api/v1/wwa/daily-runs/{run_id}

使用网站 wuwa_auth_token 原值，放入 X-Token 请求头。也支持 Authorization: Bearer <token>。沿用现有认证服务的权限和有效期。Content-Type 为 application/json，UTF-8，最大 1 MiB。run_id 为 1–100 位英文字母、数字、下划线或短横线，全局唯一。所有时间均为带偏移的 RFC3339，如 2026-12-28T04:00:00+08:00 或 UTC Z。服务端使用 Asia/Shanghai，每天 04:00、周一 04:00 重置。跨界时逐条按事件 At 归属。电脑其他时区也按上海时间结算。

## 请求

- UID 和 Tail 至少给一个，均为字符串。UID 精确匹配账号管理的 ID（accounts.id，网站按游戏 ID 使用，允许人工填写，首次请对照游戏 UID）。Tail 精确匹配 phone_number 去除首尾空白后的末四位，区分大小写，保留前导零。邮箱同理，如邮箱末四位有标点，或 WWA 取的是邮箱用户名尾号，请只用 UID。两项一起传取交集，重复尾号可由 UID 消歧。停用账号也参与冲突检查。account_id 是数据库整数主键，abbr 是独立的账号缩写。接口只更新已启用的现有账号。
- Revision 为正整数，从 1 递增。At 是快照时间，最多领先服务器一分钟。Status 取 started 开始、running 进行中、completed 流程结束、stopped 手动停止、kicked 顶号、login_timeout 登录超时、crashed 游戏崩溃、window_lost 窗口丢失、process_exit 助手异常退出、failed 任务失败。
- Energy 可省略或传 null。At 为实际观测时间，Remaining 为余量整数 0–240，Source 为 measured 实测或 estimated 推算，Crystal 可选整数 0–480。缺结晶沿用网站在观测时刻计算出的结晶，未知余量省略整个 Energy。体力每 6 分钟恢复 1 点，满后每 12 分钟增加 1 结晶。更新以观测时刻为基准，同一时刻实测可替换推算，手动编辑优先。历史快照可以补统计。保留最新已确认观测的原时间，重试时避免重写时间。
- Events 是本次运行累计数组，每项必须有 At 和 Kind，时间不晚于快照。每次实际领奖写一项，Kind 选 boss 周本、tacet 无音区、forgery 凝素领域、training 模拟训练、enemy 强敌讨伐，Name 写副本名，Cost 写实际消耗点数。累计消耗等于这些 Cost 之和，只计统计。多次领奖分别记录，跨日保留前一天的事件。无音区栏是手填文本，领奖详情在总览账号下展开。
- settlement 表示聚落进度，Targets、Cleared、Pending、Locked 分别是目标、已清、待确认、未解锁的字符串数组。用稳定且一致的目标名称。同日所有非空目标合集都已清理才自动完成聚落。未解锁或待确认目标仍在 Targets 时会阻止完成。
- tour_win、tour_fail、tour 分别记录幻梦游园通关、失败、仅观测游历值。Full 为布尔值，仅确认本周已满时传 true。网站原有周游是手动标记 weekly_door，此次按约定用游历值满映射，通关次数本身不触发完成。boss_left 的 Left 为本周剩余领奖次数 0–3，取本周最新观测，0 完成周本。
- daily_task、weekly_synthesis、daily_small_run 分别代表已确认日常完成、定向合成完成、小团快跑完成（活动列）。未知、跳过、体力不足时省略对应事件。人工标记优先，已有 done 或 skipped 都算完成。中断时仍带上所有已确认事件。
- 每次上报完整替换同一运行的事件集。相同版本重试、迟到的低版本都返回 200 并忽略。不同运行独立累加。网络超时或 5xx 按原 run_id 和 Revision 退避重试。禁止为重试创建新 ID。

## 响应

HTTP 200 示例（energy 还包含 id、account_id、eta_waveplate_full、warn_level 等网站字段）

```json
{"account_id":12,"abbr":"A","run_id":"test-1","revision":2,"accepted":true,"energy_applied":true,"reason":"applied","energy":{"current_waveplate":0,"current_waveplate_crystal":42,"full_waveplate_at":"2026-12-29T04:00:00+08:00","waveplate_full_in_minutes":1440}}
```

revision 是服务器已保存版本。accepted 表示本次快照入库，energy_applied 表示采纳体力。reason 可为 applied、unknown（无余量）、stale（旧观测或同刻优先级不足）、duplicate、older_revision。energy 按响应时刻计算。GET /api/accounts 和 GET /api/dashboard/accounts 的 wwa 提供今日 Spent、Claims、Costs、Cleared、Details 和本周 Wins、Failures、Left 等汇总。

错误体读取 detail。400 invalid_snapshot 检查字段、时间、范围、拼写和体积。401 凭据缺失或无效，403 权限不足，任一出现就暂停整轮队列并用 ntfy 只提醒一次，保留待发数据。404 account_not_found，409 identity_conflict、ambiguous_tail、inactive、run_conflict 分别表示标识冲突、尾号重复、账号停用、运行已绑定其他账号，暂停该账号以便核查。405 方法错误。500 database_error 可重试。日志和通知避免输出令牌。

## Windows PowerShell 联调

先在执行任务的用户环境设置 WUWA_AUTH_TOKEN 和 WWA_UID。下面三次请求会写入该账号，使用专用测试账号。可选设置 WWA_TAIL 进行联合匹配。示例用真实当前时间，模拟领取一次无音区奖励后余量为零。再次运行脚本会生成新的运行。

```powershell
$ErrorActionPreference = 'Stop'
if (!$env:WUWA_AUTH_TOKEN -or !$env:WWA_UID) { throw 'Set WUWA_AUTH_TOKEN and WWA_UID' }
$run = [guid]::NewGuid().ToString('N')
$url = "https://mgt.icehe.life/api/v1/wwa/daily-runs/$run"
$headers = @{ 'X-Token' = $env:WUWA_AUTH_TOKEN }
function Stamp { [DateTimeOffset]::Now.ToString('o') }
$body = @{ UID=[string]$env:WWA_UID; Revision=1; Status='started'; At=(Stamp); Events=@() }
if ($env:WWA_TAIL) { $body.Tail = [string]$env:WWA_TAIL }
function Send-Wwa {
    $json = ConvertTo-Json -InputObject $body -Depth 10 -Compress
    $bytes = [Text.Encoding]::UTF8.GetBytes($json)
    Invoke-RestMethod -Uri $url -Method Put -Headers $headers -ContentType 'application/json; charset=utf-8' -Body $bytes
}
Send-Wwa
$when = Stamp
$body.Revision = 2
$body.Status = 'running'
$body.At = $when
$body.Energy = @{ At=$when; Remaining=0; Source='measured' }
$body.Events = @(@{ At=$when; Kind='tacet'; Name='Test-A'; Cost=60 })
Send-Wwa
$body.Revision = 3
$body.Status = 'completed'
$body.At = Stamp
$body.Events += @{ At=$body.At; Kind='daily_task' }
Send-Wwa
```
